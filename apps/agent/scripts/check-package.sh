#!/usr/bin/env bash
set -euo pipefail

app_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
python_bin="$app_dir/.venv/bin/python"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# As in cli/build.sh, exclude stale build/lib files from previous installations.
mkdir -p "$work/agent/src"
cp "$app_dir"/{pyproject.toml,requirements.txt} "$work/agent/"
cp -R "$app_dir"/src/{agent_app,icarus} "$work/agent/src/"
"$python_bin" -m build --wheel --outdir "$work/dist" "$work/agent"
"$python_bin" - "$work/dist" <<'PY'
from pathlib import Path
import sys
from zipfile import ZipFile

wheel = next(Path(sys.argv[1]).glob('*.whl'))
with ZipFile(wheel) as archive:
    names = archive.namelist()
    manifests = [name for name in names if name.startswith('agent_app/plugins/') and name.endswith('/manifest.json')]
    assert len(manifests) == 14, manifests
    assert 'agent_app/plugins/remote_tools/manifest.json' in manifests
    assert 'agent_app/plugins/icarus_mem/manifest.json' in manifests
    retired = ('memory', 'knowledge', 'relationship')
    assert not any(name.startswith(f'agent_app/plugins/{plugin}/') for plugin in retired for name in names)
    assert 'agent_app/resources/default_settings.json' in names
    assert 'agent_app/resources/personas/default/persona.md' in names
    assert not any('.env' in Path(name).parts for name in names)
    assert not any(name.startswith(('apps/', 'test/')) for name in names)
print('Wheel resources verified')
PY
"$python_bin" -m venv "$work/venv"
"$work/venv/bin/python" -m pip install "$work"/dist/*.whl
(cd "$work" && "$work/venv/bin/python" -I - <<'PY'
from importlib.resources import files
import icarus
from agent_app.application import AgentRuntime
from icarus.runtime.discovery import PluginManifestDiscovery

assert files('agent_app.resources').joinpath('default_settings.json').is_file()
assert '## soul' in files('agent_app.resources').joinpath('personas/default/persona.md').read_text()
plugins = PluginManifestDiscovery(builtin_package='agent_app.plugins').discover().plugins
assert len(plugins) == 14 and {'icarus-mem', 'remote-tools'} <= {p.manifest.plugin_id for p in plugins}
assert AgentRuntime is not None
print('Installed wheel imports and discovery verified')
PY
)
