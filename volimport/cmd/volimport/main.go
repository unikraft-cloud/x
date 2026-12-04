// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

// Command volimport receives one volume import and writes it to /mnt. It runs
// in an instance that has the volume at that path.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"time"

	"unikraft.com/x/volimport"
)

func main() {
	port := flag.Uint("p", 0, "port to listen on")
	auth := flag.String("a", "", "auth cookie that the client sends")
	timeout := flag.Uint("t", 0, "seconds to wait for the client, 0 for no limit")
	flag.Parse()
	if *port == 0 || *port > 65535 || *auth == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*port, *auth, time.Duration(*timeout)*time.Second); err != nil {
		fmt.Fprintln(os.Stderr, "volimport:", err)
		os.Exit(1)
	}
}

func run(port uint, auth string, idle time.Duration) error {
	root, err := os.OpenRoot("/mnt")
	if err != nil {
		return err
	}
	defer root.Close()
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", port))
	if err != nil {
		return err
	}
	return volimport.Serve(context.Background(), ln, root, auth, idle)
}
