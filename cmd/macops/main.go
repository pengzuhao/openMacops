package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/penghao/macops/internal/cli"
	"github.com/penghao/macops/internal/docker"
	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
	"github.com/penghao/macops/internal/netinfo"
	"github.com/penghao/macops/internal/ports"
	"github.com/penghao/macops/internal/tui"
	"github.com/penghao/macops/internal/tunnels"
)

// version is overridden at build time via -ldflags.
var version = "0.1.0-dev"

// buildProviders assembles the four domain providers backed by runner.
func buildProviders(runner execx.Runner) model.Providers {
	return model.Providers{
		Ports:   ports.NewProvider(runner),
		Tunnels: tunnels.NewProvider(runner),
		Net:     netinfo.NewProvider(runner),
		Docker:  docker.NewProvider(runner),
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runner := execx.NewOSRunner(execx.DefaultTimeout)
	providers := buildProviders(runner)

	app := cli.NewApp(providers, version, func(ctx context.Context, cfg cli.TUIConfig) error {
		return tui.Run(ctx, tui.Options{
			Providers: cfg.Providers,
			Runner:    cfg.Runner,
			Version:   cfg.Version,
			DryRun:    cfg.DryRun,
			Timeout:   cfg.Timeout,
		})
	})
	app.Runner = runner

	os.Exit(app.Run(ctx, os.Args[1:]))
}
