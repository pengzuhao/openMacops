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

// classifyService identifies common developer services from process name, command-line args,
// and well-known ports.
func classifyService(processName, commandLine string, port int) string {
	if svc := classifyByProcessName(processName); svc != "" {
		return svc
	}
	if svc := classifyByCommandLine(commandLine); svc != "" {
		return svc
	}
	return classifyByPort(port)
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
	case base == "node" || base == "nodejs" || base == "npm" || base == "pnpm" || base == "yarn" ||
		base == "next-server" || base == "nodemon" || base == "tsx" || base == "ts-node" || base == "vite":
		return "node"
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
		case base == "node" || base == "nodejs" || base == "next" || base == "next-server" ||
			base == "vite" || base == "nuxt" || base == "webpack" || base == "nodemon" ||
			base == "tsx" || base == "ts-node" || base == "react-scripts" || base == "nest":
			return "node"
		case base == "python" || strings.HasPrefix(base, "python3") || base == "uvicorn" ||
			base == "gunicorn" || base == "flask" || base == "django-admin" || base == "manage.py" ||
			base == "fastapi" || base == "celery" || base == "streamlit":
			return "python"
		case base == "java" || strings.HasSuffix(base, ".jar") || base == "catalina" || base == "gradle":
			return "java"
		case base == "ruby" || base == "puma" || base == "unicorn" || base == "rails" ||
			base == "rackup" || base == "sidekiq" || base == "sinatra":
			return "ruby"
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
	default:
		return ""
	}
}
