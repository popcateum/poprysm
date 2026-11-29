package registration

import (
	"context"
	"net"
	"time"

	"github.com/ethereum/go-ethereum/p2p/dnsdisc"
	"github.com/ethereum/go-ethereum/p2p/enr"
)

// Bound the complete lookup, including traversal of the signed tree.
type deadlineResolver struct {
	resolver dnsdisc.Resolver
	deadline time.Time
}

func (r deadlineResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	ctx, cancel := context.WithDeadline(ctx, r.deadline)
	defer cancel()
	return r.resolver.LookupTXT(ctx, name)
}

func beaconDNSBootnodes(url, fallback string, resolver dnsdisc.Resolver) []string {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	client := dnsdisc.NewClient(dnsdisc.Config{
		Timeout: 3 * time.Second, RateLimit: 50,
		Resolver: deadlineResolver{resolver: resolver, deadline: time.Now().Add(10 * time.Second)},
	})
	tree, err := client.SyncTree(url)
	if err != nil {
		log.WithError(err).Warn("Beacon DNS discovery unavailable; using bundled bootnode")
		return []string{fallback}
	}
	var records []string
	for _, n := range tree.Nodes() {
		var fork []byte
		if n.IP().IsGlobalUnicast() && !n.IP().IsPrivate() && n.TCP() > 0 && n.UDP() > 0 && n.Load(enr.WithEntry("eth2", &fork)) == nil && len(fork) == 16 {
			records = append(records, n.String())
		}
	}
	if len(records) == 0 {
		log.Warn("Beacon DNS tree has no usable records; using bundled bootnode")
		return []string{fallback}
	}
	log.WithField("nodes", len(records)).Info("Loaded signed Popcateum beacon discovery tree")
	return records
}
