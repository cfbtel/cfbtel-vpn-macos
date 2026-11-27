// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

package tunnel

import (
	"bufio"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/conf"
)

// Routes lists the prefixes to send into the tunnel. A default route (0.0.0.0/0, ::/0) becomes two halves
// so it wins over the Mac's own default route without replacing it, the same as wg-quick does.
func Routes(c *conf.Config) (via []netip.Prefix, full4, full6 bool) {
	seen := map[netip.Prefix]bool{}
	add := func(p netip.Prefix) {
		if p = p.Masked(); !seen[p] {
			seen[p] = true
			via = append(via, p)
		}
	}
	for _, p := range c.Peer.AllowedIPs {
		switch {
		case p.Bits() == 0 && p.Addr().Is4():
			full4 = true
			add(netip.MustParsePrefix("0.0.0.0/1"))
			add(netip.MustParsePrefix("128.0.0.0/1"))
		case p.Bits() == 0:
			full6 = true
			add(netip.MustParsePrefix("::/1"))
			add(netip.MustParsePrefix("8000::/1"))
		default:
			add(p)
		}
	}
	return
}

// UAPI is the WireGuard configuration in the form wireguard-go reads.
func UAPI(c *conf.Config, endpoint netip.AddrPort) string {
	var b strings.Builder
	fmt.Fprintf(&b, "private_key=%s\nreplace_peers=true\npublic_key=%s\n", c.PrivateKey.Hex(), c.Peer.PublicKey.Hex())
	if !c.Peer.PresharedKey.IsZero() {
		fmt.Fprintf(&b, "preshared_key=%s\n", c.Peer.PresharedKey.Hex())
	}
	if endpoint.IsValid() {
		fmt.Fprintf(&b, "endpoint=%s\n", endpoint)
	}
	if c.Peer.Keepalive > 0 {
		fmt.Fprintf(&b, "persistent_keepalive_interval=%d\n", c.Peer.Keepalive)
	}
	b.WriteString("replace_allowed_ips=true\n")
	for _, p := range c.Peer.AllowedIPs {
		fmt.Fprintf(&b, "allowed_ip=%s\n", p.Masked())
	}
	return b.String()
}

// Stats is what wireguard-go reports for the office.
type Stats struct {
	Rx, Tx    uint64
	Handshake time.Time // zero = never
}

func ParseStats(uapi string) Stats {
	var s Stats
	var sec, nsec int64
	sc := bufio.NewScanner(strings.NewReader(uapi))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "=")
		n, _ := strconv.ParseInt(v, 10, 64)
		switch k {
		case "rx_bytes":
			s.Rx += uint64(n)
		case "tx_bytes":
			s.Tx += uint64(n)
		case "last_handshake_time_sec":
			sec = n
		case "last_handshake_time_nsec":
			nsec = n
		}
	}
	if sec > 0 {
		s.Handshake = time.Unix(sec, nsec)
	}
	return s
}

// DefaultGateway reads `netstat -nr -f inet|inet6` and returns the Mac's own default gateway (not a VPN
// interface's), or "" if there is none.
func DefaultGateway(netstat string) string {
	sc := bufio.NewScanner(strings.NewReader(netstat))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || f[0] != "default" {
			continue
		}
		gw, iface := f[1], f[len(f)-1]
		if strings.HasPrefix(iface, "utun") || strings.HasPrefix(gw, "link#") {
			continue
		}
		if a, err := netip.ParseAddr(strings.SplitN(gw, "%", 2)[0]); err == nil && a.IsValid() {
			return gw
		}
	}
	return ""
}

// NetworkServices reads `networksetup -listallnetworkservices`; disabled services (marked *) are skipped.
func NetworkServices(out string) []string {
	var svcs []string
	sc := bufio.NewScanner(strings.NewReader(out))
	first := true
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if first {
			first = false
			if strings.Contains(l, "asterisk") {
				continue
			}
		}
		if l == "" || strings.HasPrefix(l, "*") {
			continue
		}
		svcs = append(svcs, l)
	}
	return svcs
}

// DNSServers reads `networksetup -getdnsservers <service>`; none set → empty list.
func DNSServers(out string) []string {
	var s []string
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if _, err := netip.ParseAddr(l); err == nil {
			s = append(s, l)
		}
	}
	return s
}
