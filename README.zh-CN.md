# macops

**单二进制 macOS DevOps 与开发者本地状态中枢 — CLI + 极简 TUI，灵感源自 [Mole](https://github.com/tw93/mole)。**

[![Go Version](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![Platform](https://img.shields.io/badge/Platform-macOS%20(arm64%20%7C%20amd64)-000000?logo=apple&logoColor=white)](#安装)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

[English](README.md) | 简体中文

---

`macops` 为 macOS 工程师提供一个高速、无常驻守护进程、默认零 `sudo` 的本地环境观测与安全控制面板，覆盖四大核心运维域：

- **Ports（端口与进程）** — 采集监听中的 TCP 端口（`lsof` + `ps`），自动识别所属 Git 仓库、Docker Compose 项目与常见开发服务（`postgres`、`redis`、`node`、`go`、`python`、`nginx` 等），并提供受保护进程拦截的安全终止机制。
- **Tunnels（SSH 隧道）** — 解析 `~/.ssh/config` 主机与端口转发元数据（绝不读取私钥），发现活跃 SSH 端口转发进程（`-L`/`-R`/`-D`），检测本地端口冲突，并通过 `BatchMode=yes` 安全启停隧道。
- **Network（网络与代理）** — 统一查看 macOS 网络服务、系统代理（`scutil --proxy`）、脱敏后的环境变量代理、DNS 解析器（`scutil --dns`）、自定义 `/etc/hosts` 条目，支持 TCP 连通性/延迟探测及 DNS 缓存刷新预览。
- **Containers & Services（容器与本地服务）** — 同时监控 Docker / OrbStack / Colima / Rancher Desktop 容器与 Homebrew 后台服务（`brew services`），当某项运行时未安装或未启动时独立优雅降级。

单个静态 Go 二进制，双模式原生支持：
1. **交互式 TUI**（在 TTY 中直接运行 `macops`）— 基于 Bubble Tea + Lip Gloss 构建的全宽极简工程界面。
2. **脚本与 AI Agent CLI**（`macops <subcommand> --json`）— 确定性 JSON 输出（空切片恒为 `[]`，绝不输出 `null`）、明确退出码与 `--dry-run` 预演，适配 Shell 管道与 AI 编程助手。

---

## 系统架构

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/architecture/macops-architecture-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/architecture/macops-architecture-light.png">
  <img alt="macops 系统架构图" src="docs/architecture/macops-architecture-light.png" width="100%">
</picture>

> 可在本地浏览器打开交互式架构图 [`docs/architecture/macops-architecture.html`](docs/architecture/macops-architecture.html)（或查看矢量 SVG：[浅色版](docs/architecture/macops-architecture-light.svg) / [深色版](docs/architecture/macops-architecture-dark.svg)）。

核心架构约束：
- **领域层零第三方依赖** — `internal/model`、`internal/execx`、`internal/ports`、`internal/tunnels`、`internal/netinfo`、`internal/docker` 仅使用 Go 标准库；Bubble Tea 与 Lip Gloss 严格隔离在 `internal/tui`。
- **唯一外部命令边界** — 所有 macOS 原生命令（`lsof`、`ps`、`kill`、`ssh`、`scutil`、`networksetup`、`dscacheutil`、`docker`、`brew`）必须经由 `internal/execx.OSRunner` 以显式参数数组执行（严禁 `sh -c`），强制超时、进程组清理（`Setpgid`）与单流 4 MiB 输出上限。
- **面向接口的 Provider 契约** — CLI 与 TUI 仅依赖 `internal/model.Providers`，所有领域均可通过 `execx.MockRunner` 离线单元测试。

---

## 安装

### Homebrew（macOS）

```bash
brew install --cask penghao/tap/macops
```

可选短别名（`mops` -> `macops`）：

```bash
ln -sf "$(brew --prefix)/bin/macops" "$(brew --prefix)/bin/mops"
```

### Go Install

需要 macOS + Go 1.24+：

```bash
go install github.com/penghao/macops/cmd/macops@latest
```

### 源码构建

```bash
git clone https://github.com/penghao/macops.git
cd macops
make install        # 安装 macops 至 GOBIN / GOPATH/bin
# 或构建到本地 bin/macops：
make build && ./bin/macops --version
```

---

## 快速上手

### 交互式 TUI

在终端中直接运行 `macops`（传入 `--dry-run` 可在 TUI 内全局开启安全预演模式）：

```bash
macops
macops --dry-run
macops --timeout 10s
```

#### TUI 快捷键一览

| 按键 | 功能 |
|---|---|
| `1` – `5` | 直达 `Overview`、`Ports`、`Tunnels`、`Network`、`Containers` 标签页 |
| `Tab` / `Shift+Tab` 或 `h` / `←` / `→` | 向前 / 向后切换标签页（在 1–4 标签页按 `l` 同样切到下一页） |
| `j` / `k` 或 `↓` / `↑` | 上下移动选中光标 |
| `Enter` | 展开/收起详情抽屉（完整命令行 argv、CWD、PPID、运行时长、端口转发与容器详情） |
| `/` | 在当前标签页实时子串过滤（`Enter` 确认，`Esc` 清空） |
| `a` | 切换显示普通 SSH 主机（`Tunnels`）或苹果 mDNS/反向 ARPA 解析器（`Network`） |
| `l` | 在 `Containers` 标签页预览容器日志（支持 `j`/`k`/`g`/`G` 滚动、`r` 刷新、`Esc`/`q`/`l` 关闭） |
| `Esc` | 关闭详情抽屉、清空当前过滤条件并关闭提示条 |
| `r` | 异步并发刷新全部四个领域数据 |
| `x` | 触发上下文安全操作并弹出默认取消的 `[y/N]` 内联确认框（仅 `y` 执行，`N`/`Enter`/`Esc` 取消）：<br>• **Ports**：发送 `SIGTERM`（按 `f` 进入 `SIGKILL` 二次确认；受保护系统进程立即拦截）<br>• **Tunnels**：启动已配置隧道或停止活跃隧道（无端口转发的普通 SSH 主机会安全拒绝）<br>• **Network**：执行/预览 macOS DNS 缓存刷新<br>• **Containers**：启停选中容器或 Homebrew 服务（运行中目标支持按 `r` 重启） |
| `?` | 打开/关闭可滚动快捷键帮助浮层（`j`/`k` 滚动；按 `?`、`Esc` 或 `q` 关闭） |
| `q` / `Ctrl+C` | 干净退出（`exit 0`）并取消所有在途 Provider 上下文 |

---

### CLI 命令参考

#### 全局参数

全局参数支持写在子命令之前或之后（`--` 表示参数解析结束）：

| 参数 | 默认值 | 说明 |
|---|---|---|
| `--json` | `false` | 向 `stdout` 输出确定性 JSON（空列表恒为 `[]`）。出错时输出 `{"error":"...","code":"..."}`。 |
| `--dry-run` | `false` | 执行全部校验与安全检查，仅预览变更命令而不产生副作用。 |
| `--timeout <duration>` | `5s` | 覆盖单次命令超时时间（必须 `> 0`，例如 `10s`）。 |
| `-v`, `--version` | — | 输出版本号（配合 `--json` 输出 `{"version":"..."}`）。 |
| `-h`, `--help` | — | 显示总帮助或子命令帮助（亦支持 `macops help <subcommand>`）。 |

#### 子命令列表

```bash
# 默认行为：TTY 环境启动 TUI；非 TTY 或携带 --json 时输出聚合状态摘要
macops
macops --json

# 并发采集全部 4 个领域的聚合状态快照
macops status [--json]

# Ports：查看或快捷过滤监听端口与进程归属，安全终止进程
macops ports [list|<port|query>] [--json]
macops ports kill <pid> [--force] [--dry-run] [--json]

# Tunnels：查看活跃隧道、已配置端口转发（--all 显示普通 SSH 主机）与端口冲突，启停隧道
macops tunnels [list] [--all] [--json]
macops tunnels start <alias> [--dry-run] [--json]
macops tunnels stop <pid|alias> [--dry-run] [--json]

# Network：查看活跃网卡/VPN、网络服务、代理、主 DNS（--all 包含 mDNS/ARPA）、/etc/hosts、TCP 探测与 DNS 刷新
macops net [status] [--all] [--json]
macops net check <host:port> [--json]
macops net dns-flush [--dry-run] [--json]

# Docker & Homebrew：查看容器与 Brew 服务、日志查询及生命周期控制
macops docker [list] [--json]
macops docker start|stop|restart <target> [--dry-run] [--json]
macops docker logs <target> [--tail 100] [--json]
macops docker brew start|stop|restart <name> [--dry-run] [--json]

# 查看版本信息
macops version [--json]
```

#### 退出码与 JSON 错误码

| 退出码 | 含义 | JSON `code` 取值 |
|---|---|---|
| `0` | 执行成功（含 `--help`、`--version`、`--dry-run`） | — |
| `2` | 参数非法、未知参数/子命令或选项注入拦截 | `invalid_input` |
| `1` | 安全策略拒绝或运行时错误 | `protected_process`、`not_found`、`not_available`、`permission_denied`、`conflict`、`confirmation_required`、`internal_error` |

---

### JSON 输出与 AI 编程助手集成

`macops` 专为自动化脚本与 AI 编程助手（Claude Code、Codex、Cursor、Gemini CLI 等）设计，提供结构化、可预演的本地状态接口：

```bash
# 1. 一条命令并发获取本机四大领域完整 JSON 快照
macops status --json

# 2. 查找占用 3000 端口的进程及其 Git 仓库与服务类型
macops ports --json | jq '.entries[] | select(.port == 3000) | {port, pid, process_name, service, git_repo, protected}'

# 3. 发送 SIGTERM 前先进行 --dry-run 安全预演
macops ports kill 48210 --dry-run --json

# 4. 启动 SSH 隧道前检查端口冲突并预演启动命令
macops tunnels --json | jq '{active: (.active | length), conflicts}'
macops tunnels start prod-db --dry-run --json

# 5. 探测本地数据库 TCP 连通性与耗时（毫秒）
macops net check 127.0.0.1:5432 --json

# 6. 拉取有界容器日志（--tail 自动限制在 1..1000 行）
macops docker logs postgres-dev --tail 50 --json
```

`--json` 错误返回示例（如尝试终止 `launchd` PID 1）：

```json
{
  "error": "protected system process: pid 1 (launchd) cannot be terminated",
  "code": "protected_process"
}
```

---

## 安全与边界保障

`macops` 将本地开发机视为高敏感环境，所有安全约束均在代码层强制落实：

- **默认零 `sudo`** — 所有采集均为普通用户权限运行；非 root 执行 `lsof` 时保持正常状态并给出轻量提示而不要求提权。`macops net dns-flush` 仅运行用户态 `dscacheutil -flushcache` 并输出可直接复制的 `dscacheutil -flushcache && sudo killall -HUP mDNSResponder` 预演命令，绝不调用交互式 `sudo`。
- **绝不读取 SSH 私钥** — `internal/tunnels` 仅解析 `~/.ssh/config` 及安全的相对路径 `Include`（深度上限 3，跳过疑似密钥文件与不安全符号链接）；永不打开 `IdentityFile` 指向的密钥、`id_*`、`*.pem`、`*.key`，仅记录布尔字段 `has_identity_file`。
- **代理与敏感环境变量自动脱敏** — 所有代理环境变量经由 `model.SanitizeProxyURL` / `model.SanitizeEnvValue` 处理，自动将内嵌 `user:pass@` 脱敏为 `***@`，并将含 `SECRET`/`TOKEN`/`PASSWORD`/`_KEY` 的值脱敏为 `***`。
- **macOS 系统关键进程黑名单** — `model.CheckKillSafety` 在任何信号发送与 `--dry-run` 通过前强制执行，拒绝终止 PID `<= 1`、`macops` 自身进程以及 28 个关键 macOS 系统守护进程（`kernel_task`、`launchd`、`WindowServer`、`mDNSResponder`、`sshd`、`Dock`、`Finder` 等）。
- **强制 `--dry-run` 与参数注入防护** — 所有变更类操作支持 `--dry-run` 预演，并通过 `model.ValidateArgToken` 拒绝前导 `-` 及控制字符；SSH 隧道启动固定使用 `BatchMode=yes`、`ExitOnForwardFailure=yes` 与 `-- <alias>`。
- **超时与进程组隔离** — `internal/execx.OSRunner` 是全仓唯一允许使用 `os/exec` 的位置，所有子进程使用独立进程组（`Setpgid: true`），超时或取消时向 `-pgid` 发送 `SIGKILL` 彻底清理，单流输出严格限流 4 MiB。

完整漏洞披露流程与宿主权限边界请参阅 [SECURITY.md](SECURITY.md)。

---

## 参与贡献

欢迎提交 Issue 与 Pull Request！请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md) 了解开发环境搭建、包职责边界、竞态测试要求（`go test -race -count=1 ./...`）及 PR 检查清单。

## 开源协议

MIT License — 详见 [LICENSE](LICENSE)。
