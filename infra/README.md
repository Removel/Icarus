# Shared middleware

The repository owns PostgreSQL/pgvector and FalkorDB here. App source and app-only
Compose files stay under `apps/`. `icarus.toml` declares the complete local dependency
graph. The memory service uses its own PostgreSQL database and account. There are no generated Compose files under a data directory.

## Configuration

- `icarus.toml`: public runtime metadata, ports, dependencies and nonsecret exports.
- Ignored `icarus.local.toml`: machine-specific overrides; tables merge recursively.
- Ignored `.env`: credentials only. Copy `.example.env` and fill required secrets.
- `[runtime].data_dir` defaults to `~/.icarus`. Explicit process `ICARUS_DATA_DIR`
  remains available for isolated tests/one-off invocations. The control plane exports
  the resolved path to apps.
- `[runtime.env]` carries nonsecret process-wide settings, such as proxy exclusions.
- App business settings remain in their owning application's settings file.

```bash
./bin/icarus config validate
./bin/icarus config show postgres
./bin/icarus install postgres
./bin/icarus start postgres
./bin/icarus status
./bin/icarus logs postgres --no-follow
./bin/icarus stop postgres
```

Configuration diagnostics do not start Docker or read secret values. `--config PATH`
selects another base and sibling `<stem>.local.toml`; operational relative paths remain
repository-relative. `ICARUS_ENV_FILE` selects a replacement dotenv for the control plane.

## Databases and permissions

The shared image is `pgvector/pgvector:pg17`; FalkorDB is `falkordb/falkordb:v4.22.1`.
Their loopback host ports are `15432` and `16379`. Image tags are not immutable digests.

| Database | Login role | Credential |
| --- | --- | --- |
| `icarus_mem` | `icarus_mem` | `ICARUS_MEM_POSTGRES_PASSWORD` |

`icarus_admin` uses `ICARUS_POSTGRES_PASSWORD`. Empty clusters get the `icarus_mem`
role, database and vector extension; apply `apps/icarus-mem/migrations/0001_init.sql`
separately. Use `ICARUS_MEM_FALKORDB_PASSWORD` for FalkorDB. Existing databases and
passwords are not changed by this bootstrap.

Root TCP probes do not certify authenticated SQL access; app readiness and acceptance
checks must validate credentials and schema access. External databases must be provisioned
beforehand; set `components.postgres.mode = "remote"` and reachable host/port in local TOML.
Never expose a private database by changing a loopback bind without reviewing security.

## Networks, images and data

The lifecycle creates the shared external `icarus` network. Container consumers get
`postgres:5432` / `falkordb:6379` only on the same declared shared network; native
consumers use host addresses. Compose's `ICARUS_NETWORK` is derived from that declaration.

Persistent database directories are `$ICARUS_DATA_DIR/services/postgres` and
`$ICARUS_DATA_DIR/services/falkordb`. Stop/down does not delete data.
Do not mount one database directory from two containers concurrently. Older data paths
are not automatically migrated or removed.

Explicit stop affects the named runtime; `icarus stop` reverses the default required
closure and deduplicates owners. Remote/external resources are not taken over. Native
process identity and termination use Linux `/proc`.
