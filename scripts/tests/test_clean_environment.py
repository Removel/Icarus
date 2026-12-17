"""The checked-in topology provides shared databases without machine overrides."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

import pytest
import yaml

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "icarus"))
from compose_runtime import ComposeRuntime
from configuration import load_configuration
from graph import required_closure
from injection import build_child_environment

ROOT = Path(__file__).resolve().parents[2]


def clean_registry(tmp_path, overrides=None):
    shutil.copy2(ROOT / "icarus.toml", tmp_path / "icarus.toml")
    return load_configuration(tmp_path, overrides=overrides)


def test_chat_stack_uses_agent_without_legacy_compose_apps(tmp_path):
    registry = clean_registry(tmp_path)
    assert list(required_closure(registry, ["tui"])) == ["agent", "tui"]
    assert registry.data_dir == "~/.icarus"
    assert registry.get("postgres").data_dir == "services/postgres"
    assert registry.get("falkordb").data_dir == "services/falkordb"
    assert registry.get("tui").endpoint_args["--gateway-url"] == "agent"


def test_compose_network_follows_declared_topology(tmp_path):
    shutil.copytree(ROOT / "infra", tmp_path / "infra")
    registry = clean_registry(tmp_path, {"postgres": {"network": "isolated-test"}})
    runtime = ComposeRuntime(tmp_path, tmp_path / "data", {}, registry)
    assert runtime._environment(registry.get("postgres"))["ICARUS_NETWORK"] == "isolated-test"


def run_initializer(tmp_path, *, fail_database=None):
    tools = tmp_path / "tools"
    tools.mkdir()
    psql = tools / "psql"
    psql.write_text(
        "#!/usr/bin/env python3\nimport json, os, sys\nfrom pathlib import Path\n"
        "args = sys.argv[1:]\n"
        "with Path(os.environ['SQL_LOG']).open('a') as log:\n"
        " log.write(json.dumps({'args': args, 'sql': sys.stdin.read()}) + '\\n')\n"
        "if os.environ.get('FAIL_DATABASE') and args[args.index('--dbname') + 1] == os.environ['FAIL_DATABASE']:\n"
        " sys.exit(1)\n"
    )
    psql.chmod(0o755)
    log = tmp_path / "sql.jsonl"
    environment = {
        "PATH": str(tools) + os.pathsep + os.environ["PATH"], "SQL_LOG": str(log),
        "POSTGRES_USER": "icarus_admin", "ICARUS_MEM_POSTGRES_PASSWORD": "p@ss:'/?#word",
    }
    if fail_database:
        environment["FAIL_DATABASE"] = fail_database
    result = subprocess.run(["bash", str(ROOT / "infra/postgres/init/db-init.sh")],
                            env=environment, input="", capture_output=True, text=True)
    calls = [json.loads(line) for line in log.read_text().splitlines()] if log.exists() else []
    return result, calls


def test_empty_cluster_initialization_provisions_only_current_applications(tmp_path):
    result, calls = run_initializer(tmp_path)
    assert result.returncode == 0, result.stderr
    creations = [call for call in calls if any(arg.startswith("--set=role=") for arg in call["args"])]
    assert len(creations) == 1
    assert "--set=role=icarus_mem" in creations[0]["args"]
    assert "--set=database=icarus_mem" in creations[0]["args"]
    assert "--set=password=p@ss:'/?#word" in creations[0]["args"]
    for call in creations:
        assert "NOSUPERUSER NOCREATEDB NOCREATEROLE" in call["sql"]
        assert "PASSWORD %L" in call["sql"]
    for database in ("icarus_mem",):
        assert any(call["args"][call["args"].index("--dbname") + 1] == database
                   and "CREATE EXTENSION IF NOT EXISTS vector" in call["args"] for call in calls)
    assert "rela_mem" not in json.dumps(calls)
    assert "argus" not in json.dumps(calls)
    assert "p@ss" not in result.stdout + result.stderr


def test_empty_cluster_initialization_stops_on_database_failure(tmp_path):
    result, calls = run_initializer(tmp_path, fail_database="icarus_mem")
    assert result.returncode != 0
    assert len(calls) == 2
    assert calls[-1]["args"][calls[-1]["args"].index("--dbname") + 1] == "icarus_mem"
    assert not any("CREATE SCHEMA IF NOT EXISTS rela_mem AUTHORIZATION rela_mem" in call["args"]
                   for call in calls)
