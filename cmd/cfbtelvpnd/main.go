// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

//go:build darwin

// cfbtelvpnd is the CFBTEL VPN background service. launchd starts it as root
// (/Library/LaunchDaemons/com.cfbtel.vpn.daemon.plist).
package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/service"
	"github.com/cfbtel/cfbtel-vpn-macos/internal/version"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println(version.Number)
		return
	}
	log.SetFlags(log.LstdFlags)
	if os.Geteuid() != 0 {
		log.Fatal("cfbtelvpnd must run as root (it's started by launchd)")
	}
	s := service.New(version.Number)
	ln, err := service.Listen()
	if err != nil {
		log.Fatalf("couldn't open the app socket: %v", err)
	}
	s.Logf("CFBTEL VPN service %s started", version.Number)
	s.Start()
	go s.Serve(ln)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	<-sig
	s.Logf("stopping")
	ln.Close()
	s.Stop()
}
