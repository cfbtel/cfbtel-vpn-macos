// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

// Package service is the CFBTEL VPN background service (root, started by launchd). It owns the keys and
// the tunnels; the app only asks it to sign in, connect, disconnect and report status.
package service

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/conf"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/ipc"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/portal"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/store"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/tunnel"
)

const (
	signInLifetime   = 15 * time.Minute
	maxPendingSignIn = 4
	logLines         = 400
)

type pendingSignIn struct {
	key     conf.Key
	portal  string
	expires time.Time
}

type Service struct {
	Version string

	mu      sync.Mutex
	running map[string]*tunnel.Tunnel
	busy    map[string]string // starting / stopping
	errs    map[string]string
	signIns map[string]*pendingSignIn
	dns     *tunnel.DNS

	logMu sync.Mutex
	lines []string
}

func New(version string) *Service {
	s := &Service{
		Version: version,
		running: map[string]*tunnel.Tunnel{},
		busy:    map[string]string{},
		errs:    map[string]string{},
		signIns: map[string]*pendingSignIn{},
	}
	s.dns = tunnel.NewDNS(store.Dir(), s.Logf)
	return s
}

func (s *Service) Logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	log.Print(line)
	s.logMu.Lock()
	s.lines = append(s.lines, time.Now().Format("2006-01-02 15:04:05 ")+line)
	if len(s.lines) > logLines {
		s.lines = s.lines[len(s.lines)-logLines:]
	}
	s.logMu.Unlock()
}

// Start restores DNS left behind by a crash and brings back the tunnels that were on.
func (s *Service) Start() {
	os.MkdirAll(store.Dir(), 0o755)
	s.dns.Restore()
	go s.keepOn()
}

// keepOn reconnects tunnels that should be on (after boot, an update, or when the network wasn't ready).
func (s *Service) keepOn() {
	delay := 2 * time.Second
	for {
		time.Sleep(delay)
		delay = 15 * time.Second
		for _, name := range store.OnList() {
			s.mu.Lock()
			_, up := s.running[name]
			_, busy := s.busy[name]
			s.mu.Unlock()
			if !up && !busy {
				if err := s.connect(name, false); err != nil {
					s.Logf("[%s] reconnect: %v", name, err)
				}
			}
		}
	}
}

// Stop brings every tunnel down but remembers which were on, so they come back after an update.
func (s *Service) Stop() {
	s.mu.Lock()
	tunnels := s.running
	s.running = map[string]*tunnel.Tunnel{}
	s.mu.Unlock()
	for _, t := range tunnels {
		t.Down()
	}
	s.dns.Restore()
}

func (s *Service) applyDNS() {
	s.mu.Lock()
	var servers []string
	names := make([]string, 0, len(s.running))
	for n := range s.running {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		for _, d := range s.running[n].Cfg.DNS {
			if !slices.Contains(servers, d.String()) {
				servers = append(servers, d.String())
			}
		}
	}
	s.mu.Unlock()
	s.dns.Apply(servers)
}

func (s *Service) setOn(name string, on bool) {
	list := store.OnList()
	list = slices.DeleteFunc(list, func(n string) bool { return n == name })
	if on {
		list = append(list, name)
	}
	if err := store.SetOn(list); err != nil {
		s.Logf("couldn't save the tunnels that are on: %v", err)
	}
}

func (s *Service) connect(name string, remember bool) error {
	cfg, _, err := store.Load(name)
	if err != nil {
		return errors.New("That office isn't set up on this Mac any more.")
	}
	s.mu.Lock()
	if _, ok := s.running[name]; ok {
		s.mu.Unlock()
		return nil
	}
	if _, ok := s.busy[name]; ok {
		s.mu.Unlock()
		return nil
	}
	s.busy[name] = "starting"
	delete(s.errs, name)
	s.mu.Unlock()
	if remember {
		s.setOn(name, true)
	}

	t, err := tunnel.Up(cfg, s.Logf)

	s.mu.Lock()
	delete(s.busy, name)
	if err != nil {
		s.errs[name] = err.Error()
		s.mu.Unlock()
		return err
	}
	s.running[name] = t
	s.mu.Unlock()
	s.applyDNS()
	return nil
}

func (s *Service) disconnect(name string) error {
	s.setOn(name, false)
	s.mu.Lock()
	t, ok := s.running[name]
	if !ok {
		delete(s.errs, name)
		s.mu.Unlock()
		return nil
	}
	delete(s.running, name)
	s.busy[name] = "stopping"
	s.mu.Unlock()
	t.Down()
	s.mu.Lock()
	delete(s.busy, name)
	s.mu.Unlock()
	s.applyDNS()
	return nil
}

func (s *Service) status() ipc.Status {
	st := ipc.Status{Version: s.Version}
	st.Portal, _ = portal.Base()
	names, _ := store.List()
	for _, name := range names {
		cfg, meta, err := store.Load(name)
		if err != nil {
			continue
		}
		ts := ipc.TunnelStatus{
			Name: name, Office: meta.Office, State: "off",
			Endpoint: cfg.Peer.Endpoint, PublicKey: cfg.PrivateKey.Public().String(), ServerKey: cfg.Peer.PublicKey.String(),
		}
		for _, a := range cfg.Addresses {
			ts.Address = append(ts.Address, a.String())
		}
		for _, a := range cfg.DNS {
			ts.DNS = append(ts.DNS, a.String())
		}
		for _, a := range cfg.Peer.AllowedIPs {
			ts.AllowedIPs = append(ts.AllowedIPs, a.String())
		}
		s.mu.Lock()
		t := s.running[name]
		if b, ok := s.busy[name]; ok {
			ts.State = b
		}
		ts.Error = s.errs[name]
		s.mu.Unlock()
		if t != nil {
			ts.State, ts.Iface, ts.Since = "on", t.Iface, t.Since.Unix()
			if stats, err := t.Stats(); err == nil {
				ts.Rx, ts.Tx = stats.Rx, stats.Tx
				if !stats.Handshake.IsZero() {
					ts.Handshake = stats.Handshake.Unix()
				}
			}
		}
		st.Tunnels = append(st.Tunnels, ts)
	}
	return st
}

func (s *Service) signInBegin() (*ipc.SignInStart, error) {
	base, err := portal.Base()
	if err != nil {
		return nil, err
	}
	key, err := conf.NewPrivateKey()
	if err != nil {
		return nil, err
	}
	b := make([]byte, 18)
	rand.Read(b)
	id := base64.RawURLEncoding.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, p := range s.signIns {
		if now.After(p.expires) {
			delete(s.signIns, k)
		}
	}
	if len(s.signIns) >= maxPendingSignIn {
		return nil, errors.New("A sign-in is already open in your browser. Finish it there, or wait a few minutes and try again.")
	}
	s.signIns[id] = &pendingSignIn{key: key, portal: base, expires: now.Add(signInLifetime)}
	return &ipc.SignInStart{ID: id, PublicKey: key.Public().String(), Portal: base}, nil
}

// signInFinish swaps the one-time code for the tunnel settings here in the service, saves the tunnel and
// turns it on. The app never supplies the settings itself.
func (s *Service) signInFinish(id, code, state string) (string, error) {
	s.mu.Lock()
	p := s.signIns[id]
	delete(s.signIns, id)
	s.mu.Unlock()
	if p == nil || time.Now().After(p.expires) {
		return "", errors.New("The sign-in wasn't finished in time. Click Sign in to try again.")
	}
	answer, err := portal.Exchange(p.portal, code, state)
	if err != nil {
		return "", err
	}
	names, _ := store.List()
	name := portal.UniqueName(answer.Name, names)
	cfg, err := portal.Config(p.key, answer, name)
	if err != nil {
		return "", err
	}
	if err := store.Save(cfg, store.Meta{Office: answer.Office, Device: answer.Device, Added: time.Now()}); err != nil {
		return "", err
	}
	s.Logf("Added tunnel %s from a Microsoft 365 sign-in", name)
	if err := s.connect(name, true); err != nil {
		return name, fmt.Errorf("The office %s was added but couldn't be turned on: %v", name, err)
	}
	return name, nil
}

// Serve answers the app on the local socket until the listener is closed.
func (s *Service) Serve(ln *net.UnixListener) {
	for {
		c, err := ln.AcceptUnix()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		go s.handle(c)
	}
}

// isAdmin: root or a member of the admin group (80), from the connecting process's credentials.
func isAdmin(c *net.UnixConn) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	admin := false
	raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if err != nil {
			return
		}
		if cred.Uid == 0 {
			admin = true
			return
		}
		for i := 0; i < int(cred.Ngroups) && i < len(cred.Groups); i++ {
			if cred.Groups[i] == 80 {
				admin = true
			}
		}
	})
	return admin
}

func (s *Service) handle(c *net.UnixConn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Minute))
	var req ipc.Request
	if err := json.NewDecoder(c).Decode(&req); err != nil {
		return
	}
	var data any
	var err error
	switch req.Op {
	case "status":
		data = s.status()
	case "sign_in_begin":
		data, err = s.signInBegin()
	case "sign_in_finish":
		data, err = s.signInFinish(req.ID, req.Code, req.State)
	case "connect":
		err = s.connect(req.Name, true)
	case "disconnect":
		err = s.disconnect(req.Name)
	case "remove":
		if !isAdmin(c) {
			err = errors.New("Only an administrator of this Mac can remove an office.")
			break
		}
		if err = s.disconnect(req.Name); err == nil {
			err = store.Delete(req.Name)
			s.Logf("Removed tunnel %s", req.Name)
		}
	case "log":
		s.logMu.Lock()
		data = slices.Clone(s.lines)
		s.logMu.Unlock()
	default:
		err = errors.New("unknown request")
	}
	resp := ipc.Response{OK: err == nil}
	if err != nil {
		resp.Error = err.Error()
	} else if data != nil {
		resp.Data, _ = json.Marshal(data)
	}
	json.NewEncoder(c).Encode(resp)
}

// Listen opens the socket the app connects to. Every local user may connect (like CFBTEL VPN for Windows,
// standard users can sign in, connect and disconnect); removing needs an administrator.
func Listen() (*net.UnixListener, error) {
	path := ipc.SocketPath()
	os.Remove(path)
	old := syscall.Umask(0o111)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	os.Chmod(path, 0o666)
	return ln, nil
}
