from pathlib import Path
import subprocess

import pytest


ROOT = Path(__file__).resolve().parents[2]


def git(*args):
    return subprocess.run(
        ["git", *args], cwd=ROOT, capture_output=True, text=True, check=True
    ).stdout


@pytest.mark.parametrize("app", ["agent", "webui"])
def test_make_log_shortcut_uses_registered_lifecycle(tmp_path, app):
    import json
    import os
    import shutil
    shutil.copy2(ROOT / "Makefile", tmp_path / "Makefile")
    binary = tmp_path / "icarus"
    log = tmp_path / "arguments.json"
    binary.write_text("#!/usr/bin/env python3\nimport json, os, sys\nfrom pathlib import Path\n"
                      "Path(os.environ['CALL_LOG']).write_text(json.dumps(sys.argv[1:]))\n")
    binary.chmod(0o755)
    result = subprocess.run(["make", "-C", str(tmp_path), f"{app}-logs"],
                            env={**os.environ, "CALL_LOG": str(log)}, capture_output=True, text=True)
    assert result.returncode == 0, result.stderr
    assert json.loads(log.read_text()) == ["logs", app]


def test_snapshot_checkout_uses_lf_without_removing_trailing_space():
    attributes = git(
        "check-attr", "eol", "whitespace", "--",
        "apps/tui/test/__snapshots__/probe.svg",
    )
    assert "eol: lf" in attributes
    assert "whitespace: -trailing-space" in attributes


@pytest.mark.parametrize("extension", ["png", "webp", "jpg", "pdf", "woff2"])
def test_binary_assets_are_not_normalized_as_text(extension):
    attributes = git("check-attr", "text", "diff", "--", f"probe.{extension}")
    assert "text: unset" in attributes
    assert "diff: unset" in attributes


def test_generated_assets_and_test_caches_stay_untracked():
    paths = ["apps/agent/.pytest_cache/probe", "apps/tui/node_modules/probe.js"]
    assert set(git("check-ignore", "--no-index", *paths).splitlines()) == set(paths)


def test_nested_service_data_remains_private_after_app_ignore_consolidation():
    paths = [
        "apps/openkb/custom-kb/raw/private.pdf",
        "apps/openkb/custom-kb/wiki/summary.md",
        "apps/openkb/custom-kb/.openkb/config.yaml",
        "apps/openkb/custom-kb/output/private.html",
        "apps/openkb/custom-kb/kbs/private.md",
        "apps/mem0/custom/qdrant_storage/private.bin",
        "apps/mem0/custom/test-db/private.bin",
        "apps/mem0/custom/history.db",
    ]
    ignored = git("check-ignore", "--no-index", *paths).splitlines()
    assert set(ignored) == set(paths)


def test_service_workflow_covers_root_control_and_runs_the_app_entrypoints():
    import yaml

    doc = yaml.safe_load((ROOT / ".github/workflows/apps.yml").read_text())
    assert doc["permissions"] == {"contents": "read"}
    events = doc.get("on", doc.get(True))
    ci = yaml.safe_load((ROOT / ".github/workflows/ci.yml").read_text())
    assert ci["jobs"]["repository-control"]["uses"] == "./.github/workflows/control.yml"
    assert ci["jobs"]["services"]["with"]["skip_control"] is True
    job = doc["jobs"]["contracts"]
    assert events["workflow_call"]["inputs"]["apps"]["default"] == '["backend","icarus-mem"]'
    assert "fromJSON" in job["strategy"]["matrix"]["app"]
    runs = "\n".join(step.get("run", "") for step in job["steps"])
    assert "make test-${{ matrix.app }}" in runs
    assert "go" in runs
    assert "continue-on-error" not in job


def test_image_workflow_builds_app_owned_inputs_without_publishing():
    import json
    import yaml

    doc = yaml.safe_load((ROOT / ".github/workflows/images.yml").read_text())
    assert doc["permissions"] == {"contents": "read"}
    job = doc["jobs"]["build"]
    events = doc.get("on", doc.get(True))
    apps = json.loads(events["workflow_call"]["inputs"]["apps"]["default"])
    assert set(apps) == {"webui"}
    assert "fromJSON" in job["strategy"]["matrix"]["app"]
    for app in apps:
        assert (ROOT / "apps" / app).is_dir()
    build_steps = [step for step in job["steps"]
                   if step.get("uses", "").startswith("docker/build-push-action@")]
    assert build_steps
    assert build_steps[0]["with"]["push"] is False
    assert all("docker push" not in str(step) for step in job["steps"])


def test_new_workflows_never_run_fork_code_with_write_permissions():
    import yaml

    for file in (ROOT / ".github/workflows").glob("*.yml"):
        doc = yaml.safe_load(file.read_text())
        events = doc.get("on", doc.get(True))
        assert "pull_request_target" not in events, file.name
        pull_request_triggered = (
            "pull_request" in events or "workflow_call" in events
            if isinstance(events, (dict, list, tuple, str))
            else False
        )
        assert doc["permissions"] == {"contents": "read"}, file.name
        for job in doc["jobs"].values():
            assert "continue-on-error" not in job
            if pull_request_triggered:
                assert "secrets." not in str(job)
            if "uses" in job:
                assert job["uses"].startswith("./.github/workflows/"), file.name
                assert not job.get("secrets"), file.name
            for step in job.get("steps", []):
                if step.get("uses", "").startswith("actions/checkout@"):
                    assert step["with"]["persist-credentials"] is False
