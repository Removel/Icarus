"""First run and explicit upgrades only. No network downloads on start."""
import hashlib
import json
import os
import re
import secrets
import shutil
import subprocess
import sys
import tempfile

from .config import BACKEND, base_env, read_env


def write_json(path, value):
    with tempfile.NamedTemporaryFile('w', dir=path.parent, delete=False) as f:
        json.dump(value, f, ensure_ascii=False, indent=2)
    os.replace(f.name, path)


def prepare_secrets(cfg):
    path = cfg.data / 'secrets.json'
    if path.exists():
        return json.loads(path.read_text())
    if (cfg.data / 'data/postgres').exists() or (cfg.data / 'run/initialized').exists():
        raise RuntimeError('已有数据库但缺少 secrets.json，请从备份恢复，未重置任何密码')
    keys = {k: secrets.token_hex(32) for k in ('postgres', 'backend_db', 'memory_db', 'redis', 'falkordb', 'encryption_key')}
    write_json(path, keys)
    return keys


def compose(cfg, keys, *args, sql=None, capture=False):
    # Scope the Compose project by data directory, not the current checkout or release path.
    project = 'icarus-' + hashlib.sha256(os.fsencode(cfg.data)).hexdigest()[:12]
    cmd = ['docker', 'compose', '--env-file', '/dev/null', '-p', project, '-f', cfg.root / 'cli/compose.yaml', *args]
    env = base_env()
    env.update({k: os.environ[k] for k in ('XDG_RUNTIME_DIR', 'DOCKER_CONTEXT', 'DOCKER_CONFIG') if k in os.environ})
    env['DATA_DIR'] = str(cfg.data / 'data')
    for k in ('postgres', 'redis', 'falkordb', 'nats', 'nats-monitor'):
        env[k.upper().replace('-', '_') + '_PORT'] = str(cfg.ports[k])
    for k in ('postgres', 'redis', 'falkordb'):
        env[k.upper() + '_PASSWORD'] = keys[k]
    result = subprocess.run(cmd, input=sql, env=env, text=True, capture_output=capture or sql is not None)
    if result.returncode:
        # A psql error can quote input SQL containing a generated password.
        raise RuntimeError(f'docker compose {args[0]} 失败' + ('，请检查数据库初始化' if sql else ''))
    return result.stdout


def migrate(cfg, keys, app, database, password):
    def psql(db, sql, user='icarus_admin'):
        compose(cfg, keys, 'exec', '-T', 'postgres', 'psql', '-X', '-U', user, '-d', db,
                '-v', 'ON_ERROR_STOP=1', '-f', '-', sql=sql)

    # Names are fixed below; only CLI-generated hex passwords enter this statement.
    if not re.fullmatch('[0-9a-f]{64}', password):
        raise ValueError(f'{database}: secrets.json 格式不正确')
    psql('postgres', f"""
SELECT 'CREATE ROLE {database} LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD ''{password}'''
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname='{database}') \\gexec
SELECT 'CREATE DATABASE {database} OWNER {database}'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname='{database}') \\gexec
REVOKE CONNECT ON DATABASE {database} FROM PUBLIC;
""")
    if database == 'icarus_mem':
        psql(database, 'CREATE EXTENSION IF NOT EXISTS vector;')
    migrations = sorted((cfg.root / 'runtime' / app / 'migrations').glob('*.sql'))
    if not migrations:
        raise RuntimeError(f'{app} 缺少迁移文件')
    sql = 'BEGIN;\nCREATE TABLE IF NOT EXISTS icarus_migrations (version text PRIMARY KEY);\n'
    for path in migrations:
        version = path.stem
        if not re.fullmatch(r'\d+_\w+', version):
            raise ValueError(f'迁移版本不合法: {version}')
        up = path.read_text().split('-- +goose Down')[0]
        sql += f"""SELECT NOT EXISTS (SELECT FROM icarus_migrations WHERE version='{version}') AS apply \\gset
\\if :apply
{up}
INSERT INTO icarus_migrations VALUES ('{version}');
\\endif
"""
    psql(database, sql + 'COMMIT;\n', database)


def bootstrap(cfg, keys):
    work = cfg.data / 'run'
    subprocess.run([cfg.root / 'runtime/backend/bootstrap'], cwd=work,
                   env=cfg.environment('bootstrap', keys), check=True)
    # The backend writes newly issued keys once. Keep staging until the atomic save succeeds.
    for name in ('webui', 'agent', 'mem'):
        staged = work / '.bootstrap' / name / '.env'
        if staged.exists():
            keys[name] = {k.lower(): v for k, v in read_env(staged).items()}
        if not all(keys.get(name, {}).get(k) for k in ('user_key', 'service_key')):
            raise RuntimeError(f'{name} 已注册但本地凭据缺失，请恢复 secrets.json')
    write_json(cfg.data / 'secrets.json', keys)
    for name in ('webui', 'agent', 'mem'):
        (work / '.bootstrap' / name / '.env').unlink(missing_ok=True)


def prepare_agent(cfg):
    app = cfg.root / 'runtime/agent'
    wheelhouse = app / 'wheels'
    env = cfg.data / 'agent-venv'
    python = env / 'bin/python'
    wheels = sorted(wheelhouse.glob('*.whl'))
    if not wheels:
        raise RuntimeError('缺少 Agent wheels，请检查分发包')
    # The product wheel can change without a version change in a development build.
    digest = hashlib.sha256(sys.implementation.cache_tag.encode())
    for wheel in wheels:
        digest.update(wheel.name.encode())
        if wheel.name.startswith('icarus_agent-'):
            digest.update(wheel.read_bytes())
    stamp = env / '.installed'
    if not python.exists() or not stamp.exists() or stamp.read_text() != digest.hexdigest():
        subprocess.run([sys.executable, '-m', 'venv', env], check=True)
        subprocess.run([python, '-m', 'pip', 'install', '--no-index', '--no-input', '--quiet',
                        '--find-links', wheelhouse, '--force-reinstall', 'icarus-agent'], check=True)
        subprocess.run([python, '-c', 'import agent_app.transport.main'], cwd=app, env=base_env(), check=True)
        stamp.write_text(digest.hexdigest())
    path = cfg.data / 'config/agent-settings.json'
    settings = json.loads((path if path.exists() else app / 'settings.json').read_text())
    model = cfg.env['LLM_MODEL']
    if settings.get('deployment_model') != model:
        for item in settings['model_settings']:
            if not path.exists() or item['model_name'] == settings.get('deployment_model'):
                item['model_name'] = model
        settings['deployment_model'] = model
        write_json(path, settings)


def init(cfg):
    if not shutil.which('node') or not shutil.which('docker'):
        raise RuntimeError('需要 Node.js 22.12+ 和 Docker Compose v2')
    subprocess.run(['docker', 'compose', 'version'], check=True)
    app = cfg.root / 'runtime'
    if not app.exists() and (cfg.root / 'cli/build.sh').is_file():
        subprocess.run(['bash', cfg.root / 'cli/build.sh', '--runtime'], check=True)
    for path in [*(app / 'backend' / n for n in (*BACKEND, 'bootstrap')), app / 'memory/icarus-mem',
                 app / 'webui/apps/shell/dist/index.html', app / 'webui/server/index.mjs']:
        if not path.is_file():
            raise RuntimeError(f'缺少 {path}，请检查分发包或执行 make build')
    for path in (cfg.workspace, cfg.data / 'config', cfg.data / 'logs', cfg.data / 'run'):
        path.mkdir(parents=True, exist_ok=True)
    keys = prepare_secrets(cfg)
    print('准备 Agent 和本机中间件…', flush=True)
    prepare_agent(cfg)
    compose(cfg, keys, 'pull', '--policy', 'missing')
    compose(cfg, keys, 'up', '-d', '--wait', '--pull', 'never', 'postgres')
    print('初始化独立数据库并应用增量迁移…', flush=True)
    migrate(cfg, keys, 'backend', 'icarus_backend', keys['backend_db'])
    migrate(cfg, keys, 'memory', 'icarus_mem', keys['memory_db'])
    bootstrap(cfg, keys)
    write_json(cfg.data / 'run/initialized', cfg.ports)
    print('初始化完成。执行 ./icarus start')
