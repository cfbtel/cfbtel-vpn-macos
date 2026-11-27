// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

// Package conf reads and writes the small part of the wg-quick format CFBTEL VPN uses: one interface and
// one peer (the office firewall).
package conf

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/curve25519"
)

const KeyLen = 32

type Key [KeyLen]byte

// NewPrivateKey makes a WireGuard private key on this computer.
func NewPrivateKey() (Key, error) {
	var k Key
	if _, err := rand.Read(k[:]); err != nil {
		return Key{}, err
	}
	k[0] &= 248
	k[31] = (k[31] & 127) | 64
	return k, nil
}

func (k Key) Public() Key {
	var p Key
	curve25519.ScalarBaseMult((*[32]byte)(&p), (*[32]byte)(&k))
	return p
}

func (k Key) String() string { return base64.StdEncoding.EncodeToString(k[:]) }
func (k Key) Hex() string    { return hex.EncodeToString(k[:]) }
func (k Key) IsZero() bool   { return k == Key{} }

func ParseKey(s string) (Key, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != KeyLen {
		return Key{}, errors.New("not a valid key")
	}
	var k Key
	copy(k[:], b)
	return k, nil
}

type Peer struct {
	PublicKey    Key
	PresharedKey Key
	Endpoint     string // host:port
	AllowedIPs   []netip.Prefix
	Keepalive    int
}

type Config struct {
	Name       string
	PrivateKey Key
	Addresses  []netip.Prefix
	DNS        []netip.Addr
	MTU        int
	Peer       Peer
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9_=+.-]{1,32}$`)

// NameValid: the same rule as CFBTEL VPN for Windows (letters, digits, _ = + . - ; at most 32).
func NameValid(name string) bool {
	return nameRe.MatchString(name) && name != "." && name != ".."
}

// Parse reads a tunnel in wg-quick format. Only one [Peer] is allowed.
func Parse(text, name string) (*Config, error) {
	if !NameValid(name) {
		return nil, fmt.Errorf("tunnel name %q is not valid", name)
	}
	c := &Config{Name: name}
	section, peers := "", 0
	sc := bufio.NewScanner(strings.NewReader(text))
	for line := 1; sc.Scan(); line++ {
		l := sc.Text()
		if i := strings.IndexByte(l, '#'); i >= 0 {
			l = l[:i]
		}
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		switch strings.ToLower(l) {
		case "[interface]":
			section = "interface"
			continue
		case "[peer]":
			section = "peer"
			peers++
			if peers > 1 {
				return nil, errors.New("only one [Peer] is supported")
			}
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return nil, fmt.Errorf("line %d: expected key = value", line)
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		var err error
		switch section + "." + k {
		case "interface.privatekey":
			c.PrivateKey, err = ParseKey(v)
		case "interface.address":
			for _, a := range list(v) {
				var p netip.Prefix
				if p, err = parsePrefix(a); err != nil {
					break
				}
				c.Addresses = append(c.Addresses, p)
			}
		case "interface.dns":
			for _, a := range list(v) {
				ip, e := netip.ParseAddr(a)
				if e != nil {
					continue // search domains are not used
				}
				c.DNS = append(c.DNS, ip)
			}
		case "interface.mtu":
			c.MTU, err = strconv.Atoi(v)
			if err == nil && (c.MTU < 576 || c.MTU > 65535) {
				err = errors.New("MTU out of range")
			}
		case "interface.listenport":
		case "peer.publickey":
			c.Peer.PublicKey, err = ParseKey(v)
		case "peer.presharedkey":
			c.Peer.PresharedKey, err = ParseKey(v)
		case "peer.endpoint":
			if _, _, e := net.SplitHostPort(v); e != nil {
				err = errors.New("endpoint must be host:port")
			}
			c.Peer.Endpoint = v
		case "peer.allowedips":
			for _, a := range list(v) {
				var p netip.Prefix
				if p, err = parsePrefix(a); err != nil {
					break
				}
				c.Peer.AllowedIPs = append(c.Peer.AllowedIPs, p)
			}
		case "peer.persistentkeepalive":
			if v == "off" {
				break
			}
			c.Peer.Keepalive, err = strconv.Atoi(v)
		default:
			return nil, fmt.Errorf("line %d: %s is not supported", line, k)
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", line, err)
		}
	}
	if c.PrivateKey.IsZero() || peers != 1 || c.Peer.PublicKey.IsZero() || len(c.Addresses) == 0 {
		return nil, errors.New("the tunnel needs a private key, an address and one peer")
	}
	return c, nil
}

func list(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parsePrefix(s string) (netip.Prefix, error) {
	if !strings.Contains(s, "/") {
		a, err := netip.ParseAddr(s)
		if err != nil {
			return netip.Prefix{}, err
		}
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	return netip.ParsePrefix(s)
}

func join[T fmt.Stringer](xs []T) string {
	s := make([]string, len(xs))
	for i, x := range xs {
		s[i] = x.String()
	}
	return strings.Join(s, ", ")
}

// String writes the tunnel back in wg-quick format.
func (c *Config) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\nAddress = %s\n", c.PrivateKey, join(c.Addresses))
	if len(c.DNS) > 0 {
		fmt.Fprintf(&b, "DNS = %s\n", join(c.DNS))
	}
	if c.MTU > 0 {
		fmt.Fprintf(&b, "MTU = %d\n", c.MTU)
	}
	fmt.Fprintf(&b, "\n[Peer]\nPublicKey = %s\n", c.Peer.PublicKey)
	if !c.Peer.PresharedKey.IsZero() {
		fmt.Fprintf(&b, "PresharedKey = %s\n", c.Peer.PresharedKey)
	}
	fmt.Fprintf(&b, "AllowedIPs = %s\n", join(c.Peer.AllowedIPs))
	if c.Peer.Endpoint != "" {
		fmt.Fprintf(&b, "Endpoint = %s\n", c.Peer.Endpoint)
	}
	if c.Peer.Keepalive > 0 {
		fmt.Fprintf(&b, "PersistentKeepalive = %d\n", c.Peer.Keepalive)
	}
	return b.String()
}

// FullTunnel reports whether all IPv4 (or IPv6) traffic goes through the tunnel.
func (c *Config) FullTunnel() (v4, v6 bool) {
	for _, p := range c.Peer.AllowedIPs {
		if p.Bits() == 0 {
			if p.Addr().Is4() {
				v4 = true
			} else {
				v6 = true
			}
		}
	}
	return
}
