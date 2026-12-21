#!/usr/bin/env bash
set -euo pipefail

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

# Root control runtime is stdlib-only; pytest is supplied by the existing app env.
# Discover all control tests, including subprocess CLI fixtures, before app suites.
"$repo_root/apps/agent/.venv/bin/python" -m pytest "$repo_root/cli/test" "$repo_root/scripts/tests" -q
"$repo_root/apps/agent/scripts/test.sh"
"$repo_root/apps/tui/scripts/test.sh"
"$repo_root/apps/agent/.venv/bin/python" "$repo_root/apps/webui/scripts/test.py"

cd "$repo_root"
make test-backend test-icarus-mem test-sdk
git diff --check
