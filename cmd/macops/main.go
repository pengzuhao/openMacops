package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/penghao/macops/internal/cli"
	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
	"github.com/penghao/macops/internal/tui"
)

// version is overridden at build time via -ldflags.
var version = "0.1.0-dev"

// buildProviders assembles the four domain providers backed by runner.
// Phase 2 integration hook: once internal/{ports,tunnels,netinfo,docker} merge,
// wire ports.NewProvider(runner), tunnels.NewProvider(runner),
// netinfo.NewProvider(runner), and docker.NewProvider(runner) here.
func buildProviders(runner execx.Runner) model.Providers {
	_ = runner
	return model.Providers{}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runner := execx.NewOSRunner(execx.DefaultTimeout)
	providers := buildProviders(runner)

	app := cli.NewApp(providers, version, func(ctx context.Context, cfg cli.TUIConfig) error {
		return tui.Run(ctx, tui.Options{
			Providers: cfg.Providers,
			Version:   cfg.Version,
			DryRun:    cfg.DryRun,
			Timeout:   cfg.Timeout,
		})
	})

	os.Exit(app.Run(ctx, os.Args[1:]))
}
