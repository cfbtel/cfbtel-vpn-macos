// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

// Package ipc is how the CFBTEL VPN app talks to its background service over a local socket: one JSON
// request and one JSON answer per connection. The service never hands out private keys.
package ipc

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"time"
)

func SocketPath() string {
	if p := os.Getenv("CFBTEL_VPN_SOCK"); p != "" {
		return p
	}
	return "/var/run/com.cfbtel.vpn.sock"
}

type Request struct {
	Op    string `json:"op"` // status, sign_in_begin, sign_in_finish, connect, disconnect, remove, log
	Name  string `json:"name,omitempty"`
	ID    string `json:"id,omitempty"`
	Code  string `json:"code,omitempty"`
	State string `json:"state,omitempty"`
}

type Response struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

type TunnelStatus struct {
	Name       string   `json:"name"`
	Office     string   `json:"office"`
	State      string   `json:"state"` // on, off, starting, stopping
	Error      string   `json:"error,omitempty"`
	Since      int64    `json:"since,omitempty"` // unix seconds
	Rx         uint64   `json:"rx"`
	Tx         uint64   `json:"tx"`
	Handshake  int64    `json:"handshake,omitempty"` // unix seconds, 0 = never
	Address    []string `json:"address"`
	Endpoint   string   `json:"endpoint"`
	DNS        []string `json:"dns"`
	AllowedIPs []string `json:"allowed_ips"`
	PublicKey  string   `json:"public_key"` // this device's public key (its ID on the firewall)
	ServerKey  string   `json:"server_key"`
	Iface      string   `json:"iface,omitempty"`
}

type Status struct {
	Version string         `json:"version"`
	Portal  string         `json:"portal"`
	Tunnels []TunnelStatus `json:"tunnels"`
}

type SignInStart struct {
	ID        string `json:"id"`
	PublicKey string `json:"public_key"`
	Portal    string `json:"portal"`
}

var ErrNoService = errors.New("The CFBTEL VPN background service isn't running. Reinstall CFBTEL VPN, or restart the Mac.")

// Call sends one request and waits for the answer.
func Call(req Request, out any, timeout time.Duration) error {
	c, err := net.DialTimeout("unix", SocketPath(), 3*time.Second)
	if err != nil {
		return ErrNoService
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout))
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return err
	}
	var resp Response
	if err := json.NewDecoder(c).Decode(&resp); err != nil {
		return errors.New("the background service didn't answer")
	}
	if !resp.OK {
		return errors.New(resp.Error)
	}
	if out != nil && len(resp.Data) > 0 {
		return json.Unmarshal(resp.Data, out)
	}
	return nil
}
