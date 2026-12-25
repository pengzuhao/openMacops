# macops

**单二进制 macOS DevOps 与开发者本地状态中枢 — 极简交互式 TUI + 确定性 `--json` CLI，灵感源自 [Mole](https://github.com/tw93/mole)。**

[English](README.md) | 简体中文

[![CI](https://img.shields.io/github/actions/workflow/status/penghao/macops/ci.yml?branch=main&style=flat-square&label=CI)](.github/workflows/ci.yml)
[![Platform](https://img.shields.io/badge/Platform-macOS%20(arm64%20%7C%20amd64)-000000?style=flat-square&logo=apple&logoColor=white)](#快速开始)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-2ea44f?style=flat-square)](LICENSE)

---

## 为什么选择 macops？

日常在 macOS 上开发或排障时，工程师常常需要在 `lsof`、`ps`、`~/.ssh/config`、`scutil`、`docker ps`、`brew services` 之间来回切换，只为确认「3000 端口是谁占的」「代理或 DNS 为什么失效」「SSH 隧道是否还活着」——而手滑敲错 `kill -9` 或在日志里打飞代理凭据又极易踩坑。

`macops` 将四大本地运维域收敛进一个无常驻守护进程、默认零 `sudo` 的静态 Go 二进制：

- **Ports（TCP & UDP 端口与进程）** — 采集监听中的 TCP 与绑定 UDP 端口（`lsof` + `ps`），自动识别所属 Git 仓库、Docker Compose 项目与常见开发服务（`postgres`、`redis`、`node`、`go`、`python`、`nginx` 等），并通过 28 个 macOS 系统进程黑名单保障安全终止。
- **SSH Tunnels（SSH 隧道）** — 解析 `~/.ssh/config` 主机与端口转发元数据（绝不读取私钥），发现活跃 `-L`/`-R`/`-D` 转发进程，检测本地端口冲突，并以 `BatchMode=yes` 安全启停隧道。
- **Network & Proxies（网络与代理）** — 统一查看活跃网卡/VPN、系统网络服务、系统代理（`scutil --proxy`）、自动脱敏的环境变量代理、DNS 解析器（`scutil --dns`）、自定义 `/etc/hosts`、TCP 连通性/延迟探测及 DNS 缓存刷新预演。
- **Containers & Services（容器与 Homebrew 服务）** — 同步观测 Docker / OrbStack / Colima / Rancher Desktop 容器与 `brew services` 后台服务，支持有界日志查询与实时日志流追踪，运行时缺失或停服时各域独立优雅降级。
- **交互式 TUI + AI Agent CLI 双模式** — 在 TTY 直接运行 `macops` 进入 5 标签页 Bubble Tea 工程仪表盘（支持自动刷新、实时日志流、浏览器直达、剪贴板复制、内联 TCP 探测）；配合 `macops <subcommand> --json` 为脚本与 AI 编程助手提供无 `null` 数组、明确退出码与 `--dry-run` 预演能力。

---

## 系统架构

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/architecture/macops-architecture-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/architecture/macops-architecture-light.png">
  <img alt="macops 系统架构图" src="docs/architecture/macops-architecture-light.png" width="100%">
</picture>

> 在本地浏览器打开交互式架构图 [`docs/architecture/macops-architecture.html`](docs/architecture/macops-architecture.html) · 矢量 SVG：[浅色版](docs/architecture/macops-architecture-light.svg) | [深色版](docs/architecture/macops-architecture-dark.svg)

**一眼看懂：**
- **双模式交互层** — `internal/cli`（Go 标准库 `flag`）与 `internal/tui`（Bubble Tea + Lip Gloss）共享同一套 `internal/model.Providers` 接口契约，由 `cmd/macops/main.go` 统一装配。
- **零第三方依赖领域层** — `internal/model`、`internal/execx`、`internal/ports`、`internal/tunnels`、`internal/netinfo`、`internal/docker` 全部仅用 Go 标准库，运行时缺失时各域独立降级，并可通过 `execx.MockRunner` 100% 离线单测。
- **唯一外部命令边界** — `internal/execx.OSRunner` 是全仓唯一允许使用 `os/exec` 的位置：显式 argv 参数数组（严禁 `sh -c`）、强制有限超时、独立进程组隔离（`Setpgid` + 超时清理 `-pgid`）与单流 `4 MiB` 输出上限。

---

## 核心工作流

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/architecture/macops-workflow.dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/architecture/macops-workflow.light.png">
  <img alt="macops 核心工作流图" src="docs/architecture/macops-workflow.light.png" width="100%">
</picture>

> 在本地浏览器打开交互式工作流图 [`docs/architecture/macops-workflow.html`](docs/architecture/macops-workflow.html) · 矢量 SVG：[浅色版](docs/architecture/macops-workflow.light.svg) | [深色版](docs/architecture/macops-workflow.dark.svg)

1. **入口分发与模式识别（`CLI / TUI Entry`）** — `cmd/macops` 接管系统中断信号（`SIGINT`/`SIGTERM`）并装配 `OSRunner` 与四大 Provider；检测到交互式 TTY 时启动 5 标签页 TUI，非 TTY 或携带子命令/`--json` 时进入 CLI 分发。
2. **安全门禁与预演校验（`Safety Guardrails` → `Dry-Run / Refused`）** — 任何写操作执行前先经由 `model.ValidateArgToken` 拦截前导 `-` 选项注入与控制字符，由 `model.CheckKillSafety` 拦截 PID `<= 1`、自身进程与 28 个受保护系统守护进程；携带 `--dry-run` 时返回预演命令且零副作用。
3. **并发采集与只读脱敏（`Domain Providers` & `Config & Redact`）** — `CollectStatus`（或 TUI 异步 `tea.Cmd`）并发采集四个领域；只读解析 `~/.ssh/config`（绝不触碰私钥）与 `/etc/hosts`，并通过 `model.SanitizeProxyURL` / `model.SanitizeEnvValue` 对代理与敏感环境变量自动脱敏。
4. **隔离执行宿主命令（`execx.OSRunner` → `macOS Host CLIs`）** — 所有外部命令（`lsof`、`ps`、`kill`、`ssh`、`scutil`、`networksetup`、`dscacheutil`、`docker`、`brew`）经 `OSRunner` 以显式 argv、有限 `--timeout`、`Setpgid` 进程组与输出限流执行（容器实时日志经 `StreamRunner` 流式输出）。
5. **优雅降级与确定性输出（`TUI / JSON Output`）** — 缺失工具或停服运行时按域独立标记 `StatusAvailable` / `StatusDegraded` / `StatusUnavailable`，所有空切片规范化为 `[]`，最终渲染至实时 TUI 或携带明确退出码（`0`/`1`/`2`）的 JSON/文本输出。

---

## 核心能力

### 四大运维域一览

| 领域 | 采集与识别能力 | 安全操作（均支持 `--dry-run`） | 优雅降级策略 |
|---|---|---|---|
| **Ports**（`internal/ports`） | 监听 TCP 与绑定 UDP 端口（`lsof` + `ps`），自动识别 Git 仓库、Docker Compose 项目与常见开发服务（`postgres`、`redis`、`node`、`go`、`python`、`nginx` 等） | `ports kill <pid>`（默认 `SIGTERM`，`--force` 升级 `SIGKILL`，受 28 个系统进程黑名单保护） | 非 root 执行 `lsof` 仅展示当前用户端口并给出温和提示，不要求提权 |
| **Tunnels**（`internal/tunnels`） | 解析 `~/.ssh/config` 主机与端口转发元数据（递归深度 `<= 3`，零私钥读取）、活跃 `-L`/`-R`/`-D` SSH 进程与本地端口冲突 | `tunnels start <alias>`（`BatchMode=yes`、`ExitOnForwardFailure=yes`）、`tunnels stop <pid\|alias>` | 无 `~/.ssh/config` 或无活跃隧道时返回干净空列表 |
| **Network**（`internal/netinfo`） | 活跃网卡/VPN、`networksetup` 网络服务、`scutil --proxy`、脱敏环境变量代理、`scutil --dns`、自定义 `/etc/hosts` | `net check <host:port>`（纯 Go `net.Dialer` TCP 延迟探测）、`net dns-flush`（用户态 `dscacheutil -flushcache` + 可复制 `sudo` 提示） | 绝不拉起交互式 `sudo`，以 `RequiresSudo` 字段清晰提示 |
| **Containers & Services**（`internal/docker`） | 自动识别 Docker / OrbStack / Colima / Rancher Desktop 容器与 Compose 标签，并同步读取 `brew services` | `docker start\|stop\|restart <target>`、`docker logs <target> [--tail 1..1000]`、`docker brew start\|stop\|restart <name>` | `DockerStatus` 与 `BrewStatus` 独立状态追踪，任一缺失不影响其余域 |

### 交互式 TUI 快捷键

在终端中直接运行 `macops` 启动（空闲时每 `3s` 自动刷新；处于浮层、过滤、确认框或实时日志流时自动暂停以免打断操作）：

| 按键 | 功能 |
|---|---|
| `1` – `5` | 直达 `Overview`、`Ports`、`Tunnels`、`Network`、`Containers` 标签页 |
| `Tab` / `Shift+Tab` 或 `h` / `←` / `→` | 向前 / 向后切换标签页（在 1–4 标签页按 `l` 同样切到下一页） |
| `j` / `k` 或 `↓` / `↑` | 上下移动选中光标 |
| `Enter` | 展开/收起详情抽屉（完整命令行 argv、CWD、PPID、运行时长、转发与端口映射） |
| `/` | 在当前标签页实时子串过滤（`Enter` 确认，`Esc` 清空） |
| `a` | 切换显示普通 SSH 主机（`Tunnels`）或苹果 mDNS/反向 ARPA 解析器（`Network`） |
| `l` | 在 `Containers` 标签页预览容器日志（`j`/`k`/`PgUp`/`PgDn`/`g`/`G` 滚动、`r` 刷新、`f` 切换实时追踪、`Esc`/`q`/`l` 关闭） |
| `f` | 在 `Containers` 标签页实时追踪选中容器日志（`docker logs -f`，环形缓冲上限 5,000 行） |
| `o` | 在默认浏览器打开选中端口/隧道的 `http://localhost:<port>`（支持 `--dry-run`） |
| `c` | 按当前上下文复制内容到剪贴板（`pbcopy`：`localhost` 地址、DNS 刷新命令或容器/服务名） |
| `n` | 打开内联 TCP 连通性与延迟探测弹窗（自动预填当前选中的端口或隧道） |
| `p` | 暂停 / 恢复 3 秒周期后台自动刷新 |
| `r` | 立即异步并发刷新全部四个领域数据 |
| `x` | 触发上下文安全操作并弹出默认取消的 `[y/N]` 内联确认框（仅 `y` 执行，`N`/`Enter`/`Esc` 取消）：<br>• **Ports**：发送 `SIGTERM`（按 `f` 进入 `SIGKILL` 二次确认；受保护系统进程立即拦截）<br>• **Tunnels**：启动已配置隧道或停止活跃隧道（无端口转发的普通 SSH 主机会安全拒绝）<br>• **Network**：执行/预览 macOS DNS 缓存刷新<br>• **Containers**：启停选中容器或 Homebrew 服务（运行中目标支持按 `r` 重启） |
| `Esc` | 关闭详情抽屉、清空当前过滤条件并关闭提示条 |
| `?` | 打开/关闭可滚动快捷键帮助浮层（`j`/`k` 滚动；按 `?`、`Esc` 或 `q` 关闭） |
| `q` / `Ctrl+C` | 干净退出（`exit 0`）并取消所有在途 Provider 上下文 |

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

### JSON 输出与 AI 编程助手集成

`macops` 原生面向 Shell 自动化管道与 AI 编程助手设计，所有输出结构稳定且支持操作前预演：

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

### 安全与边界保障

- **默认零 `sudo`** — 全程以普通用户权限运行；`macops net dns-flush` 仅执行用户态 `dscacheutil -flushcache` 并输出可复制的 `dscacheutil -flushcache && sudo killall -HUP mDNSResponder`，绝不拉起交互式 `sudo`。
- **绝不读取 SSH 私钥** — `internal/tunnels` 仅读取 `~/.ssh/config` 及安全的相对 `Include`（深度 `<= 3`，自动跳过 `id_*`、`*.pem`、`*.key` 与不安全符号链接），仅记录布尔值 `has_identity_file`。
- **自动凭据脱敏** — 代理 URL 经 `model.SanitizeProxyURL` 将 `user:pass@` 脱敏为 `***@`，含 `SECRET`/`TOKEN`/`PASSWORD`/`PASSWD`/`*_KEY` 的环境变量脱敏为 `***`。
- **28 个受保护系统进程黑名单** — `model.CheckKillSafety` 在任何信号发送与 `--dry-run` 通过前强制拒绝 PID `<= 1`、自身 PID 及 `kernel_task`、`launchd`、`WindowServer`、`mDNSResponder`、`sshd`、`Dock`、`Finder` 等 28 个关键守护进程。
- **选项注入与进程组隔离** — `model.ValidateArgToken` 拒绝前导 `-` 与控制字符；`execx.OSRunner` 强制有限超时、`Setpgid` 进程组清理与单流 `4 MiB` 上限。
- **100% 本地离线** — 零遥测、零埋点、零崩溃上报、零联网检查更新。

---

## 快速开始

### 环境要求

- **macOS**（`darwin/arm64` 或 `darwin/amd64`）
- **Go 1.24+**（仅 `go install` 或源码构建需要）
- macOS 原生基础工具（`lsof`、`ps`、`ssh`、`scutil`、`networksetup`、`dscacheutil`）
- 可选：Docker / OrbStack / Colima / Rancher Desktop 与 Homebrew

### 安装

```bash
# Homebrew（macOS）
brew install --cask penghao/tap/macops

# 可选短别名（mops -> macops）
ln -sf "$(brew --prefix)/bin/macops" "$(brew --prefix)/bin/mops"

# 或通过 Go 工具链安装（需 Go 1.24+）
go install github.com/penghao/macops/cmd/macops@latest
```

### 源码构建与测试

```bash
git clone https://github.com/penghao/macops.git
cd macops

# 静态检查与离线竞态单测
make vet
make test-race

# 构建本地二进制到 bin/macops（或用 `make install` 安装到 GOBIN / GOPATH/bin）
make build
./bin/macops --version
```

### 首次运行

```bash
macops                  # 启动 5 标签页交互式 TUI
macops --dry-run        # 在 TUI 中全局开启安全预演模式
macops --timeout 10s    # 覆盖默认 5s 子进程超时时间
macops status --json    # 为脚本 / AI 助手输出四大领域聚合快照
```

### macOS 系统权限说明

- **无需 `sudo`、无需完全磁盘访问权限、无需任何辅助功能 / TCC 授权弹窗。**
- 非 root 权限下，`lsof` 仅展示当前用户进程监听的端口，`macops` 会温和提示而不会强求提权。
- 完整系统级 DNS 刷新（`sudo killall -HUP mDNSResponder`）绝不自动提权执行：`macops net dns-flush` 仅刷新用户态缓存并给出可直接复制的命令（在 TUI `Network` 标签页按 `c` 即可一键复制）。

---

## 项目结构

```text
.
├── cmd/macops/                       # 极薄入口：信号上下文、OSRunner 与四大 Provider 装配
├── internal/
│   ├── execx/                        # 唯一 os/exec 边界（OSRunner、StreamRunner、Setpgid、MockRunner）
│   ├── model/                        # 共享领域模型、Provider 接口、错误码与安全门禁
│   ├── ports/                        # 监听 TCP/UDP 端口采集、Git/Compose/服务识别、安全终止
│   ├── tunnels/                      # ~/.ssh/config 元数据解析、活跃隧道、端口冲突检测与启停
│   ├── netinfo/                      # 网卡/网络服务、系统与环境变量代理、DNS、/etc/hosts、TCP 探测
│   ├── docker/                       # Docker/OrbStack/Colima/Rancher 容器与 Homebrew 后台服务
│   ├── cli/                          # 标准库 flag CLI 分发、并发状态聚合、JSON/文本渲染
│   └── tui/                          # Bubble Tea + Lip Gloss 5 标签页交互式 TUI 与实时日志视图
├── docs/
│   ├── SPEC.md                       # 架构与工程规格说明书
│   └── architecture/                 # Archify 交互式 HTML 与浅色/深色 PNG/SVG 架构图及工作流图
├── .github/
│   ├── ISSUE_TEMPLATE/               # Bug 报告与功能需求表单模板
│   ├── PULL_REQUEST_TEMPLATE.md      # PR 验证与安全检查清单
│   └── workflows/                    # CI（macOS vet/test-race/build）与 GoReleaser 发布流程
├── Makefile                          # build、install、test、test-race、vet、clean
├── .goreleaser.yaml                  # macOS 制品发布与 Homebrew Cask 打包配置
├── CONTRIBUTING.md                   # 贡献指南与包边界规范
├── SECURITY.md                       # 安全漏洞披露流程与宿主权限边界
└── LICENSE                           # MIT 开源协议
```

---

## 文档、贡献与安全

| 文档 | 说明 |
|---|---|
| [docs/SPEC.md](docs/SPEC.md) | 完整架构设计、Provider 契约与工程不变量 |
| [CONTRIBUTING.md](CONTRIBUTING.md) | 本地开发、依赖隔离规范与 PR 检查清单 |
| [SECURITY.md](SECURITY.md) | 私有安全漏洞上报渠道与宿主权限/隐私边界说明 |
| [LICENSE](LICENSE) | MIT 开源协议 |
