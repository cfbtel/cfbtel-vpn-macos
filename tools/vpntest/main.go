// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

// vpntest checks an installed CFBTEL VPN end to end on a Mac (used by the GitHub macOS runner):
// it runs a test office (a WireGuard peer in user space on 127.0.0.1, with a web page and a DNS relay
// inside the tunnel), adds it to the CFBTEL VPN service, connects, loads the page and resolves names
// through the tunnel, then disconnects and checks that the Mac's DNS settings are back as they were.
//
//	sudo vpntest [-hold 60s]
//
// While connected it writes /tmp/vpntest.ready and waits up to -hold for /tmp/vpntest.done
// (so a screenshot of the app can be taken). Exit code 0 = everything passed.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/conf"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/ipc"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/store"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/tunnel"
)

const (
	name      = "CI-Test"
	office    = "CI Test Office"
	page      = "CFBTEL VPN test OK"
	readyFile = "/tmp/vpntest.ready"
	doneFile  = "/tmp/vpntest.done"
)

var (
	peerAddr   = netip.MustParseAddr("10.99.0.1")
	clientAddr = netip.MustParsePrefix("10.99.0.2/32")
	failed     bool
	dnsQueries atomic.Int64
)

func check(ok bool, format string, args ...any) {
	if ok {
		fmt.Printf("PASS  "+format+"\n", args...)
	} else {
		failed = true
		fmt.Printf("FAIL  "+format+"\n", args...)
	}
}

func call(op string, out any) error {
	return ipc.Call(ipc.Request{Op: op, Name: name}, out, 30*time.Second)
}

func tunnelStatus() (ipc.TunnelStatus, bool) {
	var st ipc.Status
	if err := call("status", &st); err != nil {
		log.Printf("status: %v", err)
		return ipc.TunnelStatus{}, false
	}
	for _, t := range st.Tunnels {
		if t.Name == name {
			return t, true
		}
	}
	return ipc.TunnelStatus{}, false
}

// dnsSettings returns "service: servers" for every enabled network service.
func dnsSettings() map[string]string {
	out, err := exec.Command("/usr/sbin/networksetup", "-listallnetworkservices").Output()
	if err != nil {
		log.Fatalf("networksetup: %v", err)
	}
	m := map[string]string{}
	for _, svc := range tunnel.NetworkServices(string(out)) {
		b, _ := exec.Command("/usr/sbin/networksetup", "-getdnsservers", svc).Output()
		servers := tunnel.DNSServers(string(b))
		m[svc] = strings.Join(servers, ",")
	}
	return m
}

func startPeer(peerKey, clientPub conf.Key, port int) *netstack.Net {
	tdev, tnet, err := netstack.CreateNetTUN([]netip.Addr{peerAddr}, nil, 1420)
	if err != nil {
		log.Fatalf("test office: %v", err)
	}
	dev := device.NewDevice(tdev, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, "[test office] "))
	cfg := fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=%s\n", peerKey.Hex(), port, clientPub.Hex(), clientAddr)
	if err := dev.IpcSet(cfg); err != nil {
		log.Fatalf("test office: %v", err)
	}
	if err := dev.Up(); err != nil {
		log.Fatalf("test office: %v", err)
	}

	ln, err := tnet.ListenTCP(&net.TCPAddr{IP: peerAddr.AsSlice(), Port: 80})
	if err != nil {
		log.Fatalf("test office web page: %v", err)
	}
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, page) }))

	// DNS inside the tunnel: relay each query to a public resolver, so the Mac keeps resolving names.
	uc, err := tnet.ListenUDP(&net.UDPAddr{IP: peerAddr.AsSlice(), Port: 53})
	if err != nil {
		log.Fatalf("test office DNS: %v", err)
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := uc.ReadFrom(buf)
			if err != nil {
				return
			}
			q := slices.Clone(buf[:n])
			dnsQueries.Add(1)
			go func() {
				up, err := net.Dial("udp", "1.1.1.1:53")
				if err != nil {
					return
				}
				defer up.Close()
				up.SetDeadline(time.Now().Add(5 * time.Second))
				if _, err := up.Write(q); err != nil {
					return
				}
				ans := make([]byte, 4096)
				m, err := up.Read(ans)
				if err == nil {
					uc.WriteTo(ans[:m], from)
				}
			}()
		}
	}()
	return tnet
}

func waitFor(timeout time.Duration, cond func() bool) bool {
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		if cond() {
			return true
		}
		time.Sleep(500 * time.Millisecond)
	}
	return cond()
}

func main() {
	hold := flag.Duration("hold", 0, "stay connected this long (or until "+doneFile+" exists) before disconnecting")
	port := flag.Int("port", 51820, "UDP port of the test office on 127.0.0.1")
	flag.Parse()
	log.SetFlags(0)
	if os.Geteuid() != 0 {
		log.Fatal("run it with sudo")
	}
	os.Remove(readyFile)
	os.Remove(doneFile)

	clientKey, _ := conf.NewPrivateKey()
	peerKey, _ := conf.NewPrivateKey()
	startPeer(peerKey, clientKey.Public(), *port)

	text := fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = %s\nDNS = %s\n\n[Peer]\nPublicKey = %s\nEndpoint = 127.0.0.1:%d\nAllowedIPs = 10.99.0.0/24\nPersistentKeepalive = 25\n",
		clientKey, clientAddr, peerAddr, peerKey.Public(), *port)
	cfg, err := conf.Parse(text, name)
	if err != nil {
		log.Fatalf("test config: %v", err)
	}
	if err := store.Save(cfg, store.Meta{Office: office, Device: "GitHub runner", Added: time.Now()}); err != nil {
		log.Fatalf("saving the test office: %v", err)
	}
	before := dnsSettings()
	fmt.Printf("DNS before: %v\n", before)

	// 1. Connect.
	err = call("connect", nil)
	check(err == nil, "connect (%v)", err)
	var st ipc.TunnelStatus
	up := waitFor(30*time.Second, func() bool {
		var ok bool
		st, ok = tunnelStatus()
		return ok && st.State == "on" && st.Handshake > 0
	})
	check(up, "tunnel on with a handshake (state %q, handshake %d, iface %s, error %q)", st.State, st.Handshake, st.Iface, st.Error)
	check(st.Office == office, "office name shown (%q)", st.Office)

	// 2. A web page in the office, through the tunnel.
	client := &http.Client{Timeout: 10 * time.Second}
	body := ""
	if resp, err := client.Get("http://" + peerAddr.String() + "/"); err == nil {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		body = string(b)
	} else {
		body = err.Error()
	}
	check(body == page, "web page through the tunnel (%q)", body)
	if out, err := exec.Command("/sbin/route", "-n", "get", peerAddr.String()).Output(); err == nil {
		check(strings.Contains(string(out), "interface: "+st.Iface), "route to the office goes through %s", st.Iface)
	}

	// 3. DNS through the tunnel.
	during := dnsSettings()
	fmt.Printf("DNS while connected: %v\n", during)
	allSet := len(during) > 0
	for _, v := range during {
		if v != peerAddr.String() {
			allSet = false
		}
	}
	check(allSet, "office DNS set on every network service")
	n0 := dnsQueries.Load()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	addrs, err := net.DefaultResolver.LookupHost(ctx, fmt.Sprintf("ci%d.github.com", time.Now().UnixNano()%1e6))
	cancel()
	fmt.Printf("lookup: %v %v\n", addrs, err)
	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	addrs, err = net.DefaultResolver.LookupHost(ctx, "www.apple.com")
	cancel()
	check(err == nil && len(addrs) > 0, "names resolve while connected (www.apple.com: %v %v)", addrs, err)
	check(dnsQueries.Load() > n0, "DNS questions went through the tunnel (%d)", dnsQueries.Load()-n0)

	// 4. Stay connected for the screenshot.
	if *hold > 0 {
		os.WriteFile(readyFile, []byte("ready\n"), 0o644)
		fmt.Printf("connected; waiting up to %s for %s\n", *hold, doneFile)
		waitFor(*hold, func() bool { _, err := os.Stat(doneFile); return err == nil })
	}

	// 5. Disconnect and check the Mac is as before.
	err = call("disconnect", nil)
	check(err == nil, "disconnect (%v)", err)
	down := waitFor(15*time.Second, func() bool { s, ok := tunnelStatus(); return ok && s.State == "off" })
	check(down, "tunnel off")
	after := dnsSettings()
	fmt.Printf("DNS after: %v\n", after)
	same := len(after) == len(before)
	for k, v := range before {
		if after[k] != v {
			same = false
		}
	}
	check(same, "DNS settings restored")
	if out, err := exec.Command("/sbin/route", "-n", "get", peerAddr.String()).CombinedOutput(); err == nil || len(out) > 0 {
		check(st.Iface == "" || !strings.Contains(string(out), "interface: "+st.Iface), "office route removed")
	}
	_, err = os.Stat("/Library/Application Support/CFBTEL VPN/dns-backup.json")
	check(os.IsNotExist(err), "no DNS backup left behind")

	// 6. Remove the test office.
	err = call("remove", nil)
	check(err == nil, "remove the test office (%v)", err)

	if failed {
		fmt.Println("RESULT: FAILED")
		os.Exit(1)
	}
	fmt.Println("RESULT: all checks passed")
}
