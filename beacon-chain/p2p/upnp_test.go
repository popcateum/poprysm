package p2p

import (
	"context"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"testing"
	"time"

	testDB "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/config/features"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/p2p/discover"
	"github.com/ethereum/go-ethereum/p2p/enode"
	"github.com/libp2p/go-libp2p/core/network"
	ma "github.com/multiformats/go-multiaddr"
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
					defer func() { _ = in.Close() }()
					out, err := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(internal)))
					if err != nil {
						return
					}
					defer func() { _ = out.Close() }()
					go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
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
		_ = g.tcp.Close()
		g.tcp = nil
	}
	if proto == "udp" && g.udp != nil {
		_ = g.udp.Close()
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
func (s *mappedUDP) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		s.mu.Lock()
		sock := s.udp
		s.mu.Unlock()
		if sock != nil {
			n, addr, err := sock.ReadFromUDPAddrPort(b)
			if err == nil {
				return n, addr, nil
			}
		}
		select {
		case <-s.done:
			return 0, netip.AddrPort{}, net.ErrClosed
		case <-time.After(5 * time.Millisecond):
		}
	}
}
func (s *mappedUDP) WriteToUDPAddrPort(b []byte, addr netip.AddrPort) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.udp == nil {
		return 0, net.ErrClosed
	}
	return s.udp.WriteToUDPAddrPort(b, addr)
}

func TestUPnPRemapDiscovery(t *testing.T) {
	ip := net.IPv4(127, 0, 0, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Exercise the TCP + discovery mappings without an alternative QUIC path.
	options := *features.Get()
	options.EnableQUIC = false
	t.Cleanup(features.InitWithReset(&options))
	store := testDB.SetupDB(t)
	discoveryPort := func() uint {
		t.Helper()
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
		require.NoError(t, err)
		port := uint(conn.LocalAddr().(*net.UDPAddr).Port)
		require.NoError(t, conn.Close())
		return port
	}
	ready := make(chan struct{})
	close(ready)
	// The seed has a stable UDP address. New peers know this seed only.
	seedService := &Service{
		ctx:         ctx,
		cfg:         &Config{LocalIP: "127.0.0.1", UDPPort: discoveryPort(), PingInterval: testPingInterval, DB: store},
		custodyInfo: &custodyInfo{}, custodyInfoSet: ready,
		genesisTime: time.Now(), genesisValidatorsRoot: make([]byte, 32),
	}
	seedKey, err := crypto.GenerateKey()
	require.NoError(t, err)
	seed, err := seedService.createListener(ip, seedKey)
	require.NoError(t, err)
	defer seed.Close()

	s, err := NewService(ctx, &Config{EnableUPnP: true, DB: store, AllowListCIDR: "127.0.0.0/8", MaxPeers: 100, LocalIP: "127.0.0.1", DataDir: t.TempDir()})
	require.NoError(t, err)
	s.custodyInfo = &custodyInfo{}
	close(s.custodyInfoSet)
	s.genesisTime, s.genesisValidatorsRoot = seedService.genesisTime, seedService.genesisValidatorsRoot
	// The mapped listener is installed manually instead of calling Start.
	s.started = true
	s.cfg.Discv5BootStrapAddrs = []string{seed.Self().String()}
	key, h := s.privKey, s.host
	defer func() { _ = h.Close() }()
	port, err := h.Network().ListenAddresses()[0].ValueForProtocol(ma.P_TCP)
	require.NoError(t, err)
	tcp, err := strconv.Atoi(port)
	require.NoError(t, err)
	gw := &testGateway{insideTCP: tcp, insideUDP: &net.UDPAddr{IP: ip, Port: 32000}}
	local, err := s.createLocalNode(key, ip, gw.insideUDP.Port, tcp, 0)
	require.NoError(t, err)
	listener, err := discover.ListenV5(&mappedUDP{gw, make(chan struct{})}, local, discover.Config{PrivateKey: key, Bootnodes: []*enode.Node{seed.Self()}})
	require.NoError(t, err)
	defer listener.Close()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		s.maintainPortMappings(ctx, listener, mappedEndpoint{ip: ip, tcp: tcp, udp: gw.insideUDP.Port}, func(context.Context) (portGateway, error) { return gw, nil }, 50*time.Millisecond)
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
		fresh, err := NewService(ctx, &Config{
			Discv5BootStrapAddrs: []string{seed.Self().String()},
			UDPPort:              discoveryPort(), PingInterval: testPingInterval,
			DB: store, AllowListCIDR: "127.0.0.0/8", LocalIP: "127.0.0.1",
			DataDir: t.TempDir(), MaxPeers: 100,
		})
		require.NoError(t, err)
		fresh.custodyInfo = &custodyInfo{}
		close(fresh.custodyInfoSet)
		fresh.genesisTime, fresh.genesisValidatorsRoot = s.genesisTime, s.genesisValidatorsRoot
		d, err := fresh.createListener(ip, fresh.privKey)
		require.NoError(t, err)
		fresh.dv5Listener = &listenerWrapper{listener: d, listenerCreator: func() (*discover.UDPv5, error) { return fresh.createListener(ip, fresh.privKey) }}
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
		require.NoError(t, fresh.Stop())
		<-stopped
		require.NoError(t, fresh.host.Close())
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
