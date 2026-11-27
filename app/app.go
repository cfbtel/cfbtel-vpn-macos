// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/ipc"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/version"
)

const (
	supportEmail  = "help@cfbtel.com"
	signInTimeout = 10 * time.Minute
)

type App struct {
	ctx      context.Context
	signInMu sync.Mutex

	mu         sync.Mutex
	lastDiag   *diagRun
	speedStop  context.CancelFunc
	update     *UpdateInfo
	installing bool
}

func NewApp() *App { return &App{} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	go a.updateLoop()
}

// Info is shown in the footer and About.
type Info struct {
	Version   string `json:"version"`
	Support   string `json:"support"`
	Copyright string `json:"copyright"`
}

func (a *App) Info() Info {
	return Info{Version: version.Number, Support: supportEmail, Copyright: fmt.Sprintf("© %d CFBTEL. All rights reserved.", max(2026, time.Now().Year()))}
}

// Status is polled by the window about once a second.
func (a *App) Status() (*ipc.Status, error) {
	var st ipc.Status
	if err := ipc.Call(ipc.Request{Op: "status"}, &st, 10*time.Second); err != nil {
		return nil, err
	}
	return &st, nil
}

func (a *App) Connect(name string) error {
	return ipc.Call(ipc.Request{Op: "connect", Name: name}, nil, 60*time.Second)
}

func (a *App) Disconnect(name string) error {
	return ipc.Call(ipc.Request{Op: "disconnect", Name: name}, nil, 30*time.Second)
}

// Remove asks first, then removes the office from this Mac (administrators only).
func (a *App) Remove(name, office string) (bool, error) {
	label := office
	if label == "" {
		label = name
	}
	answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         "Remove " + label + "?",
		Message:       "CFBTEL VPN disconnects and forgets this office on this Mac. To use it again, sign in again.",
		Buttons:       []string{"Remove", "Cancel"},
		DefaultButton: "Cancel",
		CancelButton:  "Cancel",
	})
	if err != nil || answer != "Remove" {
		return false, nil
	}
	return true, ipc.Call(ipc.Request{Op: "remove", Name: name}, nil, 30*time.Second)
}

func (a *App) OpenURL(u string) {
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "mailto:") {
		runtime.BrowserOpenURL(a.ctx, u)
	}
}

func randomToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func computerName() string {
	if out, err := exec.Command("/usr/sbin/scutil", "--get", "ComputerName").Output(); err == nil {
		if n := strings.TrimSpace(string(out)); n != "" {
			return n
		}
	}
	return "Mac"
}

// SignIn opens the CFBTEL VPN page in the browser (Microsoft 365 or email sign-in, then the office). The
// page sends a one-time code back to this Mac; the background service swaps it for the tunnel, saves it
// and connects. Returns the new tunnel's name.
func (a *App) SignIn() (string, error) {
	if !a.signInMu.TryLock() {
		return "", errors.New("A sign-in is already open in your browser. Finish it there, or wait a few minutes and try again.")
	}
	defer a.signInMu.Unlock()

	var begin ipc.SignInStart
	if err := ipc.Call(ipc.Request{Op: "sign_in_begin"}, &begin, 15*time.Second); err != nil {
		return "", err
	}
	state := randomToken(24)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	codes := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state || q.Get("code") == "" {
			http.Error(w, "This sign-in doesn't belong to this CFBTEL VPN window.", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>CFBTEL VPN</title><body style="font-family:-apple-system,BlinkMacSystemFont,sans-serif;background:#0E2238;color:#fff;text-align:center;padding-top:15vh"><h1 style="color:#33C5F3">%s</h1><p style="color:#A9C1DA">%s</p></body>`,
			html.EscapeString("Done"), html.EscapeString("You can close this tab and go back to CFBTEL VPN."))
		select {
		case codes <- q.Get("code"):
		default:
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	defer srv.Shutdown(context.Background())

	runtime.BrowserOpenURL(a.ctx, begin.Portal+"/vpn/app?"+url.Values{
		"state": {state},
		"port":  {fmt.Sprint(port)},
		"pub":   {begin.PublicKey},
		"name":  {computerName()},
	}.Encode())

	var code string
	select {
	case code = <-codes:
	case <-time.After(signInTimeout):
		return "", errors.New("The sign-in wasn't finished in time. Click Sign in to try again.")
	}
	runtime.WindowShow(a.ctx)
	var name string
	if err := ipc.Call(ipc.Request{Op: "sign_in_finish", ID: begin.ID, Code: code, State: state}, &name, 90*time.Second); err != nil {
		return name, err
	}
	return name, nil
}
