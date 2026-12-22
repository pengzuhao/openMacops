package ports

import (
	"os"
	"path/filepath"
	"strings"
)

const maxGitWalkDepth = 12

var composeFilenames = []string{
	"compose.yaml",
	"compose.yml",
	"docker-compose.yaml",
	"docker-compose.yml",
}

// detectGitRepo walks upward from cwd up to maxGitWalkDepth levels (stopping at home or "/")
// checking only for the existence of a `.git` directory or file via statFn.
// It NEVER opens or reads `.git/config` or any other file inside `.git`.
func detectGitRepo(cwd, home string, statFn func(string) (os.FileInfo, error)) (repoName, repoRoot string) {
	if strings.TrimSpace(cwd) == "" || statFn == nil {
		return "", ""
	}
	dir := filepath.Clean(cwd)
	if !filepath.IsAbs(dir) {
		return "", ""
	}

	cleanHome := ""
	if strings.TrimSpace(home) != "" {
		cleanHome = filepath.Clean(home)
	}

	for level := 0; level <= maxGitWalkDepth; level++ {
		if dir == "/" || dir == "." || (cleanHome != "" && dir == cleanHome) {
			return "", ""
		}
		if _, err := statFn(filepath.Join(dir, ".git")); err == nil {
			return filepath.Base(dir), dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", ""
}

// detectComposeFile checks for standard Docker Compose files in cwd, then repoRoot.
func detectComposeFile(cwd, repoRoot, home string, statFn func(string) (os.FileInfo, error)) string {
	if statFn == nil {
		return ""
	}
	cleanHome := ""
	if strings.TrimSpace(home) != "" {
		cleanHome = filepath.Clean(home)
	}

	checkDir := func(dir string) string {
		if strings.TrimSpace(dir) == "" {
			return ""
		}
		clean := filepath.Clean(dir)
		if !filepath.IsAbs(clean) || clean == "/" || (cleanHome != "" && clean == cleanHome) {
			return ""
		}
		for _, name := range composeFilenames {
			candidate := filepath.Join(clean, name)
			info, err := statFn(candidate)
			if err == nil && info != nil && !info.IsDir() {
				return candidate
			}
		}
		return ""
	}

	if found := checkDir(cwd); found != "" {
		return found
	}
	if repoRoot != "" && filepath.Clean(repoRoot) != filepath.Clean(cwd) {
		if found := checkDir(repoRoot); found != "" {
			return found
		}
	}
	return ""
}

// extractProjectFromCWD extracts a clean project folder name from cwd when it is
// inside a user workspace rather than /, $HOME, or system/application/dot directories.
func extractProjectFromCWD(cwd, home string) string {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		return ""
	}
	clean := filepath.Clean(trimmed)
	if !filepath.IsAbs(clean) || clean == "/" || clean == "." {
		return ""
	}

	cleanHome := ""
	if strings.TrimSpace(home) != "" {
		cleanHome = filepath.Clean(home)
		if clean == cleanHome {
			return ""
		}
	}

	// Skip macOS system, temporary, runtime, and application bundle paths.
	for _, sysPrefix := range []string{
		"/System",
		"/Library",
		"/Applications",
		"/Volumes",
		"/usr",
		"/bin",
		"/sbin",
		"/var",
		"/private",
		"/tmp",
		"/etc",
		"/opt",
		"/dev",
	} {
		if clean == sysPrefix || strings.HasPrefix(clean, sysPrefix+"/") {
			return ""
		}
	}

	if cleanHome != "" && strings.HasPrefix(clean, cleanHome+"/") {
		rel := strings.TrimPrefix(clean, cleanHome+"/")
		topSeg := rel
		if idx := strings.IndexByte(rel, '/'); idx >= 0 {
			topSeg = rel[:idx]
		}
		// Skip ~/Library and hidden config/cache directories (e.g. ~/.gemini, ~/.config).
		if topSeg == "Library" || strings.HasPrefix(topSeg, ".") {
			return ""
		}
	}

	base := filepath.Base(clean)
	if base == "" || base == "." || base == "/" || strings.HasPrefix(base, ".") {
		return ""
	}
	return base
}

// classifyService identifies common developer and macOS desktop/system services from
// command-line context, process name, and well-known ports.
func classifyService(processName, commandLine string, port int) string {
	// Check high-specificity command line signals first (e.g. .app bundles, Chrome DevTools,
	// Vite/Next.js) because macOS lsof truncates process names and Electron apps share "Electron".
	if svc := classifyBySpecificCommandLine(processName, commandLine, port); svc != "" {
		return svc
	}
	if svc := classifyByProcessName(processName); svc != "" {
		return svc
	}
	if svc := classifyByCommandLine(commandLine); svc != "" {
		return svc
	}
	return classifyByPort(port)
}

func classifyBySpecificCommandLine(processName, cmdLine string, port int) string {
	lower := strings.ToLower(strings.TrimSpace(cmdLine))
	procLower := strings.ToLower(strings.TrimSpace(processName))

	if lower != "" {
		// Chrome / Chromium DevTools remote debugging
		if strings.Contains(lower, "google chrome.app") || strings.Contains(lower, "chromium.app") ||
			strings.Contains(lower, "google-chrome") {
			if port == 9222 || strings.Contains(lower, "--remote-debugging-port") {
				return "chrome-devtools"
			}
			return "chrome"
		}

		// Specific macOS .app bundles & desktop developer tools (checked before generic Electron/Node).
		switch {
		case strings.Contains(lower, "controlcenter.app"):
			return "airplay"
		case strings.Contains(lower, "antigravity ide.app") || strings.Contains(lower, "/antigravity-cli/") ||
			strings.Contains(lower, "agypet.app") || strings.Contains(lower, "/agy-petd") ||
			strings.Contains(lower, "/.gemini/bin/agy"):
			return "antigravity"
		case strings.Contains(lower, "cursor.app"):
			return "cursor"
		case strings.Contains(lower, "visual studio code.app"):
			return "vscode"
		case strings.Contains(lower, "clash verge.app") || strings.Contains(lower, "clashx.app") ||
			strings.Contains(lower, "mihomo"):
			return "clash"
		case strings.Contains(lower, "raycast.app"):
			return "raycast"
		case strings.Contains(lower, "wechat.app"):
			return "wechat"
		case strings.Contains(lower, "lark.app") || strings.Contains(lower, "feishu.app"):
			return "feishu"
		case strings.Contains(lower, "docker.app") || strings.Contains(lower, "orbstack.app"):
			return "docker"
		case strings.Contains(lower, "ollama.app"):
			return "ollama"
		case strings.Contains(lower, "slack.app"):
			return "slack"
		case strings.Contains(lower, "discord.app"):
			return "discord"
		case strings.Contains(lower, "spotify.app"):
			return "spotify"
		case strings.Contains(lower, "figma.app"):
			return "figma"
		}

		// JS/TS frameworks running under node/bun/deno (prefer framework name over generic "node").
		fields := strings.Fields(lower)
		for i, tok := range fields {
			base := filepath.Base(tok)
			switch {
			case base == "vite" || strings.HasSuffix(tok, "/vite/bin/vite.js"):
				return "vite"
			case base == "next-server" || strings.HasSuffix(tok, "/.bin/next") ||
				(base == "next" && i+1 < len(fields) && (fields[i+1] == "dev" || fields[i+1] == "start")):
				return "nextjs"
			}
		}
	}

	// Process-name + port combination when command line is unavailable.
	if (procLower == "google" || strings.HasPrefix(procLower, "google chrome")) && port == 9222 {
		return "chrome-devtools"
	}

	return ""
}

func classifyByProcessName(name string) string {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(name)))
	if base == "" || base == "." || base == "/" {
		return ""
	}

	switch {
	case base == "postgres" || base == "postmaster" || base == "pg_ctl" || strings.HasPrefix(base, "postgres"):
		return "postgres"
	case base == "redis-server" || base == "redis" || base == "valkey-server" || strings.HasPrefix(base, "redis-"):
		return "redis"
	case base == "vite":
		return "vite"
	case base == "next-server":
		return "nextjs"
	case base == "node" || base == "nodejs" || base == "npm" || base == "pnpm" || base == "yarn" ||
		base == "nodemon" || base == "tsx" || base == "ts-node":
		return "node"
	case base == "bun":
		return "bun"
	case base == "deno":
		return "deno"
	case base == "go" || base == "dlv" || base == "air" || base == "gopls":
		return "go"
	case base == "python" || strings.HasPrefix(base, "python3") || strings.HasPrefix(base, "python2") ||
		base == "uvicorn" || base == "gunicorn" || base == "flask" || base == "celery" ||
		base == "jupyter" || base == "jupyter-lab" || base == "jupyter-notebook":
		return "python"
	case base == "nginx":
		return "nginx"
	case base == "mysqld" || base == "mysql" || base == "mariadbd" || base == "mariadb":
		return "mysql"
	case base == "mongod" || base == "mongos" || base == "mongo":
		return "mongo"
	case base == "docker" || base == "dockerd" || base == "docker-proxy" ||
		strings.HasPrefix(base, "com.docker.") || strings.HasPrefix(base, "orbstack") ||
		base == "colima" || base == "vpnkit-bridge" || base == "limactl":
		return "docker"
	case base == "caddy":
		return "caddy"
	case base == "java" || base == "javaw":
		return "java"
	case base == "ruby" || strings.HasPrefix(base, "ruby3") || strings.HasPrefix(base, "ruby2") ||
		base == "puma" || base == "unicorn" || base == "rails" || base == "rackup" || base == "sidekiq" || base == "thin":
		return "ruby"
	case base == "php" || base == "php-fpm":
		return "php"
	// Common macOS system & desktop developer apps (including lsof 9-char truncated names).
	case base == "controlcenter" || base == "controlce":
		return "airplay"
	case base == "rapportd":
		return "rapport"
	case base == "clash" || base == "clash-verge" || base == "clash-ver" || base == "clash-meta" || base == "mihomo":
		return "clash"
	case base == "sing-box" || base == "v2ray" || base == "xray":
		return "proxy"
	case base == "raycast":
		return "raycast"
	case base == "antigravity" || base == "antigravi" || base == "agy" || base == "agy-petd":
		return "antigravity"
	case base == "cursor":
		return "cursor"
	case base == "wechat":
		return "wechat"
	case base == "feishu" || base == "lark":
		return "feishu"
	case base == "electron":
		return "electron"
	case base == "ollama":
		return "ollama"
	case base == "tailscale" || base == "tailscaled":
		return "tailscale"
	case base == "cloudflared":
		return "cloudflared"
	case base == "syncthing":
		return "syncthing"
	case base == "grafana" || base == "grafana-server":
		return "grafana"
	case base == "prometheus":
		return "prometheus"
	case base == "minio":
		return "minio"
	case base == "ssh" || base == "sshd":
		return "ssh"
	default:
		return ""
	}
}

func classifyByCommandLine(cmdLine string) string {
	trimmed := strings.TrimSpace(cmdLine)
	if trimmed == "" {
		return ""
	}

	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return ""
	}

	// Check argv[0] basename first (often untruncated compared to lsof `c`).
	if svc := classifyByProcessName(fields[0]); svc != "" {
		return svc
	}

	lower := strings.ToLower(trimmed)

	// `go run` executes compiled binaries out of a `go-build` cache directory.
	if strings.Contains(lower, "/go-build") || strings.Contains(lower, "go-build/") {
		return "go"
	}

	// Inspect individual tokens/basenames to avoid substring false positives in unrelated paths.
	for i, tok := range fields {
		ltok := strings.ToLower(tok)
		base := strings.ToLower(filepath.Base(ltok))

		switch {
		case base == "postgres" || base == "postmaster":
			return "postgres"
		case base == "redis-server" || base == "valkey-server":
			return "redis"
		case base == "mysqld" || base == "mariadbd":
			return "mysql"
		case base == "mongod" || base == "mongos":
			return "mongo"
		case base == "nginx":
			return "nginx"
		case base == "caddy":
			return "caddy"
		case base == "docker-proxy" || base == "dockerd" || strings.HasPrefix(base, "com.docker.") ||
			base == "orbstack" || base == "colima":
			return "docker"
		case base == "vite":
			return "vite"
		case base == "next-server":
			return "nextjs"
		case base == "node" || base == "nodejs" || base == "nuxt" || base == "webpack" ||
			base == "nodemon" || base == "tsx" || base == "ts-node" || base == "react-scripts" || base == "nest":
			return "node"
		case base == "bun":
			return "bun"
		case base == "deno":
			return "deno"
		case base == "python" || strings.HasPrefix(base, "python3") || base == "uvicorn" ||
			base == "gunicorn" || base == "flask" || base == "django-admin" || base == "manage.py" ||
			base == "fastapi" || base == "celery" || base == "streamlit":
			return "python"
		case base == "java" || strings.HasSuffix(base, ".jar") || base == "catalina" || base == "gradle":
			return "java"
		case base == "ruby" || base == "puma" || base == "unicorn" || base == "rails" ||
			base == "rackup" || base == "sidekiq" || base == "sinatra":
			return "ruby"
		case base == "electron":
			return "electron"
		case base == "go" && i+1 < len(fields) && (fields[i+1] == "run" || fields[i+1] == "test"):
			return "go"
		}
	}

	return ""
}

func classifyByPort(port int) string {
	switch port {
	case 5432:
		return "postgres"
	case 6379:
		return "redis"
	case 3306:
		return "mysql"
	case 27017:
		return "mongo"
	case 9222:
		return "chrome-devtools"
	default:
		return ""
	}
}
