# Contributing to Icarus

## Scope and ownership

Keep application dependencies, business settings, migrations and build inputs in `apps/<app>/`.
The single-host distribution is assembled by `make build` (`cli/build.sh`). Use the same
Linux architecture and Python minor version for the build and the server. The archive in
`dist/` contains a blank `.env` template, `icarus.toml`, the launcher, CLI, Go programs,
Agent wheels and protocol package, and the Node server and built assets. Extract into a
new directory, never over an existing `.env`.

The host needs the package's matching Python minor version (3.11+) with venv, Node 22.12+,
Git for knowledge files and Docker Compose v2. Fill `.env`
(login, LLM and external embeddings; use the complete embeddings URL), run `./icarus init`,
then `./icarus start`. `./icarus status` checks service connections. Use `./icarus logs agent`,
`./icarus restart webui`, or `./icarus stop`. The default WebUI is http://127.0.0.1:8080.
Ports, workspace and data directory can be changed in `icarus.toml`; stop before changing
paths. For upgrades preserve `.env`, TOML settings and the entire data directory, including
`secrets.json`; stop, switch releases, run `init` again, and start. This does not import old
separate database volumes. Back those up before any manual migration.

`cli/` uses the Python standard library and owns the single middleware Compose project.
Only middleware runs in Docker. Backend and icarus-mem use separate users and databases
in one PostgreSQL instance. Application processes consume their own environment variables,
not CLI modules. Never commit runtime data, credentials or build artifacts.

## Development and validation

Use `make install-dev` to prepare the private Agent and TUI environments. `make tui`
opens the independent terminal client from a source checkout. `make test-cli` runs CLI
and repository tests. `make typecheck-agent` checks both canonical Python packages;
`make check-package-agent` checks wheel resources in an isolated environment.

Validate the smallest affected test first, then its application suite, then compile and
`git diff --check`. `make test-mem0` and `make test-openkb` run the offline contract gates;
`make test-mem0-full` and `make test-openkb-full` run the complete retained suites and
return their actual exit codes. Optional-provider collection errors are missing
prerequisites, not passing tests. Compare failures by test identity against the same
baseline and environment; do not fix unrelated failures or hide them with skip rules.

The root `make test` first runs `scripts/tests/` with the existing Agent pytest interpreter,
then aggregates Agent/Gateway/TUI, Mem0/OpenKB/rela-mem offline checks and WebUI tests.
`make test-webui` starts and cleans up a dedicated dev server; isolated service tests remain
explicit (`python apps/rela-mem/scripts/ci-integration.py`). No root test environment is installed. CI calls the same service scripts
rather than defining a second list of test files. Real-service/model smoke tests use
isolated data and require explicit execution/cost authorization. Never publish credentials
or use production databases as test fixtures.

CI check layers, change-impact rules and release validation are documented in the
[CI implementation plan](docs/spec/2026-10-29-ci-quality-gates/plan.md) and
[current CI architecture](docs/spec/2026-10-29-ci-quality-gates/arch.md).
The [validation record](docs/spec/2026-10-29-ci-quality-gates/execution.md) distinguishes
local verification from pending Actions runs and repository protection settings.

## Dependencies and builds

OpenKB's private environment uses `uv sync --locked`; update and review `uv.lock` when
its dependency metadata changes. Its Dockerfile currently installs using pip and does
not consume that lock. Mem0 retains `poetry.lock` for provenance, but its current pip
installation does not consume it either. Do not label these Docker builds fully locked.
Other applications keep their existing app-owned requirements declarations.

Build application images from the repository's own Dockerfiles and app contexts. Do
not replace modified vendored source with an upstream distribution, publish images
without authorization, or centralize dependencies in a root requirements/venv.

## Spec-driven development

- Indivisible cross-application requirements: `spec/YYYY-MM-DD-<feature>.md`, containing
  common contracts, responsibilities, dependencies, and links to the owners.
- Application design and plans: `apps/<app>/docs/spec/YYYY-MM-DD-<feature>/`.
- Repository infrastructure design and plans: `docs/spec/YYYY-MM-DD-<feature>/`.

Feature directories contain `arch.md`, `plan.md`, and optional `plan-<purpose>.md`.
Use the first Git date and keep the name stable afterward. Do not create an empty
counterpart just to fill the directory. Templates are in `docs/templates/spec/`.
Architecture documents describe verified source/test behavior; distinguish proposed
changes from implemented behavior and update descriptions when code evolves.

Keep `plan.md` as the feature's current scope, decisions, steps, and status. Add a
`plan-<purpose>.md` only for a distinct plan or acceptance contract that remains useful
to maintain; consolidate superseded rounds instead of adding another current entry.
Validation records retain the source revision, commands, results, and limitations.
Link architecture details to their existing owner instead of copying them into each plan.

Spec directories hold maintained Markdown documents. Keep reusable probes in the owning
application's `scripts/`; write generated measurements, logs, test reports, and local
investigation archives to an ignored application directory (Agent uses `.artifacts/`).
Keep PR drafts and conversation/process transcripts out of specs. Cite reference sources
with their revision or access date and record the adopted decisions rather than retaining
full research copies. Git history preserves superseded documents.

## Skills

`.agents/skills/` contains development-time references and workflows. Root `skills/`
is reserved for Icarus production baseline skills; it does not automatically install
or inject them into the Agent. OpenKB's bundled deck themes/critic remain app-owned
runtime assets. Imported skills do not override this repository's approval, branch,
architecture, or data-protection rules.

## Branches and changes

`feature` is the integration branch. Application branches synchronize from it and merge
back into it. Split changes by logical feature or application layer, keep implementation
and tests together, and separate documentation-only changes when practical. Do not mix
unrelated refactors or experiment artifacts into a feature change.

Create branches, commit, amend, rebase, or push only when explicitly authorized. Run
relevant verification before an authorized commit. Never overwrite other developers'
working changes or stop unknown external services.

## Third-party source

Mem0 and OpenKB are maintained Icarus forks frozen at the recorded upstream import
commits, not untouched copies. Retain LICENSE/copyright notices and document changes in
the owning `MODIFICATIONS.md`; root `THIRD_PARTY_NOTICES.md` indexes source and skill
locations. Freeze means no automatic whole-tree upstream sync, not a ban on reviewed
security fixes. Do not inherit upstream CLA, account-vouching, release credentials,
or trademark endorsement claims.
