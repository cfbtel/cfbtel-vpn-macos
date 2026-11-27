// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/diag"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/ipc"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/speedtest"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/version"
)

// ---- Speed test (Cloudflare) ----

type SpeedProgress struct {
	Phase    string           `json:"phase"` // latency, download, upload, done
	Fraction float64          `json:"fraction"`
	Mbps     float64          `json:"mbps"`
	Result   speedtest.Result `json:"result"`
}

func (a *App) SpeedTest() (*speedtest.Result, error) {
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	if a.speedStop != nil {
		a.mu.Unlock()
		cancel()
		return nil, errors.New("A speed test is already running.")
	}
	a.speedStop = cancel
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.speedStop = nil; a.mu.Unlock(); cancel() }()

	phases := map[speedtest.Phase]string{speedtest.PhaseLatency: "latency", speedtest.PhaseDownload: "download", speedtest.PhaseUpload: "upload", speedtest.PhaseDone: "done"}
	r, err := speedtest.New().Run(ctx, func(p speedtest.Progress) {
		runtime.EventsEmit(a.ctx, "speed:progress", SpeedProgress{Phase: phases[p.Phase], Fraction: p.Fraction, Mbps: p.Mbps, Result: p.Result})
	})
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, errors.New("Stopped.")
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (a *App) StopSpeedTest() {
	a.mu.Lock()
	if a.speedStop != nil {
		a.speedStop()
	}
	a.mu.Unlock()
}

// ---- Diagnostics and support ----

type DiagCheck struct {
	Group  string `json:"group"`
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn, fail
	Detail string `json:"detail"`
}

type DiagResult struct {
	Checks   []DiagCheck `json:"checks"`
	Problems int         `json:"problems"`
	Warnings int         `json:"warnings"`
	Computer string      `json:"computer"`
	DeviceID string      `json:"device_id"`
}

type diagRun struct {
	result     DiagResult
	report     string
	publicKeys []string
}

func statusName(s diag.Status) string {
	switch s {
	case diag.OK:
		return "ok"
	case diag.Warn:
		return "warn"
	}
	return "fail"
}

var pingTime = regexp.MustCompile(`time[=<]([\d.]+) ms`)

func ping(ctx context.Context, ip netip.Addr) (time.Duration, error) {
	bin := "/sbin/ping"
	if ip.Is6() {
		bin = "/sbin/ping6"
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-c", "1", "-W", "2000", ip.String()).Output()
	if m := pingTime.FindSubmatch(out); m != nil {
		ms, _ := strconv.ParseFloat(string(m[1]), 64)
		return time.Duration(ms * float64(time.Millisecond)), nil
	}
	if err == nil {
		err = errors.New("no answer")
	}
	return 0, errors.New("no answer")
}

func macOSVersion() string {
	out, _ := exec.Command("/usr/bin/sw_vers", "-productVersion").Output()
	v := strings.TrimSpace(string(out))
	if v == "" {
		v = "?"
	}
	return v + " (" + goruntime.GOARCH + ")"
}

func deviceID() string {
	out, _ := exec.Command("/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
	uuid := ""
	if m := regexp.MustCompile(`"IOPlatformUUID" = "([^"]+)"`).FindSubmatch(out); m != nil {
		uuid = string(m[1])
	}
	if uuid == "" {
		uuid, _ = os.Hostname()
	}
	sum := sha256.Sum256([]byte("cfbtel-vpn:" + uuid))
	return "CFB-" + strings.ToUpper(hex.EncodeToString(sum[:])[:12])
}

func (a *App) RunDiagnostics() (*DiagResult, error) {
	st, err := a.Status()
	if err != nil {
		return nil, err
	}
	byIface := map[string]string{}
	var offices []diag.Office
	var keys []string
	for _, t := range st.Tunnels {
		if t.Iface != "" {
			byIface[t.Iface] = t.Name
		}
		o := diag.Office{
			Name: t.Name, State: t.State, Connected: t.State == "on", Endpoint: t.Endpoint, DNS: t.DNS,
			AllowedIPs: t.AllowedIPs, PublicKey: t.PublicKey, ServerKey: t.ServerKey, Handshake: -1,
			Rx: humanBytes(t.Rx), Tx: humanBytes(t.Tx),
		}
		if len(t.Address) > 0 {
			o.Address = t.Address[0]
		}
		if t.Handshake > 0 {
			o.Handshake = time.Since(time.Unix(t.Handshake, 0))
		}
		offices = append(offices, o)
		keys = append(keys, t.PublicKey)
	}
	u, _ := user.Current()
	username := ""
	if u != nil {
		username = u.Username
	}
	sys := diag.System{App: "CFBTEL VPN " + version.Number + " for Mac", OS: macOSVersion(), Computer: computerName(), User: username, DeviceID: deviceID()}
	ifaces, _ := net.Interfaces()
	for _, i := range ifaces {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		di := diag.Interface{Name: i.Name, Up: i.Flags&net.FlagUp != 0}
		if n, ok := byIface[i.Name]; ok {
			di.Name = n // our own tunnel, shown by its office name
		}
		addrs, _ := i.Addrs()
		for _, ad := range addrs {
			if p, err := netip.ParsePrefix(ad.String()); err == nil && !p.Addr().IsLinkLocalUnicast() {
				di.Addrs = append(di.Addrs, p)
			}
		}
		sys.Interfaces = append(sys.Interfaces, di)
	}

	ctx, cancel := context.WithTimeout(a.ctx, 90*time.Second)
	defer cancel()
	env := diag.DefaultEnv(st.Portal, ping)
	checks := diag.Run(ctx, env, sys, offices, func(c diag.Check) {
		runtime.EventsEmit(a.ctx, "diag:check", DiagCheck{c.Group, c.Name, statusName(c.Status), c.Detail})
	})
	var logLines []string
	ipc.Call(ipc.Request{Op: "log"}, &logLines, 10*time.Second)
	res := DiagResult{Computer: sys.Computer, DeviceID: sys.DeviceID}
	for _, c := range checks {
		res.Checks = append(res.Checks, DiagCheck{c.Group, c.Name, statusName(c.Status), c.Detail})
	}
	res.Problems, res.Warnings = diag.Summary(checks)
	a.mu.Lock()
	a.lastDiag = &diagRun{result: res, report: diag.Report(sys, offices, checks, logLines, time.Now()), publicKeys: keys}
	a.mu.Unlock()
	return &res, nil
}

type SupportForm struct {
	Name    string `json:"name"`
	Email   string `json:"email"`
	Subject string `json:"subject"`
	Message string `json:"message"`
}

type SupportResult struct {
	Reference string `json:"reference"`
	Emailed   bool   `json:"emailed"`
}

// SendReport sends the last diagnostic report to CFBTEL support through the VPN page.
func (a *App) SendReport(f SupportForm) (*SupportResult, error) {
	a.mu.Lock()
	d := a.lastDiag
	a.mu.Unlock()
	if d == nil {
		return nil, errors.New("Run the checks first.")
	}
	if len(d.publicKeys) == 0 {
		return nil, errors.New("This Mac has no office set up yet, so CFBTEL can't receive the ticket. Use Email support instead.")
	}
	st, err := a.Status()
	if err != nil {
		return nil, err
	}
	if st.Portal == "" {
		return nil, errors.New("This copy of CFBTEL VPN doesn't know your company's VPN page.")
	}
	if f.Subject == "" {
		f.Subject = "CFBTEL VPN problem on " + d.result.Computer
	}
	body, _ := json.Marshal(map[string]any{
		"public_keys": d.publicKeys, "device_id": d.result.DeviceID, "computer": d.result.Computer,
		"app": "CFBTEL VPN " + version.Number + " for Mac", "contact_name": f.Name, "contact_email": f.Email,
		"subject": f.Subject, "message": f.Message, "problems": d.result.Problems, "warnings": d.result.Warnings,
		"report": d.report,
	})
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, http.MethodPost, st.Portal+"/vpn/app/support", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}).Do(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Reference string `json:"reference"`
		Emailed   bool   `json:"emailed"`
		Error     string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out)
	if resp.StatusCode != http.StatusOK || out.Reference == "" {
		if out.Error != "" {
			return nil, errors.New(out.Error)
		}
		return nil, fmt.Errorf("CFBTEL answered %s", resp.Status)
	}
	return &SupportResult{Reference: out.Reference, Emailed: out.Emailed}, nil
}

// EmailReport: the report goes on the clipboard and the Desktop, and an email to support opens.
func (a *App) EmailReport(f SupportForm, reference string) (string, error) {
	a.mu.Lock()
	d := a.lastDiag
	a.mu.Unlock()
	if d == nil {
		return "", errors.New("Run the checks first.")
	}
	runtime.ClipboardSetText(a.ctx, d.report)
	path := ""
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, "Desktop", "CFBTEL VPN report "+time.Now().Format("2006-01-02 15.04")+".txt")
		if os.WriteFile(p, []byte(d.report), 0o600) == nil {
			path = p
		}
	}
	subject := f.Subject
	if subject == "" {
		subject = "CFBTEL VPN problem on " + d.result.Computer
	}
	if reference != "" {
		subject = "[" + reference + "] " + subject
	}
	body := f.Message + "\n\n" + fmt.Sprintf("Name: %s\nEmail: %s\nComputer: %s\nDevice ID: %s\n", f.Name, f.Email, d.result.Computer, d.result.DeviceID)
	body += "\nThe full diagnostic report is on the clipboard: click here and press Cmd+V."
	if path != "" {
		body += " It is also on your Desktop (" + filepath.Base(path) + ") if you'd rather attach it."
	}
	a.OpenURL("mailto:" + supportEmail + "?subject=" + url.PathEscape(subject) + "&body=" + url.PathEscape(body))
	return path, nil
}

func (a *App) CopyReport() error {
	a.mu.Lock()
	d := a.lastDiag
	a.mu.Unlock()
	if d == nil {
		return errors.New("Run the checks first.")
	}
	return runtime.ClipboardSetText(a.ctx, d.report)
}

func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// Licenses lists the open-source parts of CFBTEL VPN for Mac.
func (a *App) Licenses() string {
	return strings.TrimSpace(licenses)
}

const licenses = `
CFBTEL VPN for Mac is built with these open-source projects. Thank you to their authors.

wireguard-go — Copyright (C) 2017-2026 WireGuard LLC. MIT License.
https://git.zx2c4.com/wireguard-go

Wails — Copyright (c) 2018-present Lea Anthony. MIT License.
https://wails.io

The Go programming language and golang.org/x libraries — Copyright 2009 The Go Authors. BSD 3-Clause License.
https://go.dev

WireGuard is a registered trademark of Jason A. Donenfeld. CFBTEL VPN is not sponsored or endorsed by Jason A. Donenfeld or WireGuard LLC.

Speed test: measured against Cloudflare's speed.cloudflare.com network.

MIT License: Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions: The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software. THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED.

BSD 3-Clause License: Redistribution and use in source and binary forms, with or without modification, are permitted provided that the copyright notice, this list of conditions and the disclaimer are retained, and the names of the copyright holders are not used to endorse products without permission. THE SOFTWARE IS PROVIDED "AS IS" WITHOUT WARRANTY OF ANY KIND.
`
