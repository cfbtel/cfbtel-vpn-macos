// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

package tunnel

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
)

const networksetup = "/usr/sbin/networksetup"

// DNS points the Mac's network services at the office DNS servers while a tunnel with DNS is on, and puts
// back what was there before. The old settings are saved to a file first, so they come back even if the
// service stops unexpectedly (Restore runs at the next start).
type DNS struct {
	mu      sync.Mutex
	Backup  string // file with the original settings
	applied []string
	Logf    Logf
}

func NewDNS(dir string, logf Logf) *DNS {
	return &DNS{Backup: filepath.Join(dir, "dns-backup.json"), Logf: logf}
}

func services() []string {
	out, err := exec.Command(networksetup, "-listallnetworkservices").Output()
	if err != nil {
		return nil
	}
	return NetworkServices(string(out))
}

func current(svc string) []string {
	out, err := exec.Command(networksetup, "-getdnsservers", svc).Output()
	if err != nil {
		return nil
	}
	return DNSServers(string(out))
}

func set(svc string, servers []string, logf Logf) {
	args := []string{"-setdnsservers", svc}
	if len(servers) == 0 {
		args = append(args, "Empty")
	} else {
		args = append(args, servers...)
	}
	run(logf, networksetup, args...)
}

func flush() {
	exec.Command("/usr/bin/dscacheutil", "-flushcache").Run()
	exec.Command("/usr/bin/killall", "-HUP", "mDNSResponder").Run()
}

// Apply sets these servers everywhere; an empty list restores the original settings.
func (d *DNS) Apply(servers []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(servers) == 0 {
		d.restore()
		return
	}
	if slices.Equal(servers, d.applied) {
		return
	}
	svcs := services()
	if _, err := os.Stat(d.Backup); err != nil {
		saved := map[string][]string{}
		for _, s := range svcs {
			saved[s] = current(s)
		}
		b, _ := json.MarshalIndent(saved, "", "  ")
		if err := os.WriteFile(d.Backup, b, 0o600); err != nil {
			d.Logf("couldn't save the DNS settings, leaving DNS alone: %v", err)
			return
		}
	}
	for _, s := range svcs {
		set(s, servers, d.Logf)
	}
	d.applied = slices.Clone(servers)
	flush()
	d.Logf("DNS set to %v", servers)
}

// Restore puts the saved settings back (also used at start-up after a crash).
func (d *DNS) Restore() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.restore()
}

func (d *DNS) restore() {
	b, err := os.ReadFile(d.Backup)
	if err != nil {
		d.applied = nil
		return
	}
	var saved map[string][]string
	if json.Unmarshal(b, &saved) == nil {
		for svc, servers := range saved {
			set(svc, servers, d.Logf)
		}
	}
	os.Remove(d.Backup)
	d.applied = nil
	flush()
	d.Logf("DNS settings restored")
}
