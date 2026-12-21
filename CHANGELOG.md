# Changelog

All notable changes to Icarus are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project uses semantic versioning. The first public source release is `v0.1.0`.

## [0.2.0] - 2026-12-21

Icarus now ships as a single-host Linux package. Conversations can share a topic's memory, and external services can report events or offer tools to the Agent.

### Breaking changes

**Deploy v0.2.0 in a new directory.** The v0.1.0 configuration and storage layout are not compatible with this release.

1. In the v0.1.0 checkout, run `./bin/icarus stop`. Back up your configuration, data directories and database volumes.
2. Extract the new package into an empty directory. Fill in the supplied `.env` and use the new `icarus.toml` to select a separate data directory. Do not copy either configuration file from v0.1.0.
3. Run `./icarus init`, `./icarus start` and `./icarus status`. Initialization does not import data from the old Mem0, OpenKB or rela-mem stores. Keep the backups for migration or rollback.

### Added

- Browse a topic's memory graph in the WebUI, follow relationships, read source documents and edit knowledge with a Markdown preview.
- Register services and devices in the WebUI, monitor their heartbeats and follow reported events from delivery to the Agent's response.
- Discover, search and invoke tools from authorized services within an Agent session. The [Go SDK](sdk/go/service/) and [service template](templates/service-go/usage.md) are available in the source distribution.
- Install without Go or pnpm using the Linux x86-64 package for CPython 3.12. The host needs Python with `venv`, Node.js 22.12+, Git and Docker Compose v2. Provide your own chat model and embedding endpoints.

### Changed

- `icarus-mem` unifies memories, entities, relationships, rules and knowledge. Sessions linked to the same topic can recall shared context.
- Backend handles service registration, access control and event delivery. The WebUI shows execution progress separately from the final answer.
- The CLI runs Backend, `icarus-mem`, Agent and WebUI on the host. Docker Compose runs only PostgreSQL with pgvector, Redis, NATS JetStream and FalkorDB. The TUI remains available from source.

### Removed

- The standalone Gateway, Mem0, OpenKB and rela-mem applications and the old component registry in `icarus.toml`.

### Fixed

- If the first `init` stops after starting PostgreSQL, `./icarus status` reports the incomplete setup and `./icarus stop` can stop the instance's middleware without deleting data or credentials.
- The WebUI now keeps chat scrolling and copy feedback in sync. The TUI stays responsive during streaming and no longer crashes when a selected disclosure header is detached.

## [0.1.0] - 2026-10-19

First public source release. Icarus is a single-user developer preview for local or private-network deployment.

### Added

- **Agent Runtime**
  - Multi-session and multi-task execution with explicit Run states and terminal outcomes.
  - Streaming model output, tool calls, cancellation, failure recovery, usage accounting and local persistence.
  - Model-provider differences isolated behind the model integration layer.

- **Plugin Runtime**
  - Manifest-based plugin discovery with capabilities, tools, events, state scopes and lifecycle.
  - Prompt plugin with stable system-prompt composition, layered sections, token budgets and contributor deadlines.
  - Memory plugin with Mem0-backed automatic recall, explicit tools and history maintenance.
  - Knowledge plugin with OpenKB query, list, read, upload and recompile tools.
  - Relationship plugin with person search, context, remember, forget and relate tools.
  - Skill, MCP, builtin tools and process plugins.
  - Event, Hook, Blackboard and runtime-update infrastructure with explicit ownership boundaries.

- **Interfaces**
  - Textual TUI with session restore, image paste, local queues, cancellation and streaming output.
  - Single-user WebUI for chat, memory and knowledge workbenches, served through a same-origin proxy.
  - Gateway WebSocket RPC shared by TUI and WebUI.
  - Session metadata and conversation history persisted in SQLite; plugin state, assets and traces stored per session.

- **Services**
  - Mem0 long-term memory service with bundled PostgreSQL and dashboard.
  - OpenKB knowledge-base service with configurable knowledge base and model settings.
  - rela-mem standalone person-profile and relationship service backed by PostgreSQL and FalkorDB.
  - Independent PostgreSQL and FalkorDB Compose definitions under `infra/`.

- **Unified operations control plane**
  - Root `icarus.toml` registry for apps and middleware with component kinds, local/remote modes, commands, ports, probes, dependencies and environment bindings.
  - `icarus install/start/stop/status/logs` with dependency ordering, required/optional failure propagation and remote-only probing.
  - `icarus config validate` and `icarus config show` for secret-free, Docker-free configuration inspection.
  - Bounded HTTP/TCP probes and environment injection for Agent and rela-mem connection settings.
  - Safe native process identity checks and Compose operations with preserved data paths.

- **Documentation and validation**
  - Repository README, contribution guide, infrastructure guide and feature design records.
  - Functional tests for the control plane, plugins, application suites and real subprocess/container acceptance.
  - Real acceptance for Gateway/WebUI lifecycle and isolated PostgreSQL/FalkorDB/rela-mem CRUD and restart persistence.

### Changed

- Application and middleware lifecycle is now declared in `icarus.toml` instead of hard-coded root project tables.
- rela-mem runs as an app-only Compose service and uses independent PostgreSQL/FalkorDB middleware.
- Application connection settings can be overridden by control-plane environment variables without rewriting business configuration.
- Root lifecycle control is standard-library only; app dependencies and build files remain application-owned.

### Fixed

- Coordinated process cleanup when a managed leader exits before its descendants.
- Bounded TCP probing including DNS and multi-address attempts.
- Endpoint-only CLI overrides now derive a consistent host/port instead of creating invalid null fields.
- Embedded dependency readiness now checks the effective runtime owner while preserving remote opacity.
- CI references to the moved builtin-tools test and the Windows pytest identifier limit.

### Known limitations

- Single-user deployment: no multi-tenancy, RBAC or public-internet hardening. Gateway has no built-in authentication; WebUI only provides Basic Auth.
- Managed native processes require readable Linux `/proc`; macOS and Windows native process management are not implemented.
- No automatic migration of legacy JSONL session data or database schema migrations.
- The old combined rela-mem Compose deployment must be stopped manually before reusing retained database bind mounts.
- Mem0 PostgreSQL remains bundled; Argus is not registered in the lifecycle.
- No remote deployment, SSH orchestration or image publishing.
- The TUI snapshot suite has 13 pre-existing failing baselines; this release does not claim a fully green TUI test suite.
