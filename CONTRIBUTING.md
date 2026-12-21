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
`git diff --check`. Compare failures by test identity against the same baseline and
environment; do not fix unrelated failures or hide them with skip rules.

The root `make test` runs CLI and repository tests with the Agent pytest interpreter,
then the Agent, TUI, WebUI, Backend, icarus-mem and Go SDK suites. `make test-sdk` checks
both the standalone SDK and the service template against the local SDK. `make test-webui`
starts and cleans up a dedicated dev server. No root test environment is installed. Real-service
and model smoke tests require isolated data and explicit execution/cost authorization.
Never publish credentials or use production databases as test fixtures.

CI check layers and change-impact rules are documented in the
[CI implementation plan](docs/spec/2026-10-29-ci-quality-gates/plan.md) and
[current CI architecture](docs/spec/2026-10-29-ci-quality-gates/arch.md).
The [validation record](docs/spec/2026-10-29-ci-quality-gates/execution.md) distinguishes
local verification from pending Actions runs and repository protection settings.

## Dependencies and builds

Keep dependencies, lock files and development environments in the owning application.
Distribute the applications together with `make build`, not as individual container images.
Reserve Docker Compose for external middleware. Do not create a shared root requirements
file or virtual environment.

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
or inject them into the Agent. Imported skills do not override this repository's
approval, branch, architecture, or data-protection rules.

## Branches and changes

Application branches synchronize from `feature` and merge back into it. Prepare releases on
`feature`, merge directly into `main`, and tag the released commit on `main`. Bring any
release-only changes back to `feature` before starting the next development cycle.

Split changes by logical feature or application layer, keep implementation and tests together,
and separate documentation-only changes when practical. Do not mix unrelated refactors or
experiment artifacts into a feature change.

Create branches, commit, amend, rebase, or push only when explicitly authorized. Run
relevant verification before an authorized commit. Never overwrite other developers'
working changes or stop unknown external services.
