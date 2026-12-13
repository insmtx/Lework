<div align="center">

<!--
  Asset notes:
  - Badges (license / go / web / website): self-contained SVGs bundled in the repo at docs/images/badges/ — no external network dependency.
  - Logo: docs/images/logo.png (original source: docs/images/logo.svg).
-->
<img src="./docs/images/logo.png" width="120" height="120" alt="Lework" />

# Lework

Open-source, self-hostable, enterprise-grade AI work platform.

> **Current stage serves individual users only: a single-user, multi-node OpenCode control plane.**

[![License](./docs/images/badges/license.svg)](./LICENSE)
![Go](./docs/images/badges/go.svg)
![Web](./docs/images/badges/web.svg)
[![Website](./docs/images/badges/website.svg)](https://lework.ai/)

**Contents** · [Current Stage](#current-stage) · [Enterprise Vision](#enterprise-vision) · [Understand in a Minute](#understand-in-a-minute) · [Core Capabilities](#core-capabilities) · [System Architecture](#system-architecture) · [Download](#download) · [Quick Start](#quick-start) · [Development Guide](#development-guide) · [Related Documents](#related-documents) · [Contributing](#contributing) · [Community & Support](#community--support) · [License](#license)

</div>

---

## Current Stage

Manage `lework agent` on multiple machines from a modern GUI; each agent manages its local OpenCode:

- One view for nodes, project directories, sessions, tool calls, and permission approvals;
- Both the mobile app and the browser console cover daily work; mobile is first-class;
- Accounts own nodes: sign in, then pair a node by QR code or short code;
- Inspect diffs, browse files, and open a session-level terminal;
- Agents connect outbound to the control plane; no inbound ports and no SSH;
- Session and execution state come from the owning engine (OpenCode / Codex); Lework does not implement its own Agent Runtime.

**Target users**: individual developers and researchers with two or more machines (laptop, workstation, server, DGX Spark).

- Available today: [Current limitations](docs/product/current-limitations.md)
- Roadmap: [I0–I5](docs/product/roadmap.md)
- Positioning: [Product overview](docs/product/overview.md)

## Enterprise Vision

"Enterprise-grade" describes engineering quality, private deployment, and self-hostability. It belongs to the brand and marketing layer and **does not mean those services are available today**.

Organizations, departments, RBAC, multi-tenancy, billing, and a built-in knowledge base are outside the current scope and are not advertised as shipped capabilities. The legacy enterprise product line was removed in 2026-12; see `CHANGELOG.md` for history.

## Understand in a Minute

```text
Control plane (browser on your machine)
  ├── Node A: lework agent → opencode serve
  ├── Node B: lework agent → opencode serve
  └── Node C (DGX Spark): lework agent → opencode serve

Pick a node → pick a project directory → open or create a session → send a task
  → watch messages / tools / approvals → inspect diff / files / terminal
```

One window for many machines, without one TUI per machine.

## Core Capabilities

| Capability | Description | Stage |
|---|---|---|
| Multi-node registration & heartbeat | Agents connect outbound over WSS; reconnect; no inbound ports | Shipped |
| Accounts & node pairing | Email/password login; nodes join an account by QR code or short code | Shipped |
| OpenCode / Codex supervision | Agent starts and supervises local engines, loopback only | Shipped |
| Unified sessions | Create / resume / interrupt sessions by directory; messages, tools, approvals | Shipped |
| Diff / files / terminal | Per-turn diff; file browse and download; session-level PTY | Shipped |
| Mobile | Expo Android app: sessions, approvals, files, schedules, push | Shipped |
| Projects, schedules & archive | Cross-node project grouping, scheduled runs, logical archive | Shipped |
| Automatic cross-node scheduling | Pick the execution node automatically | I2 |
| Git task context | Project on A, execute on B, return to A | I3 |
| Config & Action control plane | Read, write, roll back plugins, MCP, models, Actions | I4 |

## System Architecture

```text
Browser (Next.js) / Mobile (Expo)   frontend/apps/{control-plane,mobile}
    │ HTTP + SSE + WebSocket
    ▼
Lework Control Plane (Go + PostgreSQL + NATS, `lework serve`)
    │ WSS outbound
    ▼
lework agent (`lework agent`) ──► opencode serve / codex app-server (127.0.0.1)
```

- Control plane: node registry, event hub, browser API, agent gateway, PostgreSQL storage and NATS event fan-out;
- Node side: `lework agent` handles registration, heartbeat, engine supervision, PTY, and local proxy (Git/config are I3/I4);
- Source of truth: sessions, messages, diffs, approvals, and files all come from the owning engine.

See [Architecture overview](docs/architecture/overview.md) and [As-built baseline](docs/architecture/as-built.md).

## Download

Prebuilt artifacts are published to COS. The current stable version is **v0.18.4**;
the latest version number is always in
[LATEST.txt](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/LATEST.txt).
To fetch another version, replace `0.18.4` in the URLs below.

### Mobile

COS does not serve `.apk` files directly, so the Android build is distributed as a
zip; unzip it to install:

- [lework-android-0.18.4.zip](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/android/lework-android-0.18.4.zip)

### Server / node binaries

Single-file binaries containing both `lework serve` and `lework agent`, with the
control plane UI embedded.

| Platform | Archive |
|---|---|
| Linux amd64 | [lework-linux_amd64-0.18.4.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/server/lework-linux_amd64-0.18.4.tar.gz) |
| Linux arm64 | [lework-linux_arm64-0.18.4.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/server/lework-linux_arm64-0.18.4.tar.gz) |
| macOS arm64 | [lework-darwin_arm64-0.18.4.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/server/lework-darwin_arm64-0.18.4.tar.gz) |
| macOS amd64 | [lework-darwin_amd64-0.18.4.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/server/lework-darwin_amd64-0.18.4.tar.gz) |
| Windows amd64 | [lework-windows_amd64-0.18.4.zip](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/server/lework-windows_amd64-0.18.4.zip) |

Checksums: [0.18.4/SHA256SUMS.txt](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/SHA256SUMS.txt)

## Quick Start

### Prerequisites

- Go 1.25+
- Node.js / pnpm (to build the control plane UI)
- PostgreSQL and NATS with JetStream (use `make run` for the local dependency stack)
- `opencode` installed on each target node

### Build

```bash
git clone https://github.com/insmtx/lework.git
cd Lework
make build          # builds frontend/apps/control-plane and produces bundles/lework
```

Backend only:

```bash
go build -o ./bundles/lework ./backend/cmd/lework/
```

Without generated frontend assets, `/` shows a build notice; the API still works.

### Start the control plane

```bash
./bundles/lework serve \
  --listen 127.0.0.1:8787 \
  --nats-url nats://127.0.0.1:4222 \
  --database-url postgres://lework@127.0.0.1:5432/lework
```

It binds to loopback by default. Open `http://127.0.0.1:8787/`.
An empty database creates the default administrator `admin` / `admin123` on first
start; change that password before exposing the service. Print the enrollment
token with `./bundles/lework serve token`.

### Start a node agent

A config file is optional. The agent connects to the production control plane at
`ws://le.ckeyer.com/api/agent/connect` by default:

```bash
./bundles/lework agent
```

For a local control plane, point it explicitly:

```bash
./bundles/lework agent --control-plane-url ws://127.0.0.1:8787/api/agent/connect
```

On first start, with no local credential, the agent prints a QR code and a 5-digit
pairing code. Sign in on the web or mobile app and scan/enter the code; the node
then belongs to that account. The credential is written next to the config as
`node.credential` (`0600`); use `--credential-file` when that directory is not
writable. `lework agent claim` reprints the pairing code if logs scrolled it away.

Write a config only when you need a fixed node name or workspace roots
(`/etc/lework/agent.yaml`, or point `lework agent --config` at a unified
`lework.yaml`):

```yaml
control_plane_url: ws://127.0.0.1:8787/api/agent/connect
node_name: dev-box
workspace_roots:
  - /home/me/projects
opencode:
  binary: opencode
  port: 4096
  service_mode: shared
```

```bash
./bundles/lework agent --config /etc/lework/agent.yaml
```

`workspace_roots` restricts where sessions can be created and files can be read. Project directories that already exist in this node's OpenCode, and their git worktrees, are also accepted when the user picks one explicitly. Full protocol and troubleshooting: [Control plane operations](docs/operations/control-plane.md).

## Development Guide

### Repository Structure

```text
Lework/
├── backend/
│   ├── cmd/lework/              # serve / agent entrypoints
│   ├── internal/controlplane/   # control plane: nodes, events, browser API, agent gateway, PostgreSQL
│   ├── internal/agentd/         # node agent: registration, OpenCode/Codex supervision, PTY, WSS transport
│   ├── internal/infra/mq/       # NATS publish/subscribe
│   ├── pkg/messaging/           # inter-process protocol types and subjects
│   └── config/                  # shared nats: / database: sections
├── frontend/
│   ├── apps/control-plane/      # browser control plane
│   ├── apps/mobile/             # mobile app (first-class)
│   └── packages/                # shared frontend packages
├── deployments/                 # build (images), env (local dependency stack)
├── docs/                        # product / architecture / design / frontend / operations
├── Makefile / go.mod / AGENTS.md / CONTRIBUTING.md / LICENSE
```

### Common Commands

```bash
make build                       # build control-plane UI + lework binary
make frontend-control-plane      # build the control-plane UI only
go test ./...                    # default tests
go test -p 1 ./...               # serial, same as CI
go test ./backend/cmd/lework ./backend/internal/agentd/...
go vet ./...
```

### Conventions & Notes

- **Module path**: internal imports use `github.com/insmtx/lework/...`;
- **No Agent Runtime in the control plane**: do not add a home-grown runtime, task state machine, or org/permission model;
- **OpenCode is the only source of truth**: do not duplicate session / message / event state;
- **No inbound ports on nodes**: every connection is outbound from the agent;
- See [AGENTS.md](AGENTS.md) for the full engineering constraints.

## Related Documents

| Document | Content |
|---|---|
| [docs/product/overview.md](docs/product/overview.md) | Product positioning and core concepts |
| [docs/product/roadmap.md](docs/product/roadmap.md) | I0–I5 roadmap and exit criteria |
| [docs/product/current-limitations.md](docs/product/current-limitations.md) | Current capability boundary (I1-B) |
| [docs/architecture/overview.md](docs/architecture/overview.md) | Target architecture |
| [docs/architecture/as-built.md](docs/architecture/as-built.md) | As-built baseline |
| [docs/architecture/agent-runtime.md](docs/architecture/agent-runtime.md) | lework agent and OpenCode boundary |
| [docs/operations/control-plane.md](docs/operations/control-plane.md) | Install, startup, browser protocol |
| [docs/operations/mobile.md](docs/operations/mobile.md) | Mobile pages, login, pairing, push, updates |
| [docs/operations/troubleshooting.md](docs/operations/troubleshooting.md) | Troubleshooting |
| [docs/operations/project-structure.md](docs/operations/project-structure.md) | Repository structure index |
| [docs/README.md](docs/README.md) | Documentation rules and index |
| [docs/frontend/overview.md](docs/frontend/overview.md) | Control-plane frontend architecture |
| [lework.ai](https://lework.ai/) | Lework website |

## Contributing

We welcome all forms of contribution — Issues, documentation, code, and usage feedback.

- **File an Issue**: report bugs or suggest features at [GitHub Issues](https://github.com/insmtx/lework/issues);
- **Submit a PR**: Fork this repository → create a feature branch → commit your changes → open a Pull Request. Opening an Issue to discuss the design first is recommended;
- **Development conventions**: before you start, read [AGENTS.md](AGENTS.md) at the repo root (repository structure, engineering and code conventions) and the [Development Guide](#development-guide) above.

## Community & Support

- Usage questions / bug reports: [GitHub Issues](https://github.com/insmtx/lework/issues)
- Feature requests & discussions: same place, please tag them with `feature` / `discussion`
- Official website: [lework.ai](https://lework.ai/)

## License

Lework is licensed under the **[Lework Open Source License](./LICENSE)**: based on Apache License 2.0, with additional commercial-use conditions (the English text is legally binding). For specific cases such as multi-tenant SaaS, the LOGO and copyright information, contact the maintainer for a commercial license — see the LICENSE file for details.
