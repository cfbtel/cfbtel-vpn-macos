package conf

import (
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	k, err := NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	p, _ := NewPrivateKey()
	in := "[Interface]\nPrivateKey = " + k.String() + "\nAddress = 10.1.2.3/32, fd00::3/128\nDNS = 10.1.0.1\n\n[Peer]\nPublicKey = " + p.Public().String() +
		"\nAllowedIPs = 10.1.0.0/16\nEndpoint = office.example.com:51820\nPersistentKeepalive = 25\n"
	c, err := Parse(in, "CFBTEL-Main")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := Parse(c.String(), "CFBTEL-Main")
	if err != nil {
		t.Fatal(err)
	}
	if c2.String() != c.String() || len(c.Addresses) != 2 || c.Peer.Keepalive != 25 {
		t.Fatalf("round trip differs:\n%s\n%s", c, c2)
	}
	if v4, _ := c.FullTunnel(); v4 {
		t.Fatal("not a full tunnel")
	}
}

func TestRejects(t *testing.T) {
	for _, bad := range []string{
		"[Interface]\nPrivateKey = x\n",
		"[Interface]\nPostUp = rm -rf /\n",
		"[Peer]\n[Peer]\n",
	} {
		if _, err := Parse(bad, "x"); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if NameValid("../etc") || NameValid(strings.Repeat("a", 33)) || !NameValid("CFBTEL-Costa_Mesa") {
		t.Fatal("name rules")
	}
}

func TestPublicKey(t *testing.T) {
	// RFC 7748 test vector (Alice).
	k, _ := ParseKey("dwdtCnMYpX08FsFyUbJmRd9ML4frwJkqsXf7pR25LCo=")
	if got := k.Public().String(); got != "hSDwCYkwp1R0i33ctD73Wg2/Og0mOBr066SpjqqbTmo=" {
		t.Fatalf("public key %s", got)
	}
}
