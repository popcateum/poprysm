package p2p

import (
	"context"
	"encoding/xml"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/huin/goupnp"
	igd "github.com/huin/goupnp/dcps/internetgateway2"
	"github.com/huin/goupnp/soap"
)

// Exercise the IGDv2 SOAP request/response path, including the router assigning
// an unexpected external port, and retaining a mapping that now belongs to a different device.
func TestIGDAssignedPorts(t *testing.T) {
	var deleted []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Body struct {
				Action struct {
					XMLName  xml.Name
					Protocol string `xml:"NewProtocol"`
					Internal int    `xml:"NewInternalPort"`
					External int    `xml:"NewExternalPort"`
					Lease    int    `xml:"NewLeaseDuration"`
				} `xml:",any"`
			} `xml:"Body"`
		}
		if err := xml.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		a := request.Body.Action
		const start = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>`
		const end = `</s:Body></s:Envelope>`
		w.Header().Set("Content-Type", "text/xml")
		var result string
		switch a.XMLName.Local {
		case "GetExternalIPAddress":
			result = "<NewExternalIPAddress>203.0.113.5</NewExternalIPAddress>"
		case "AddPortMapping":
			w.WriteHeader(http.StatusInternalServerError)
			if _, err := fmt.Fprint(w, start+`<s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>718</errorCode></UPnPError></detail></s:Fault>`+end); err != nil {
				t.Error(err)
			}
			return
		case "AddAnyPortMapping":
			port := 51001
			if a.Protocol == "UDP" {
				if a.Lease != 0 {
					w.WriteHeader(http.StatusInternalServerError)
					if _, err := fmt.Fprint(w, start+`<s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>725</errorCode></UPnPError></detail></s:Fault>`+end); err != nil {
						t.Error(err)
					}
					return
				}
				port = 51002
			}
			if a.Internal != 32000 {
				t.Errorf("wrong inside port %d", a.Internal)
			}
			result = "<NewReservedPort>" + strconv.Itoa(port) + "</NewReservedPort>"
		case "GetSpecificPortMappingEntry":
			host := "192.168.1.10"
			if a.External == 51002 {
				host = "192.168.1.11"
			} // The UDP port has since been reassigned.
			result = "<NewInternalPort>32000</NewInternalPort><NewInternalClient>" + host + "</NewInternalClient><NewEnabled>1</NewEnabled><NewPortMappingDescription>Poprysm beacon</NewPortMappingDescription><NewLeaseDuration>90</NewLeaseDuration>"
		case "DeletePortMapping":
			deleted = append(deleted, a.External)
		default:
			t.Errorf("unexpected SOAP request %s", a.XMLName.Local)
		}
		if _, err := fmt.Fprintf(w, "%s<u:%sResponse xmlns:u=%q>%s</u:%sResponse>%s", start, a.XMLName.Local, igd.URN_WANIPConnection_2, result, a.XMLName.Local, end); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	require.NoError(t, err)
	g := &upnpGateway{&igd.WANIPConnection2{ServiceClient: goupnp.ServiceClient{SOAPClient: soap.NewSOAPClient(*u)}}, net.ParseIP("192.168.1.10")}
	var granted mappedEndpoint
	ctx := context.Background()
	require.NoError(t, renewPortMappings(ctx, g, mappedEndpoint{ip: g.inside, tcp: 32000, udp: 32000}, &granted, 90*time.Second))
	require.Equal(t, 51001, granted.tcp)
	require.Equal(t, 51002, granted.udp)
	require.Equal(t, "203.0.113.5", granted.ip.String())
	require.NoError(t, g.unmapPort(ctx, "tcp", 32000, granted.tcp))
	require.NoError(t, g.unmapPort(ctx, "udp", 32000, granted.udp))
	if len(deleted) != 1 || deleted[0] != granted.tcp {
		t.Fatalf("unexpected removed ports %v", deleted)
	}
}
