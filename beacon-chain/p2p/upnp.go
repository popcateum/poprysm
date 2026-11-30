package p2p

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/ethereum/go-ethereum/p2p/discover"
	"github.com/ethereum/go-ethereum/p2p/enode"
	"github.com/ethereum/go-ethereum/p2p/enr"
)

// The router may assign a different external port for each lease. Keep a
// single owner for both leases so libp2p and discv5 advertise the same gateway.
type mappedEndpoint struct {
	ip             net.IP
	tcp, udp, quic int
}

type mappedListener interface {
	LocalNode() *enode.LocalNode
	Self() *enode.Node
	AllNodes() []*enode.Node
}

func (s *Service) maintainPortMappings(ctx context.Context, listener mappedListener, fallback mappedEndpoint, findGateway func(context.Context) (portGateway, error), interval time.Duration) {
	local := listener.LocalNode()
	var gateway portGateway
	var granted mappedEndpoint
	var advertised mappedEndpoint
	var nextAnnouncement time.Time
	var retry time.Duration

	publish := func(ep mappedEndpoint) {
		if local == listener.LocalNode() && ep.tcp == advertised.tcp && ep.udp == advertised.udp && ep.quic == advertised.quic && ep.ip.Equal(advertised.ip) {
			return
		}
		local = listener.LocalNode()
		// Keep explicit operator IP overrides, including a configured DNS address.
		ip := ep.ip
		if s.cfg.HostAddress != "" || s.cfg.HostDNS != "" {
			ip = fallback.ip
		}
		local.SetStaticIP(ip)
		local.SetFallbackUDP(ep.udp)
		local.Set(enr.UDP(ep.udp))
		if ep.quic > 0 {
			local.Set(enr.QUIC(ep.quic))
		}
		local.Set(enr.TCP(ep.tcp))
		s.mappedAddr.Store(&mappedEndpoint{ip: ip, tcp: ep.tcp, udp: ep.udp, quic: ep.quic})
		advertised = ep
		log.WithField("ip", ip.String()).WithField("tcp", ep.tcp).WithField("udp", ep.udp).
			WithField("enr", local.Node().String()).Info("Updated beacon peer address")
	}
	release := func() {
		if gateway != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if granted.tcp != 0 {
				_ = gateway.unmapPort(cleanup, "tcp", fallback.tcp, granted.tcp)
			}
			if granted.udp != 0 {
				_ = gateway.unmapPort(cleanup, "udp", fallback.udp, granted.udp)
			}
			if granted.quic != 0 && fallback.quic != fallback.udp {
				_ = gateway.unmapPort(cleanup, "udp", fallback.quic, granted.quic)
			}
			granted = mappedEndpoint{}
			gateway = nil
		}
	}
	defer release()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if gateway == nil {
			search, cancel := context.WithTimeout(ctx, 10*time.Second)
			gw, err := findGateway(search)
			cancel()
			if err == nil {
				gateway = gw
			} else {
				log.WithError(err).Debug("Could not discover a port mapping gateway")
			}
		}
		if gateway != nil {
			request, cancel := context.WithTimeout(ctx, 8*time.Second)
			err := renewPortMappings(request, gateway, fallback, &granted, 3*interval)
			cancel()
			ep := granted
			if err == nil {
				if local != listener.LocalNode() || !ep.ip.Equal(advertised.ip) || ep.udp != advertised.udp || ep.tcp != advertised.tcp || ep.quic != advertised.quic {
					publish(ep)
					nextAnnouncement, retry = time.Now(), 5*time.Second
				}
				if !nextAnnouncement.IsZero() && !time.Now().Before(nextAnnouncement) {
					s.announceMappedENR(ctx, listener)
					nextAnnouncement = time.Now().Add(retry)
					retry *= 2
					if retry > 10*time.Minute {
						retry = 10 * time.Minute
					}
				}
			} else {
				log.WithError(err).Debug("Could not renew beacon port mappings")
				release()
				if advertised.ip != nil {
					publish(fallback)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// A peer which only knows the old UDP port cannot request our new record there.
// Reintroduce the same signed identity through a fresh discv5 session: WHOAREYOU
// requests our ENR during the handshake. Retry while old table entries age out.
func (s *Service) announceMappedENR(ctx context.Context, listener mappedListener) {
	var contacts []*enode.Node
	for _, raw := range s.cfg.Discv5BootStrapAddrs {
		if n, err := enode.Parse(enode.ValidSchemes, raw); err == nil {
			contacts = append(contacts, n)
		}
	}
	contacts = append(contacts, listener.AllNodes()...)
	if len(contacts) == 0 {
		return
	}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		log.WithError(err).Debug("Could not open discovery announcement socket")
		return
	}
	probe, err := discover.ListenV5(conn, listener.LocalNode(), discover.Config{PrivateKey: s.privKey})
	if err != nil {
		_ = conn.Close()
		return
	}
	defer probe.Close()
	seen := make(map[enode.ID]bool)
	for _, n := range contacts {
		if ctx.Err() != nil || len(seen) == 3 {
			break
		}
		if n.ID() == listener.Self().ID() || n.IP().To4() == nil || seen[n.ID()] {
			continue
		}
		seen[n.ID()] = true
		_, _ = probe.Ping(n)
	}
}

// Remember each successful grant so partial failures and shutdown can release it.
func renewPortMappings(ctx context.Context, gateway portGateway, local mappedEndpoint, granted *mappedEndpoint, lease time.Duration) error {
	ip, err := gateway.externalIP(ctx)
	if err != nil {
		return err
	}
	if ip.To4() == nil || ip.IsUnspecified() {
		return fmt.Errorf("gateway returned no external IPv4 address")
	}
	granted.ip = ip
	for _, mapping := range []struct {
		protocol string
		inside   int
		outside  *int
	}{
		{"tcp", local.tcp, &granted.tcp}, {"udp", local.udp, &granted.udp}, {"udp", local.quic, &granted.quic},
	} {
		if mapping.inside == 0 {
			continue
		}
		if mapping.outside == &granted.quic && local.quic == local.udp {
			granted.quic = granted.udp
			continue
		}
		preferred := *mapping.outside
		if preferred == 0 {
			preferred = mapping.inside
		}
		port, err := gateway.mapPort(ctx, mapping.protocol, mapping.inside, preferred, lease)
		if err != nil {
			return err
		}
		if port < 1 || port > 65535 {
			return fmt.Errorf("gateway returned invalid %s port %d", mapping.protocol, port)
		}
		*mapping.outside = port
	}
	return nil
}
