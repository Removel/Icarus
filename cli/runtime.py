"""Manage only the local release's processes. Never kill a process by port."""
import fcntl
from http.client import HTTPConnection, HTTPException
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import time

from .config import APPS, BACKEND
from .init import compose, init, prepare_secrets, write_json


def identity(pid):
    proc = Path('/proc') / str(pid)
    try:
        stat = (proc / 'stat').read_text().rsplit(')', 1)[1].split()
        if stat[0] == 'Z' or int(stat[2]) != pid:
            return None
        return {'pid': pid, 'start': stat[19], 'boot': Path('/proc/sys/kernel/random/boot_id').read_text().strip(),
                'cwd': os.readlink(proc / 'cwd'), 'argv': os.fsdecode((proc / 'cmdline').read_bytes())}
    except (OSError, IndexError):
        return None


def record(cfg, name):
    return cfg.data / 'run' / (name + '.json')


def owned_pid(cfg, name):
    path = record(cfg, name)
    if path.exists():
        saved = json.loads(path.read_text())
        pid = saved['pid']
        if type(pid) is int and pid > 1 and (current := identity(pid)):
            if saved.get('starting'):
                return pid if all(current[k] == saved.get(k) for k in ('start', 'boot', 'cwd')) else None
            if current == saved:
                return pid
    return None


def terminate(cfg, name):
    pid = owned_pid(cfg, name)
    if not pid:
        return
    print(f'{name}: 正在停止 {pid}', flush=True)
    os.killpg(pid, signal.SIGTERM)
    deadline = time.monotonic() + 20
    while owned_pid(cfg, name) == pid:
        if time.monotonic() >= deadline:
            raise RuntimeError(f'{name}: 等待退出超时，未强制终止')
        time.sleep(.1)
    record(cfg, name).unlink(missing_ok=True)


def listening(port):
    try:
        with socket.create_connection(('127.0.0.1', port), timeout=.5):
            return True
    except OSError:
        return False


def owns_listener(pid, port):
    proc = Path('/proc') / str(pid)
    try:
        sockets = set()
        for fd in (proc / 'fd').iterdir():
            try:
                sockets.add(os.readlink(fd))
            except FileNotFoundError:
                continue
        for table in ('tcp', 'tcp6'):
            for line in (proc / 'net' / table).read_text().splitlines()[1:]:
                fields = line.split()
                if fields[3] == '0A' and fields[1].endswith(f':{port:04X}') and f'socket:[{fields[9]}]' in sockets:
                    return True
    except OSError:
        pass
    return False


def ready(cfg, name, pid=None):
    port = cfg.ports[name]
    pid = pid or owned_pid(cfg, name)
    if not pid or not owns_listener(pid, port):
        return False
    if name.endswith('-rpc') or name == 'mem':
        return listening(port)
    conn = HTTPConnection('127.0.0.1', port, timeout=1)
    try:
        conn.request('GET', '/healthz' if name in BACKEND else '/health')
        return conn.getresponse().status == 200
    except (OSError, HTTPException):
        return False
    finally:
        conn.close()


def launch(cfg, name, argv, cwd, env):
    port = cfg.ports[name]
    if pid := owned_pid(cfg, name):
        if not ready(cfg, name):
            raise RuntimeError(f'{name}: 进程 {pid} 未就绪，请查看日志')
        print(f'{name}: 复用 {pid} :{port}')
        return
    if listening(port):
        raise RuntimeError(f'{name}: 端口 {port} 被其他程序占用，请检查 icarus.toml')
    log = cfg.data / 'logs' / (name + '.log')
    with log.open('ab') as output:
        child = subprocess.Popen(argv, cwd=cwd, env=env, start_new_session=True, stdin=subprocess.DEVNULL,
                                 stdout=output, stderr=subprocess.STDOUT)
    try:
        provisional = identity(child.pid)
        if not provisional:
            raise RuntimeError(f'{name} 启动失败，请检查 {log}')
        write_json(record(cfg, name), dict(provisional, starting=True))
        deadline = time.monotonic() + 45
        while child.poll() is None and time.monotonic() < deadline:
            if ready(cfg, name, child.pid) and child.poll() is None:
                # /proc/cmdline may be empty during exec; record the final executable only.
                saved = identity(child.pid)
                if saved and saved['argv']:
                    write_json(record(cfg, name), saved)
                    print(f'{name}: 就绪 {child.pid} :{port}', flush=True)
                    return
            time.sleep(.15)
        raise RuntimeError(f'{name} 未就绪，请检查 {log}')
    except BaseException:
        if child.poll() is None:
            os.killpg(child.pid, signal.SIGTERM)
            child.wait(timeout=20)
        record(cfg, name).unlink(missing_ok=True)
        raise


def command(cfg, name):
    root = cfg.root / 'runtime'
    if name in BACKEND:
        return [root / 'backend' / name, '-f', f'etc/{name}.yaml'], root / 'backend'
    if name == 'agent':
        return [cfg.data / 'agent-venv/bin/python', '-m', 'agent_app.transport.main',
                '--host', '127.0.0.1', '--port', str(cfg.ports[name])], root / 'agent'
    if name == 'mem':
        return [root / 'memory/icarus-mem'], root / 'memory'
    return ['node', 'server/index.mjs'], root / 'webui'


def check_services(cfg, keys):
    # Check authenticated reads through Service Manage, not just listening sockets.
    return subprocess.run(['node', 'server/check-services.mjs'], cwd=cfg.root / 'runtime/webui',
                          env=cfg.environment('webui', keys)).returncode


def start(cfg, keys, names):
    compose(cfg, keys, 'up', '-d', '--wait', '--pull', 'never', '--no-build')
    for name in names:
        argv, cwd = command(cfg, name)
        launch(cfg, name, argv, cwd, cfg.environment(name, keys))
    if names == APPS and check_services(cfg, keys):
        raise RuntimeError('服务已启动，但业务检查未通过。请检查日志后执行 ./icarus status')
    if 'webui' in names:
        print(f'WebUI: {cfg.origin}')


def status(cfg, keys, names, *, initialized):
    if not initialized:
        print('初始化未完成，请重新执行 ./icarus init')
    healthy = initialized
    if names == APPS:
        middleware = ('postgres', 'redis', 'nats', 'falkordb')
        rows = compose(cfg, keys, 'ps', '--format', '{{.Service}} {{.State}} {{.Health}}', capture=True)
        if not initialized:
            states = dict(line.split(maxsplit=1) for line in rows.splitlines() if line.strip())
            for name in middleware:
                print(f'{name}: {states.get(name, "stopped")}')
            return 1
        print(rows.strip() or '中间件未运行')
        healthy = len([line for line in rows.splitlines() if line.endswith('running healthy')]) == len(middleware)
    for name in names:
        pid = owned_pid(cfg, name)
        ok = pid and ready(cfg, name)
        print(f'{name}: {"ready" if ok else "unhealthy" if pid else "stopped"} {pid or "-"} :{cfg.ports[name]}', flush=True)
        healthy = healthy and ok
    if not healthy:
        return 1
    return check_services(cfg, keys) if names == APPS else 0


def run(cfg, args):
    action = args.command
    group = getattr(args, 'service', None)
    names = BACKEND if group == 'backend' else (group,) if group else APPS
    if action == 'logs':
        logs = [cfg.data / 'logs' / (name + '.log') for name in names]
        return subprocess.call(['tail', '-n', '100', *([] if args.no_follow else ['-F']), '--', *logs])
    if action == 'init':
        cfg.data.mkdir(parents=True, exist_ok=True)
    elif not cfg.data.is_dir():
        raise RuntimeError('请先执行 ./icarus init')
    with (cfg.data / '.cli.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if action == 'init':
            if any(owned_pid(cfg, n) for n in APPS):
                raise RuntimeError('升级或重新初始化前请先执行 ./icarus stop')
            return init(cfg)
        marker = cfg.data / 'run/initialized'
        initialized = marker.exists()
        if action in ('start', 'restart') and not initialized:
            raise RuntimeError('请先执行 ./icarus init')
        secrets = cfg.data / 'secrets.json'
        if not secrets.exists():
            if initialized or (cfg.data / 'data/postgres').exists():
                raise RuntimeError('缺少 secrets.json，请从备份恢复')
            raise RuntimeError('初始化未完成，请重新执行 ./icarus init')
        keys = json.loads(secrets.read_text())
        if action == 'status':
            return status(cfg, keys, names, initialized=initialized)
        if action in ('start', 'restart'):
            if json.loads(marker.read_text()) != cfg.ports:
                raise RuntimeError('端口配置有变化，先停止服务并重新执行 ./icarus init')
            if not (cfg.data / 'data/postgres').is_dir():
                raise RuntimeError('数据目录缺少 PostgreSQL，未创建空数据库')
        if action in ('stop', 'restart'):
            for name in reversed(names):
                terminate(cfg, name)
            if not group and action == 'stop':
                compose(cfg, keys, 'stop')
        if action in ('start', 'restart'):
            # Explicit start includes the fixed prerequisites. Restart never stops other groups.
            if action == 'start':
                names = APPS[:APPS.index(names[-1]) + 1]
            start(cfg, keys, names)
    return 0
