package main

import (
	"fmt"
	"os"

	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

// version is overridden at build time via -ldflags.
var version = "0.1.0-dev"

func main() {
	// Phase 1 minimal compiling entrypoint.
	// Phase 2 (cli-tui-dev) wires internal/cli, internal/tui, and the four domain providers here.
	_ = execx.NewOSRunner(execx.DefaultTimeout)
	_ = model.Providers{}

	fmt.Fprintf(os.Stdout, "macops %s (foundation build)\n", version)
}
