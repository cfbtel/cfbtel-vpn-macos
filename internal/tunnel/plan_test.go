package tunnel

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/conf"
)

const sample = `[Interface]
PrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=
Address = 10.0.70.9/32
DNS = 10.0.0.1, corp.example
MTU = 1380

[Peer]
PublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=
PresharedKey = /UwcSPg38hW/D9Y3tcS1FOV0K1wuURMbS0sesJEP5ak=
AllowedIPs = 10.0.0.0/16, 0.0.0.0/0
Endpoint = vpn.example.com:51820
PersistentKeepalive = 25
`

func TestRoutesFullTunnel(t *testing.T) {
	c, err := conf.Parse(sample, "CFBTEL-Office")
	if err != nil {
		t.Fatal(err)
	}
	via, full4, full6 := Routes(c)
	if !full4 || full6 {
		t.Fatalf("full4=%v full6=%v", full4, full6)
	}
	got := []string{}
	for _, p := range via {
		got = append(got, p.String())
	}
	if strings.Join(got, " ") != "10.0.0.0/16 0.0.0.0/1 128.0.0.0/1" {
		t.Fatalf("routes %v", got)
	}
}

func TestUAPI(t *testing.T) {
	c, _ := conf.Parse(sample, "CFBTEL-Office")
	u := UAPI(c, netip.MustParseAddrPort("203.0.113.5:51820"))
	for _, want := range []string{"private_key=c8", "replace_peers=true", "public_key=c53201", "preshared_key=", "endpoint=203.0.113.5:51820", "persistent_keepalive_interval=25", "allowed_ip=10.0.0.0/16", "allowed_ip=0.0.0.0/0"} {
		if !strings.Contains(u, want) {
			t.Errorf("missing %q in\n%s", want, u)
		}
	}
}

func TestParseStats(t *testing.T) {
	s := ParseStats("public_key=ab\nrx_bytes=1500\ntx_bytes=700\nlast_handshake_time_sec=1700000000\nlast_handshake_time_nsec=5\n")
	if s.Rx != 1500 || s.Tx != 700 || !s.Handshake.Equal(time.Unix(1700000000, 5)) {
		t.Fatalf("%+v", s)
	}
	if !ParseStats("last_handshake_time_sec=0\n").Handshake.IsZero() {
		t.Fatal("never handshaken should be zero")
	}
}

func TestDefaultGateway(t *testing.T) {
	out := `Routing tables

Internet:
Destination        Gateway            Flags               Netif Expire
default            link#21            UCSIg               utun4
default            192.168.1.1        UGScg                 en0
0/1                utun4              USc                 utun4
`
	if g := DefaultGateway(out); g != "192.168.1.1" {
		t.Fatalf("got %q", g)
	}
	if g := DefaultGateway("default fe80::1%en0 UGcIg en0\n"); g != "fe80::1%en0" {
		t.Fatalf("v6 got %q", g)
	}
}

func TestNetworkSetupParsing(t *testing.T) {
	svcs := NetworkServices("An asterisk (*) denotes that a network service is disabled.\nWi-Fi\n*Bluetooth PAN\nThunderbolt Bridge\n")
	if strings.Join(svcs, "|") != "Wi-Fi|Thunderbolt Bridge" {
		t.Fatalf("%v", svcs)
	}
	if len(DNSServers("There aren't any DNS Servers set on Wi-Fi.\n")) != 0 {
		t.Fatal("expected none")
	}
	if s := DNSServers("1.1.1.1\n8.8.8.8\n"); len(s) != 2 {
		t.Fatalf("%v", s)
	}
}
