package p2p

import (
	"context"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/p2p/discover"
	"github.com/ethereum/go-ethereum/p2p/enode"
	"github.com/libp2p/go-libp2p/core/network"
	ma "github.com/multiformats/go-multiaddr"
	"github.com/prysmaticlabs/prysm/v3/testing/require"
)

// The simulated gateway translates TCP over real loopback sockets. For UDP the
// discv5 transport reads/writes the current external socket just as a NAT would.
type testGateway struct {
	mu        sync.Mutex
	insideTCP int
	insideUDP *net.UDPAddr
	tcp       net.Listener
	udp       *net.UDPConn
}

func (g *testGateway) externalIP(context.Context) (net.IP, error) { return net.IPv4(127, 0, 0, 1), nil }

func (g *testGateway) mapPort(_ context.Context, proto string, internal, _ int, _ time.Duration) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if proto == "udp" {
		if internal != g.insideUDP.Port {
			return 0, net.InvalidAddrError("wrong internal UDP port")
		}
		if g.udp == nil {
			sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: g.insideUDP.IP})
			if err != nil {
				return 0, err
			}
			g.udp = sock
		}
		return g.udp.LocalAddr().(*net.UDPAddr).Port, nil
	}
	if proto != "tcp" || internal != g.insideTCP {
		return 0, net.InvalidAddrError("wrong internal TCP port")
	}
	if g.tcp == nil {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		g.tcp = ln
		go func() {
			for {
				in, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer in.Close()
					out, err := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(internal)))
					if err != nil {
						return
					}
					defer out.Close()
					go func() { _, _ = io.Copy(out, in); out.Close() }()
					_, _ = io.Copy(in, out)
				}()
			}
		}()
	}
	return g.tcp.Addr().(*net.TCPAddr).Port, nil
}

func (g *testGateway) unmapPort(_ context.Context, proto string, _, _ int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if proto == "tcp" && g.tcp != nil {
		g.tcp.Close()
		g.tcp = nil
	}
	if proto == "udp" && g.udp != nil {
		g.udp.Close()
		g.udp = nil
	}
	return nil
}

// mappedUDP models the node's unchanged inside socket across a router remap.
type mappedUDP struct {
	*testGateway
	done chan struct{}
}

func (s *mappedUDP) LocalAddr() net.Addr { return s.insideUDP }
func (s *mappedUDP) Close() error {
	close(s.done)
	return s.unmapPort(context.Background(), "udp", 0, 0)
}
func (s *mappedUDP) ReadFromUDP(b []byte) (int, *net.UDPAddr, error) {
	for {
		s.mu.Lock()
		sock := s.udp
		s.mu.Unlock()
		if sock != nil {
			n, addr, err := sock.ReadFromUDP(b)
			if err == nil {
				return n, addr, nil
			}
		}
		select {
		case <-s.done:
			return 0, nil, net.ErrClosed
		case <-time.After(5 * time.Millisecond):
		}
	}
}
func (s *mappedUDP) WriteToUDP(b []byte, addr *net.UDPAddr) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.udp == nil {
		return 0, net.ErrClosed
	}
	return s.udp.WriteToUDP(b, addr)
}

func TestUPnPRemapDiscovery(t *testing.T) {
	ip := net.IPv4(127, 0, 0, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The seed has a stable UDP address. New peers know this seed only.
	seedService := &Service{cfg: &Config{}, genesisTime: time.Now(), genesisValidatorsRoot: make([]byte, 32)}
	seedKey, err := crypto.GenerateKey()
	require.NoError(t, err)
	seed, err := seedService.createListener(ip, seedKey)
	require.NoError(t, err)
	defer seed.Close()

	s, err := NewService(ctx, &Config{EnableUPnP: true, MaxPeers: 100, LocalIP: "127.0.0.1", DataDir: t.TempDir()})
	require.NoError(t, err)
	s.genesisTime, s.genesisValidatorsRoot = seedService.genesisTime, seedService.genesisValidatorsRoot
	s.cfg.Discv5BootStrapAddr = []string{seed.Self().String()}
	key, h := s.privKey, s.host
	defer h.Close()
	port, err := h.Network().ListenAddresses()[0].ValueForProtocol(ma.P_TCP)
	require.NoError(t, err)
	tcp, err := strconv.Atoi(port)
	require.NoError(t, err)
	gw := &testGateway{insideTCP: tcp, insideUDP: &net.UDPAddr{IP: ip, Port: 32000}}
	local, err := s.createLocalNode(key, ip, gw.insideUDP.Port, tcp)
	require.NoError(t, err)
	listener, err := discover.ListenV5(&mappedUDP{gw, make(chan struct{})}, local, discover.Config{PrivateKey: key, Bootnodes: []*enode.Node{seed.Self()}})
	require.NoError(t, err)
	defer listener.Close()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		s.maintainPortMappings(ctx, listener, mappedEndpoint{ip, tcp, gw.insideUDP.Port}, func(context.Context) (portGateway, error) { return gw, nil }, 50*time.Millisecond)
	}()
	defer func() { cancel(); <-workerDone }()
	// The normal discovery loop keeps querying peers as it would on a running beacon.
	iter := listener.RandomNodes()
	go func() {
		for iter.Next() {
			if ctx.Err() != nil {
				return
			}
		}
	}()
	defer iter.Close()

	var prev *enode.Node
	for generation := 0; generation < 2; generation++ {
		deadline := time.Now().Add(110 * time.Second)
		var current *enode.Node
		for time.Now().Before(deadline) {
			current = listener.Self()
			if current.TCP() != tcp && current.UDP() != gw.insideUDP.Port &&
				(prev == nil || (current.Seq() > prev.Seq() && current.TCP() != prev.TCP() && current.UDP() != prev.UDP())) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if current.TCP() == tcp || (prev != nil && (current.TCP() == prev.TCP() || current.UDP() == prev.UDP())) {
			t.Fatalf("mapping did not change: %v", current)
		}

		// A fresh Poprysm host gets only the stable seed, including after the
		// old mappings have disappeared. Its production discovery loop must dial.
		fresh, err := NewService(ctx, &Config{BootstrapNodeAddr: []string{seed.Self().String()}, LocalIP: "127.0.0.1", DataDir: t.TempDir(), MaxPeers: 100})
		require.NoError(t, err)
		fresh.genesisTime, fresh.genesisValidatorsRoot = s.genesisTime, s.genesisValidatorsRoot
		d, err := fresh.createListener(ip, fresh.privKey)
		require.NoError(t, err)
		fresh.dv5Listener = d
		stopped := make(chan struct{})
		go func() { defer close(stopped); fresh.listenForNewNodes() }()
		found := false
		for time.Now().Before(deadline) && !found {
			for _, conn := range fresh.host.Network().ConnsToPeer(h.ID()) {
				port, err := conn.RemoteMultiaddr().ValueForProtocol(ma.P_TCP)
				if err != nil || port != strconv.Itoa(current.TCP()) || conn.Stat().Direction != network.DirOutbound {
					continue
				}
				record, err := d.RequestENR(current)
				if err != nil {
					continue
				}
				require.Equal(t, current.Seq(), record.Seq())
				require.Equal(t, current.UDP(), record.UDP())
				t.Logf("fresh Poprysm discovered seq=%d via seed and connected on TCP %s; discv5 verified on UDP %d", record.Seq(), port, record.UDP())
				found = true
				break
			}
			if !found {
				time.Sleep(50 * time.Millisecond)
			}
		}
		fresh.Stop()
		<-stopped
		fresh.host.Close()
		if !found {
			t.Fatalf("generation %d: fresh Poprysm did not connect at remapped address", generation)
		}
		if generation == 0 {
			prev = current
			require.NoError(t, gw.unmapPort(ctx, "tcp", tcp, prev.TCP()))
			require.NoError(t, gw.unmapPort(ctx, "udp", gw.insideUDP.Port, prev.UDP()))
		}
	}
}
