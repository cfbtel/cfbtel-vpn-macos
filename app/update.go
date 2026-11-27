// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/version"
)

// Releases come from this public repository.
const releaseRepo = "cfbtel/cfbtel-vpn-macos"

type UpdateInfo struct {
	Available bool   `json:"available"`
	Current   string `json:"current"`
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256URL string `json:"-"`
	Size      int64  `json:"size"`
}

var pkgName = regexp.MustCompile(`^CFBTEL-VPN-(\d+(?:\.\d+){1,3})\.pkg$`)

// newer reports whether version a is newer than b (dotted numbers).
func newer(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func latestRelease() (*UpdateInfo, error) {
	client := &http.Client{Timeout: 20 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, "https://api.github.com/repos/"+releaseRepo+"/releases/latest", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "CFBTEL-VPN-Mac/"+version.Number)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var rel struct {
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
			Size int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return nil, err
	}
	info := &UpdateInfo{Current: version.Number, Version: version.Number}
	for _, as := range rel.Assets {
		if m := pkgName.FindStringSubmatch(as.Name); m != nil && strings.HasPrefix(as.URL, "https://github.com/") {
			info.Version, info.URL, info.Size = m[1], as.URL, as.Size
		}
	}
	for _, as := range rel.Assets {
		if info.URL != "" && as.Name == filepath.Base(info.URL)+".sha256" {
			info.SHA256URL = as.URL
		}
	}
	info.Available = info.URL != "" && newer(info.Version, version.Number)
	return info, nil
}

func (a *App) CheckUpdate() (*UpdateInfo, error) {
	info, err := latestRelease()
	if err != nil {
		return nil, fmt.Errorf("Couldn't check for updates: %v", err)
	}
	a.mu.Lock()
	a.update = info
	a.mu.Unlock()
	return info, nil
}

// updateLoop checks soon after start and then once a day, and tells the window when a new version is out.
func (a *App) updateLoop() {
	time.Sleep(20 * time.Second)
	for {
		if info, err := a.CheckUpdate(); err == nil && info.Available {
			runtime.EventsEmit(a.ctx, "update:available", info)
		}
		time.Sleep(24 * time.Hour)
	}
}

// InstallUpdate downloads the new installer, checks it, and opens it. The installer restarts the
// background service (offices that were on reconnect by themselves) and opens the new app.
func (a *App) InstallUpdate() error {
	a.mu.Lock()
	info := a.update
	if a.installing {
		a.mu.Unlock()
		return errors.New("An update is already downloading.")
	}
	a.installing = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.installing = false; a.mu.Unlock() }()
	if info == nil || !info.Available {
		var err error
		if info, err = a.CheckUpdate(); err != nil {
			return err
		}
		if !info.Available {
			return fmt.Errorf("You have the latest version (%s).", version.Number)
		}
	}
	client := &http.Client{Timeout: 15 * time.Minute}
	want := ""
	if info.SHA256URL != "" {
		if resp, err := client.Get(info.SHA256URL); err == nil {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if f := strings.Fields(string(b)); len(f) > 0 && len(f[0]) == 64 {
				want = strings.ToLower(f[0])
			}
		}
	}
	resp, err := client.Get(info.URL)
	if err != nil {
		return fmt.Errorf("The update didn't download: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("The update didn't download: %s", resp.Status)
	}
	dir, err := os.MkdirTemp("", "cfbtel-vpn-update-")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, filepath.Base(info.URL))
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	var done int64
	buf := make([]byte, 256<<10)
	last := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			f.Write(buf[:n])
			h.Write(buf[:n])
			done += int64(n)
			if time.Since(last) > 300*time.Millisecond && info.Size > 0 {
				runtime.EventsEmit(a.ctx, "update:progress", done*100/info.Size)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return fmt.Errorf("The update didn't download: %v", rerr)
		}
	}
	f.Close()
	if want != "" && hex.EncodeToString(h.Sum(nil)) != want {
		os.Remove(path)
		return errors.New("The downloaded update didn't match its checksum, so it wasn't opened. Try again later.")
	}
	runtime.EventsEmit(a.ctx, "update:progress", 100)
	return exec.Command("/usr/bin/open", path).Run()
}
