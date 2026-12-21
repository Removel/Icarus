"""Checks for CI wiring whose absence silently drops validation."""

from pathlib import Path
import re

import yaml


ROOT = Path(__file__).resolve().parents[2]
WORKFLOWS = ROOT / ".github/workflows"


def workflow(name):
    return yaml.safe_load((WORKFLOWS / name).read_text(encoding="utf-8"))


def runs(job):
    return "\n".join(step.get("run", "") for step in job["steps"])


def test_only_ci_handles_branch_events_and_no_application_images_are_built():
    for path in WORKFLOWS.glob("*.yml"):
        doc = workflow(path.name)
        events = doc.get("on", doc.get(True))
        assert "schedule" not in events, path.name
        if path.name != "ci.yml":
            assert not {"push", "pull_request"}.intersection(events), path.name
        for job in doc["jobs"].values():
            for step in job.get("steps", []):
                assert not step.get("uses", "").startswith("docker/"), path.name
                assert not re.search(r"\bdocker (?:buildx?\b|push\b)", step.get("run", "")), path.name


def test_unified_gate_runs_without_path_filters_and_waits_for_every_task():
    doc = workflow("ci.yml")
    events = doc.get("on", doc.get(True))
    for event in ("push", "pull_request"):
        assert events[event] == {"branches": ["feature", "dev", "main"]}
    assert "workflow_dispatch" in events
    jobs = doc["jobs"]
    gate = jobs["ci-required"]
    assert gate["if"] == "always()"
    assert set(gate["needs"]) == set(jobs) - {"ci-required"}
    assert "python scripts/ci/check_results.py" in runs(gate)
    for task in ("repository-control", "agent", "tui", "go", "webui"):
        assert jobs[task]["if"] == f"contains(fromJSON(needs.changes.outputs.expected), '{task}')"
    assert "make test-cli" in runs(jobs["repository-control"])
    assert "make test-tui" in runs(jobs["tui"])


def test_go_matrix_runs_selected_make_targets_independently():
    job = workflow("ci.yml")["jobs"]["go"]
    assert job["strategy"]["fail-fast"] is False
    assert job["strategy"]["matrix"]["target"] == "${{ fromJSON(needs.changes.outputs.go_targets) }}"
    assert "make test-${{ matrix.target }}" in runs(job)


def test_agent_uv_cache_is_limited_to_the_runner_that_uses_uv():
    steps = workflow("ci.yml")["jobs"]["agent"]["steps"]
    setup = next(step for step in steps if step.get("uses", "").startswith("astral-sh/setup-uv@"))
    contracts = next(step for step in steps if step.get("run", "").startswith("uv run "))
    assert contracts["if"] == "runner.os == 'Windows'"
    assert setup["with"].get("enable-cache", "auto") == "${{ " + contracts["if"] + " }}"


def test_agent_verifies_wheel_and_keeps_test_selection_in_the_app():
    commands = runs(workflow("ci.yml")["jobs"]["agent"])
    assert "make test-agent" in commands
    assert "make typecheck-agent" in commands
    assert "make check-package-agent" in commands
    assert "apps/agent/scripts/test-contracts.py" in commands
    assert "apps/agent/test/" not in commands


def test_webui_fast_checks_precede_browser_install_and_tests():
    assert workflow("ci.yml")["jobs"]["webui"]["uses"] == "./.github/workflows/webui.yml"
    doc = workflow("webui.yml")
    assert "workflow_call" in doc.get("on", doc.get(True))
    steps = doc["jobs"]["check"]["steps"]
    fast = next(i for i, step in enumerate(steps) if "pnpm lint" in step.get("run", ""))
    browser = next(i for i, step in enumerate(steps) if "playwright install" in step.get("run", ""))
    assert fast < browser
    assert doc["concurrency"]["cancel-in-progress"] is True
    assert steps[fast]["if"] == "matrix.shard == 1"


def test_webui_shards_preserve_all_results_and_gate_complete_coverage():
    jobs = workflow("webui.yml")["jobs"]
    check = jobs["check"]
    assert check["strategy"]["matrix"]["shard"] == [1, 2, 3, 4]
    assert check["strategy"]["fail-fast"] is False
    run = next(step["run"] for step in check["steps"] if step.get("name") == "Run WebUI tests")
    assert "--shard-index=${{ matrix.shard }} --shard-total=4" in run
    assert "--timings-json=test-results/timings.json" in run
    artifact = next(step for step in check["steps"] if step.get("uses", "").startswith("actions/upload-artifact@"))
    assert artifact["if"] == "always()"
    assert artifact["with"]["name"] == "webui-test-results-${{ matrix.shard }}"
    gate = jobs["reports"]
    assert gate["if"] == "always()" and gate["needs"] == "check"
    assert any("check_test_reports.py" in step.get("run", "") for step in gate["steps"])
    assert any(step.get("if") == "needs.check.result != 'success'" and step["run"] == "exit 1"
               for step in gate["steps"])


def test_syntax_checks_use_full_git_history_and_shared_checked_commands():
    job = workflow("ci.yml")["jobs"]["syntax"]
    checkout = next(step for step in job["steps"] if step.get("uses", "").startswith("actions/checkout@"))
    assert checkout["with"]["fetch-depth"] == 0
    assert "scripts/ci/checks.py shell" in runs(job)
    assert "scripts/ci/checks.py diff" in runs(job)


def test_external_actions_are_immutable_and_dependency_updates_target_feature():
    for path in WORKFLOWS.glob("*.yml"):
        doc = workflow(path.name)
        for job in doc["jobs"].values():
            for step in job.get("steps", []):
                if action := step.get("uses"):
                    assert re.fullmatch(r"[\w-]+/[\w-]+@[a-f0-9]{40}", action), (path.name, action)
    config = yaml.safe_load((ROOT / ".github/dependabot.yml").read_text())
    assert config["updates"][0]["target-branch"] == "feature"
