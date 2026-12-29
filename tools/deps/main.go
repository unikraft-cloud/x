// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/alecthomas/kong"
	"github.com/charmbracelet/colorprofile"

	"unikraft.com/x/kingkong"
	"unikraft.com/x/version"
)

type CLI struct {
	Check   CheckCmd   `cmd:"" help:"Check that the pins on modules of the workspace are in the history of HEAD."`
	Isolate IsolateCmd `cmd:"" help:"Write the go.mod and go.sum of the module as importers see them."`
	Bump    BumpCmd    `cmd:"" help:"Bump the pins on modules of the workspace to the last commit to each."`

	Dir string `name:"dir" short:"C" default:"." type:"existingdir" placeholder:"DIR" help:"Directory of the module."`

	Version version.VersionFlag `name:"version" help:"Print version information and quit."`
}

type CheckCmd struct{}

func (c *CheckCmd) Run(ctx context.Context, cli *CLI) error {
	ws, err := loadWorkspace(ctx, cli.Dir)
	if err != nil {
		return err
	}
	return ws.checkHistory()
}

type IsolateCmd struct {
	Out string `name:"out" short:"o" required:"" type:"path" placeholder:"DIR" help:"Directory to write go.mod and go.sum to, for go build -modfile=DIR/go.mod."`
}

func (c *IsolateCmd) Run(ctx context.Context, cli *CLI) error {
	ws, err := loadWorkspace(ctx, cli.Dir)
	if err != nil {
		return err
	}
	return ws.isolate(c.Out)
}

type BumpCmd struct {
	Ref string `name:"ref" default:"HEAD" placeholder:"REF" help:"Revision to take the last commit to each module from. It must be pushed."`
}

func (c *BumpCmd) Run(ctx context.Context, cli *CLI) error {
	ws, err := loadWorkspace(ctx, cli.Dir)
	if err != nil {
		return err
	}
	return ws.bump(ctx, c.Ref)
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	cli := &CLI{}
	kctx := kong.Parse(
		cli,
		kong.Name("deps"),
		kong.Help(kingkong.HelpPrinter(version.Version)),
		kong.Writers(colorprofile.NewWriter(os.Stdout, os.Environ()), colorprofile.NewWriter(os.Stderr, os.Environ())),
		kong.Description("Keep the pins on the other modules of a Go workspace fetchable for importers, which see neither go.work nor replaces."),
		kong.BindTo(ctx, (*context.Context)(nil)),
		kong.UsageOnError(),
	)
	if err := kctx.Run(cli); err != nil {
		if _, ok := errors.AsType[*exitError](err); !ok {
			fmt.Fprintln(os.Stderr, "fatal:", err)
		}
		os.Exit(1)
	}
}
