// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/conf"
)

type Logf func(format string, args ...any)

// Tunnel is one running office connection: a utun interface driven by wireguard-go in this process.
type Tunnel struct {
	Cfg      *conf.Config
	Iface    string
	Since    time.Time
	Endpoint netip.AddrPort

	dev          *device.Device
	full4, full6 bool
	logf         Logf

	mu   sync.Mutex
	gw   string // gateway of the host route to the office, for full tunnels
	done chan struct{}
	wg   sync.WaitGroup
}

func run(logf Logf, name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if logf != nil {
			logf("%s %s: %v %s", name, strings.Join(args, " "), err, msg)
		}
		if msg != "" {
			return fmt.Errorf("%s: %s", name, msg)
		}
		return fmt.Errorf("%s: %v", name, err)
	}
	return nil
}

func resolve(ctx context.Context, hostport string) (netip.AddrPort, error) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return netip.AddrPort{}, err
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return netip.AddrPort{}, err
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return netip.AddrPortFrom(a.Unmap(), uint16(p)), nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("couldn't find the office %s: %v", host, err)
	}
	for _, a := range addrs { // IPv4 first: most office firewalls only answer there
		if a.Unmap().Is4() {
			return netip.AddrPortFrom(a.Unmap(), uint16(p)), nil
		}
	}
	if len(addrs) == 0 {
		return netip.AddrPort{}, fmt.Errorf("couldn't find the office %s", host)
	}
	return netip.AddrPortFrom(addrs[0], uint16(p)), nil
}

func defaultGateway(v6 bool) string {
	fam := "inet"
	if v6 {
		fam = "inet6"
	}
	out, err := exec.Command("/usr/sbin/netstat", "-nr", "-f", fam).Output()
	if err != nil {
		return ""
	}
	return DefaultGateway(string(out))
}

// Up brings the tunnel up. On error everything that was set up is undone.
func Up(c *conf.Config, logf Logf) (t *Tunnel, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ep, err := resolve(ctx, c.Peer.Endpoint)
	if err != nil {
		return nil, err
	}
	mtu := c.MTU
	if mtu == 0 {
		mtu = 1420
		if ep.Addr().Is6() {
			mtu = 1400
		}
	}
	tdev, err := tun.CreateTUN("utun", mtu)
	if err != nil {
		return nil, fmt.Errorf("couldn't create the VPN interface: %v", err)
	}
	name, _ := tdev.Name()
	logger := &device.Logger{
		Verbosef: device.DiscardLogf,
		Errorf:   func(f string, a ...any) { logf("[%s] "+f, append([]any{c.Name}, a...)...) },
	}
	dev := device.NewDevice(tdev, conn.NewDefaultBind(), logger)
	t = &Tunnel{Cfg: c, Iface: name, Endpoint: ep, dev: dev, logf: logf, done: make(chan struct{})}
	defer func() {
		if err != nil {
			t.Down()
			t = nil
		}
	}()
	if err = dev.IpcSet(UAPI(c, ep)); err != nil {
		return t, fmt.Errorf("couldn't apply the VPN settings: %v", err)
	}
	if err = dev.Up(); err != nil {
		return t, err
	}
	for _, a := range c.Addresses {
		if a.Addr().Is4() {
			err = run(logf, "/sbin/ifconfig", name, "inet", a.String(), a.Addr().String(), "alias")
		} else {
			err = run(logf, "/sbin/ifconfig", name, "inet6", a.String(), "alias")
		}
		if err != nil {
			return t, err
		}
	}
	if err = run(logf, "/sbin/ifconfig", name, "mtu", strconv.Itoa(mtu), "up"); err != nil {
		return t, err
	}
	via, full4, full6 := Routes(c)
	t.full4, t.full6 = full4, full6
	// The office itself must stay reachable outside the tunnel, or a full tunnel would swallow its own packets.
	if ((full4 && ep.Addr().Is4()) || (full6 && ep.Addr().Is6())) && !ep.Addr().IsLoopback() {
		t.fixEndpointRoute()
	}
	for _, p := range via {
		fam := "-inet"
		if p.Addr().Is6() {
			fam = "-inet6"
		}
		if e := run(logf, "/sbin/route", "-q", "-n", "add", fam, p.String(), "-interface", name); e != nil && !strings.Contains(e.Error(), "File exists") {
			return t, fmt.Errorf("couldn't add the route to %s: %v", p, e)
		}
	}
	t.Since = time.Now()
	if t.full4 || t.full6 {
		t.wg.Add(1)
		go t.watchGateway()
	}
	logf("[%s] up on %s, office %s", c.Name, name, ep)
	return t, nil
}

func (t *Tunnel) endpointFamily() (string, string) {
	if t.Endpoint.Addr().Is6() {
		return "-inet6", t.Endpoint.Addr().String() + "/128"
	}
	return "-inet", t.Endpoint.Addr().String() + "/32"
}

// fixEndpointRoute keeps a host route to the office through the Mac's real gateway (Wi-Fi changes etc.).
func (t *Tunnel) fixEndpointRoute() {
	gw := defaultGateway(t.Endpoint.Addr().Is6())
	t.mu.Lock()
	defer t.mu.Unlock()
	if gw == t.gw {
		return
	}
	fam, host := t.endpointFamily()
	if t.gw != "" {
		run(nil, "/sbin/route", "-q", "-n", "delete", fam, host, "-gateway", t.gw)
	}
	t.gw = ""
	if gw == "" {
		return
	}
	if err := run(t.logf, "/sbin/route", "-q", "-n", "add", fam, host, "-gateway", gw); err == nil || strings.Contains(err.Error(), "File exists") {
		t.gw = gw
	}
}

func (t *Tunnel) watchGateway() {
	defer t.wg.Done()
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-t.done:
			return
		case <-tick.C:
			t.fixEndpointRoute()
		}
	}
}

// Down removes the tunnel. Routes through the interface go away with it.
func (t *Tunnel) Down() {
	select {
	case <-t.done:
	default:
		close(t.done)
	}
	t.wg.Wait()
	t.mu.Lock()
	if t.gw != "" {
		fam, host := t.endpointFamily()
		run(nil, "/sbin/route", "-q", "-n", "delete", fam, host, "-gateway", t.gw)
		t.gw = ""
	}
	t.mu.Unlock()
	if t.dev != nil {
		t.dev.Close()
		t.dev = nil
		t.logf("[%s] down", t.Cfg.Name)
	}
}

func (t *Tunnel) Stats() (Stats, error) {
	if t.dev == nil {
		return Stats{}, errors.New("not running")
	}
	s, err := t.dev.IpcGet()
	if err != nil {
		return Stats{}, err
	}
	return ParseStats(s), nil
}
