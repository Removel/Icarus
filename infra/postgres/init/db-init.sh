#!/usr/bin/env bash
# PostgreSQL entrypoint runs this only when initializing an empty cluster.
set -euo pipefail

create_database() {
  local role=$1 database=$2 password=$3
  if [ -z "$password" ]; then
    printf 'Missing password for database %s\n' "$database" >&2
    return 1
  fi
  psql -X -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname postgres \
    --set=role="$role" --set=database="$database" --set=password="$password" <<'SQL'
SELECT format('CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD %L', :'role', :'password')
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = :'role') \gexec
SELECT format('CREATE DATABASE %I OWNER %I', :'database', :'role')
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = :'database') \gexec
SQL
}

create_database icarus_mem icarus_mem "${ICARUS_MEM_POSTGRES_PASSWORD:?Set ICARUS_MEM_POSTGRES_PASSWORD}"
psql -X -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname icarus_mem \
  -c 'CREATE EXTENSION IF NOT EXISTS vector'
