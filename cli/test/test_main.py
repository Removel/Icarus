from pathlib import Path
import shutil
import subprocess

ROOT = Path(__file__).resolve().parents[2]


def test_tui_is_a_separate_foreground_client(tmp_path):
    target = tmp_path / 'source'
    shutil.copytree(ROOT / 'cli', target / 'cli', ignore=shutil.ignore_patterns('test'))
    shutil.copy(ROOT / 'icarus', target)
    (target / 'icarus.toml').write_text((ROOT / 'icarus.toml').read_text().replace('8765', '32100'))
    script = target / 'apps/tui/scripts/start.sh'
    script.parent.mkdir(parents=True)
    script.write_text('#!/bin/sh\nprintf "%s\\n" "$PWD" "$TERM" "$WAYLAND_DISPLAY" "$@"\n')
    script.chmod(0o755)
    import os
    env = dict(os.environ, TERM='xterm-256color', WAYLAND_DISPLAY='wayland-0')
    result = subprocess.run([target / 'icarus', 'tui', '--preview'], cwd=tmp_path, env=env, text=True, capture_output=True)
    assert result.returncode == 0
    assert result.stdout.splitlines() == [str(tmp_path), 'xterm-256color', 'wayland-0', '--gateway-url', 'ws://127.0.0.1:32100/rpc', '--preview']


def test_logs_without_service_includes_all_apps(tmp_path, monkeypatch):
    monkeypatch.setenv('HOME', str(tmp_path))
    logs = tmp_path / '.icarus/logs'
    logs.mkdir(parents=True)
    names = ['agent', 'mem', 'webui', 'service-rpc', 'service-api', 'event-rpc', 'event-api']
    for name in names:
        (logs / (name + '.log')).write_text('test-' + name + '\n')
    result = subprocess.run([ROOT / 'icarus', 'logs', '--no-follow'], text=True, capture_output=True)
    assert result.returncode == 0 and all('test-' + name in result.stdout for name in names)


def test_init_from_any_directory_rejects_incomplete_env_before_docker(tmp_path):
    target = tmp_path / 'installation'
    shutil.copytree(ROOT / 'cli', target / 'cli', ignore=shutil.ignore_patterns('test'))
    for name in ('icarus', 'icarus.toml'):
        shutil.copy(ROOT / name, target)
    (target / '.env').write_text('USERNAME=owner\nPASSWORD=do-not-print\n')
    result = subprocess.run([target / 'icarus', 'init'], cwd=tmp_path, text=True, capture_output=True)
    assert result.returncode and 'PASSWORD' in result.stderr
    assert 'do-not-print' not in result.stdout + result.stderr
    assert 'Traceback' not in result.stderr
