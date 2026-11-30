package p2p

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/OffchainLabs/prysm/v7/crypto/rand"
	"github.com/OffchainLabs/prysm/v7/math"

	"github.com/huin/goupnp"
	igd "github.com/huin/goupnp/dcps/internetgateway2"
	"github.com/huin/goupnp/soap"
	natpmp "github.com/jackpal/go-nat-pmp"
	"github.com/libp2p/go-netroute"
)

// A lease is keyed by protocol as TCP and UDP may use the same internal port.
type portGateway interface {
	externalIP(context.Context) (net.IP, error)
	mapPort(ctx context.Context, protocol string, inside, preferred int, lease time.Duration) (int, error)
	unmapPort(ctx context.Context, protocol string, inside, outside int) error
}

const mappingDescription = "Poprysm beacon"

type igdClient interface {
	GetSpecificPortMappingEntryCtx(context.Context, string, uint16, string) (uint16, string, bool, string, uint32, error)
	GetExternalIPAddressCtx(context.Context) (string, error)
	AddPortMappingCtx(context.Context, string, uint16, string, uint16, string, bool, string, uint32) error
	DeletePortMappingCtx(context.Context, string, uint16, string) error
}

type upnpGateway struct {
	client igdClient
	inside net.IP
}

func discoverPortGateway(ctx context.Context) (portGateway, error) {
	devices, err := goupnp.DiscoverDevicesCtx(ctx, "urn:schemas-upnp-org:device:InternetGatewayDevice:1")
	if err == nil {
		for _, device := range devices {
			if device.Err != nil || device.Root == nil || device.LocalAddr.To4() == nil {
				continue
			}
			var candidates []igdClient
			device.Root.Device.VisitServices(func(service *goupnp.Service) {
				client := goupnp.ServiceClient{SOAPClient: service.NewSOAPClient(), Service: service, RootDevice: device.Root, Location: device.Location}
				switch service.ServiceType {
				case igd.URN_WANIPConnection_2:
					candidates = append([]igdClient{&igd.WANIPConnection2{ServiceClient: client}}, candidates...)
				case igd.URN_WANIPConnection_1:
					candidates = append(candidates, &igd.WANIPConnection1{ServiceClient: client})
				case igd.URN_WANPPPConnection_1:
					candidates = append(candidates, &igd.WANPPPConnection1{ServiceClient: client})
				}
			})
			for _, client := range candidates {
				g := &upnpGateway{client, device.LocalAddr}
				if ip, err := g.externalIP(ctx); err == nil && ip.To4() != nil && !ip.IsUnspecified() {
					return g, nil
				}
			}
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Preserve libp2p's NAT-PMP fallback on gateways without UPnP.
	routes, err := netroute.New()
	if err != nil {
		return nil, err
	}
	_, gateway, _, err := routes.Route(net.IPv4zero)
	if err != nil {
		return nil, err
	}
	if gateway.To4() == nil || gateway.IsUnspecified() {
		return nil, errors.New("no IPv4 port mapping gateway")
	}
	pmp := pmpGateway{natpmp.NewClientWithTimeout(gateway, 2*time.Second)}
	_, err = pmp.externalIP(ctx)
	return pmp, err
}

func (g *upnpGateway) externalIP(ctx context.Context) (net.IP, error) {
	ip, err := g.client.GetExternalIPAddressCtx(ctx)
	return net.ParseIP(ip), err
}

func (g *upnpGateway) mapPort(ctx context.Context, proto string, inside, preferred int, lease time.Duration) (int, error) {
	protocol := strings.ToUpper(proto)
	port := uint16(preferred)
	seconds := uint32(lease / time.Second)
	for attempt := 0; attempt < 5; attempt++ {
		err := g.client.AddPortMappingCtx(ctx, "", port, protocol, uint16(inside), g.inside.String(), true, mappingDescription, seconds)
		if err == nil {
			return math.Int(uint64(port))
		}
		var fault *soap.SOAPFaultError
		if !errors.As(err, &fault) {
			return 0, err
		}
		switch fault.Detail.UPnPError.Errorcode {
		case 725: // OnlyPermanentLeasesSupported
			if seconds == 0 {
				return 0, err
			}
			seconds = 0
		case 718, 729: // Port already in use.
			if v2, ok := g.client.(*igd.WANIPConnection2); ok {
				assigned, err := v2.AddAnyPortMappingCtx(ctx, "", port, protocol, uint16(inside), g.inside.String(), true, mappingDescription, seconds)
				if err != nil && seconds != 0 && errors.As(err, &fault) && fault.Detail.UPnPError.Errorcode == 725 {
					seconds = 0
					continue
				}
				if err != nil {
					return 0, err
				}
				return math.Int(uint64(assigned))
			}
			port = 49152 + uint16(rand.NewGenerator().Intn(16384))
		default:
			return 0, err
		}
	}
	return 0, errors.New("gateway did not grant a port mapping")
}

func (g *upnpGateway) unmapPort(ctx context.Context, protocol string, inside, outside int) error {
	// The old port may already have been assigned to another device.
	proto := strings.ToUpper(protocol)
	internal, host, _, description, _, err := g.client.GetSpecificPortMappingEntryCtx(ctx, "", uint16(outside), proto)
	if err != nil {
		return err
	}
	if uint64(internal) != uint64(inside) || !g.inside.Equal(net.ParseIP(host)) || description != mappingDescription {
		return nil
	}
	return g.client.DeletePortMappingCtx(ctx, "", uint16(outside), proto)
}

type pmpGateway struct{ client *natpmp.Client }

func (g pmpGateway) externalIP(context.Context) (net.IP, error) {
	reply, err := g.client.GetExternalAddress()
	if err != nil {
		return nil, err
	}
	return net.IP(reply.ExternalIPAddress[:]), nil
}
func (g pmpGateway) mapPort(_ context.Context, protocol string, inside, preferred int, lease time.Duration) (int, error) {
	reply, err := g.client.AddPortMapping(protocol, inside, preferred, int(lease/time.Second))
	if err != nil {
		return 0, err
	}
	return int(reply.MappedExternalPort), nil
}
func (g pmpGateway) unmapPort(_ context.Context, protocol string, inside, _ int) error {
	_, err := g.client.AddPortMapping(protocol, inside, 0, 0)
	return err
}
