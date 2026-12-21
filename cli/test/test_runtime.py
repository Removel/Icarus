from argparse import Namespace
from pathlib import Path
import os
import shutil
import socket
import subprocess
import sys

import pytest

from cli.config import ROOT, load_config


@pytest.fixture
def cfg(tmp_path, monkeypatch):
    monkeypatch.setenv('HOME', str(tmp_path))
    shutil.copy(ROOT / 'icarus.toml', tmp_path)
    cfg = load_config(tmp_path)
    cfg.data.mkdir()
    (cfg.data / 'run').mkdir()
    (cfg.data / 'logs').mkdir()
    return cfg


def test_no_secret_rotation_or_recreating_keys_for_existing_pg(cfg):
    from cli.runtime import prepare_secrets
    keys = prepare_secrets(cfg)
    path = cfg.data / 'secrets.json'
    assert path.stat().st_mode & 0o777 == 0o600
    assert keys == prepare_secrets(cfg)
    assert keys['backend_db'] != keys['memory_db']
    pg = cfg.data / 'data/postgres'
    pg.mkdir(parents=True)
    (pg / 'PG_VERSION').write_text('17')
    path.unlink()
    with pytest.raises(RuntimeError, match='secrets.json'):
        prepare_secrets(cfg)
    assert not path.exists()


def test_repeat_start_and_stop_only_owned_process(cfg):
    from cli.runtime import launch, owned_pid, terminate
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        port = cfg.ports['service-rpc'] = s.getsockname()[1]
        s.listen()
        command = [sys.executable, '-m', 'http.server', str(port), '--bind', '127.0.0.1']
        with pytest.raises(RuntimeError, match=str(port)):
            launch(cfg, 'service-rpc', command, cfg.root, {})
    try:
        launch(cfg, 'service-rpc', command, cfg.root, {})
        first = owned_pid(cfg, 'service-rpc')
        assert first
        launch(cfg, 'service-rpc', command, cfg.root, {})
        assert owned_pid(cfg, 'service-rpc') == first
    finally:
        terminate(cfg, 'service-rpc')
    assert not owned_pid(cfg, 'service-rpc')


def test_launcher_records_process_after_exec(cfg, monkeypatch):
    from cli import runtime
    import time
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        port = cfg.ports['service-rpc'] = sock.getsockname()[1]
    # An exec can briefly leave /proc/cmdline empty. A process that becomes ready
    # with a different argv must be tracked by its final identity.
    cmd = [sys.executable, '-c', 'import os,sys,time; time.sleep(.15); os.execv(sys.executable,sys.argv[1:])',
           sys.executable, '-m', 'http.server', str(port), '--bind', '127.0.0.1']
    real_time = time.monotonic
    monkeypatch.setattr(runtime.time, 'monotonic', lambda: real_time() * 15)
    try:
        runtime.launch(cfg, 'service-rpc', cmd, cfg.root, {})
        assert runtime.owned_pid(cfg, 'service-rpc')
    finally:
        runtime.terminate(cfg, 'service-rpc')


def test_interrupted_start_tracks_child_before_readiness(cfg, monkeypatch):
    from cli import runtime
    seen = []
    def interrupt(cfg, name, *args):
        seen.append(runtime.owned_pid(cfg, name))
        raise KeyboardInterrupt
    monkeypatch.setattr(runtime, 'ready', interrupt)
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        cfg.ports['agent'] = sock.getsockname()[1]
    with pytest.raises(KeyboardInterrupt):
        runtime.launch(cfg, 'agent', [sys.executable, '-c', 'import time;time.sleep(8)'], cfg.root, {})
    assert seen and seen[0] and not runtime.owned_pid(cfg, 'agent')


def test_stale_pid_does_not_signal_an_unrelated_process(cfg):
    from cli.runtime import terminate, owned_pid
    import json
    with subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(60)'], start_new_session=True) as other:
        try:
            (cfg.data / 'run/agent.json').write_text(json.dumps({'pid': other.pid, 'start': 'old'}))
            assert not owned_pid(cfg, 'agent')
            terminate(cfg, 'agent')
            assert other.poll() is None
        finally:
            other.terminate()


def test_status_after_interrupted_init_reports_middleware(cfg, monkeypatch, capsys):
    from cli import runtime
    runtime.prepare_secrets(cfg)

    def compose(config, keys, command, *args, **kwargs):
        assert command == 'ps'
        return 'postgres running healthy\n'

    monkeypatch.setattr(runtime, 'compose', compose)
    assert runtime.run(cfg, Namespace(command='status')) == 1
    output = capsys.readouterr().out
    assert '初始化未完成' in output and './icarus init' in output
    assert 'postgres: running healthy' in output and 'redis: stopped' in output


def test_stop_after_interrupted_init_preserves_credentials(cfg, monkeypatch):
    from cli import runtime
    keys = runtime.prepare_secrets(cfg)
    secrets = cfg.data / 'secrets.json'
    before = secrets.read_bytes()
    calls = []
    monkeypatch.setattr(runtime, 'compose', lambda config, saved, *args: calls.append((config, saved, args)))
    assert runtime.run(cfg, Namespace(command='stop', service='agent')) == 0
    assert not calls
    assert runtime.run(cfg, Namespace(command='stop')) == 0
    assert calls == [(cfg, keys, ('stop',))]
    assert secrets.read_bytes() == before
    assert not (cfg.data / 'run/initialized').exists()


def test_interrupted_init_still_blocks_start_and_restart(cfg):
    from cli.runtime import prepare_secrets, run
    prepare_secrets(cfg)
    for action in ('start', 'restart'):
        with pytest.raises(RuntimeError, match='./icarus init'):
            run(cfg, Namespace(command=action))


def test_changed_ports_do_not_stop_live_process_before_reinit(cfg):
    from cli.runtime import launch, owned_pid, terminate, run
    (cfg.data / 'run/initialized').write_text('{}')
    (cfg.data / 'secrets.json').write_text('{}')
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        port = cfg.ports['service-rpc'] = sock.getsockname()[1]
    try:
        launch(cfg, 'service-rpc', [sys.executable, '-m', 'http.server', str(port), '--bind', '127.0.0.1'], cfg.root, {})
        with pytest.raises(RuntimeError, match='init'):
            run(cfg, Namespace(command='restart', service='backend'))
        assert owned_pid(cfg, 'service-rpc')
    finally:
        terminate(cfg, 'service-rpc')


def test_distribution_compose_has_one_pg_and_private_ports(cfg):
    import yaml
    doc = yaml.safe_load((ROOT / 'cli/compose.yaml').read_text())
    assert set(doc['services']) == {'postgres', 'falkordb', 'redis', 'nats'}
    assert doc['services']['postgres']['image'].startswith('pgvector/pgvector:')
    for service in doc['services'].values():
        assert service['healthcheck']
        assert all(p.startswith('127.0.0.1:') for p in service['ports'])
