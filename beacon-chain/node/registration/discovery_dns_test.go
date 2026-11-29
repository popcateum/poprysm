package registration

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/p2p/dnsdisc"
	"github.com/ethereum/go-ethereum/p2p/enode"
	"github.com/ethereum/go-ethereum/p2p/enr"
)

type zone map[string]string

func (z zone) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := z[name]; ok {
		return []string{v}, nil
	}
	return nil, errors.New("missing record")
}

func TestBeaconDNSBootnodes(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	nodeKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	var r enr.Record
	r.Set(enr.IP(net.IPv4(8, 8, 8, 8)))
	r.Set(enr.TCP(33000))
	r.Set(enr.UDP(32000))
	r.Set(enr.WithEntry("eth2", make([]byte, 16)))
	if err := enode.SignV4(&r, nodeKey); err != nil {
		t.Fatal(err)
	}
	n, err := enode.New(enode.ValidSchemes, &r)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := dnsdisc.MakeTree(2, []*enode.Node{n}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const domain = "beacon.example.org"
	url, err := tree.Sign(key, domain)
	if err != nil {
		t.Fatal(err)
	}
	z := zone(tree.ToTXT(domain))
	// The new node must be usable even when the bundled operator is gone.
	got := beaconDNSBootnodes(url, "offline-operator", z)
	if len(got) != 1 || got[0] != n.String() {
		t.Fatalf("unexpected DNS selection: %v", got)
	}
	wrongKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tree.Sign(wrongKey, domain); err != nil {
		t.Fatal(err)
	}
	got = beaconDNSBootnodes(url, "fallback", zone(tree.ToTXT(domain)))
	if len(got) != 1 || got[0] != "fallback" {
		t.Fatalf("untrusted tree accepted: %v", got)
	}
	got = beaconDNSBootnodes(url, "fallback", zone{})
	if len(got) != 1 || got[0] != "fallback" {
		t.Fatalf("no DNS fallback: %v", got)
	}
}
