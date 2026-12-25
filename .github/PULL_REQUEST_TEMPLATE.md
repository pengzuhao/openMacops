## Summary

<!-- Briefly describe what this PR changes and why. Link any related issues (e.g., Fixes #123). -->

## Type of Change

- [ ] Bug fix (non-breaking change fixing an issue)
- [ ] New feature (non-breaking change adding capability)
- [ ] Refactoring / safety hardening (no functional change)
- [ ] Documentation / diagrams / CI

## Verification

<!-- Paste exact commands run and key results (e.g., `make vet`, `make test-race`, `make build`). -->

- [ ] `make vet` (`go vet ./...`) passes with zero warnings
- [ ] `make test-race` (`go test -race -count=1 ./...`) passes offline with zero data races
- [ ] `make build` (`go build ./...`) succeeds cleanly

## Engineering & Safety Checklist

- [ ] **Single execution boundary:** No direct `os/exec` imports outside `internal/execx`
- [ ] **Minimal dependencies:** Domain packages (`internal/{execx,model,ports,tunnels,netinfo,docker,cli}`) use Go stdlib only
- [ ] **Secret & privilege hygiene:** Zero SSH private key reads, zero interactive `sudo`, and proxy/secret env values sanitized via `model.Sanitize*`
- [ ] **Safe mutations:** Mutating operations support `--dry-run`, pass `model.ValidateArgToken` / `model.CheckKillSafety`, and require confirmation in TUI
- [ ] **Deterministic JSON:** Empty slices serialize as `[]` (never `null`) and error envelopes emit `{"error":"...","code":"..."}`
- [ ] **Docs synced:** Updated `README.md` and `README.zh-CN.md` if CLI flags, subcommands, or TUI keybindings changed (no raw Mermaid blocks)
