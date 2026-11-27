// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

// Package store keeps the tunnels on disk, readable by root only.
package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/conf"
)

// Dir is where everything lives. Tests point it elsewhere with CFBTEL_VPN_DIR.
func Dir() string {
	if d := os.Getenv("CFBTEL_VPN_DIR"); d != "" {
		return d
	}
	return "/Library/Application Support/CFBTEL VPN"
}

func tunnelsDir() string { return filepath.Join(Dir(), "tunnels") }

// Meta is what the VPN page told us about a tunnel, for display only.
type Meta struct {
	Office string    `json:"office"`
	Device string    `json:"device"`
	Added  time.Time `json:"added"`
}

var mu sync.Mutex

func ensure() error {
	if err := os.MkdirAll(tunnelsDir(), 0o700); err != nil {
		return err
	}
	return os.Chmod(tunnelsDir(), 0o700)
}

func List() ([]string, error) {
	mu.Lock()
	defer mu.Unlock()
	entries, err := os.ReadDir(tunnelsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".conf"); ok && conf.NameValid(n) {
			names = append(names, n)
		}
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	return names, nil
}

func Load(name string) (*conf.Config, Meta, error) {
	if !conf.NameValid(name) {
		return nil, Meta{}, errors.New("no such tunnel")
	}
	mu.Lock()
	defer mu.Unlock()
	b, err := os.ReadFile(filepath.Join(tunnelsDir(), name+".conf"))
	if err != nil {
		return nil, Meta{}, err
	}
	c, err := conf.Parse(string(b), name)
	if err != nil {
		return nil, Meta{}, err
	}
	var m Meta
	if mb, err := os.ReadFile(filepath.Join(tunnelsDir(), name+".json")); err == nil {
		json.Unmarshal(mb, &m)
	}
	return c, m, nil
}

func Save(c *conf.Config, m Meta) error {
	mu.Lock()
	defer mu.Unlock()
	if err := ensure(); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(tunnelsDir(), c.Name+".conf"), []byte(c.String())); err != nil {
		return err
	}
	mb, _ := json.MarshalIndent(m, "", "  ")
	return writeFile(filepath.Join(tunnelsDir(), c.Name+".json"), mb)
}

func Delete(name string) error {
	if !conf.NameValid(name) {
		return errors.New("no such tunnel")
	}
	mu.Lock()
	defer mu.Unlock()
	os.Remove(filepath.Join(tunnelsDir(), name+".json"))
	return os.Remove(filepath.Join(tunnelsDir(), name+".conf"))
}

func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// The tunnels that were on, so they come back after a restart, an update or a reboot.
func OnList() []string {
	var on []string
	if b, err := os.ReadFile(filepath.Join(Dir(), "on.json")); err == nil {
		json.Unmarshal(b, &on)
	}
	return on
}

func SetOn(names []string) error {
	mu.Lock()
	defer mu.Unlock()
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return err
	}
	sort.Strings(names)
	b, _ := json.Marshal(names)
	return writeFile(filepath.Join(Dir(), "on.json"), b)
}
