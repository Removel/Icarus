"""Deployment inputs. Only selected variables cross each process boundary."""
from dataclasses import dataclass
from pathlib import Path
import os
import re
import tomllib
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[1]
BACKEND = ('service-rpc', 'service-api', 'event-rpc', 'event-api')
APPS = (*BACKEND, 'mem', 'agent', 'webui')


def read_env(path):
    values = {}
    if not path.exists():
        return values
    for i, line in enumerate(path.read_text(encoding='utf8').splitlines(), 1):
        line = line.strip()
        if not line or line.startswith('#'):
            continue
        name, eq, value = line.removeprefix('export ').partition('=')
        name, value = name.strip(), value.strip()
        if not eq or not name.isidentifier():
            raise ValueError(f'.env 第 {i} 行格式错误')
        if value.startswith(('"', "'")):
            match = re.fullmatch(r'''(['"])(.*)\1\s*(?:#.*)?''', value)
            if not match:
                raise ValueError(f'.env 第 {i} 行引号不匹配')
            value = match[2]
        else:
            value = re.split(r'\s+#', value, 1)[0].rstrip()
        values[name] = value
    return values


def base_env():
    return {k: os.environ[k] for k in ('HOME', 'PATH', 'LANG', 'LC_ALL', 'TZ', 'TMPDIR', 'USER') if k in os.environ}


@dataclass
class Config:
    root: Path
    data: Path
    workspace: Path
    ports: dict
    env: dict
    host: str
    origin: str

    def validate(self):
        e = self.env
        required = ('USERNAME', 'PASSWORD', 'LLM_PROTOCOL', 'LLM_BASE_URL', 'LLM_MODEL', 'LLM_API_KEY',
                    'EMBEDDING_URL', 'EMBEDDING_MODEL')
        missing = [k for k in required if not e.get(k, '').strip()]
        if len(e.get('PASSWORD', '')) < 16 or len(e.get('USERNAME', '')) > 64:
            raise ValueError('请填写 .env：PASSWORD 至少 16 个字符，USERNAME 最多 64 个字符')
        if missing:
            raise ValueError('请填写 .env：' + ', '.join(missing))
        if e['LLM_PROTOCOL'] not in ('openai', 'anthropic'):
            raise ValueError('LLM_PROTOCOL 应为 openai 或 anthropic')
        for k in ('LLM_BASE_URL', 'EMBEDDING_URL'):
            url = urlsplit(e[k])
            if url.scheme not in ('http', 'https') or not url.hostname or url.username is not None:
                raise ValueError(f'请检查 .env 的 {k}')

    def url(self, name):
        return f'http://127.0.0.1:{self.ports[name]}'

    def dsn(self, database):
        return f'host=127.0.0.1 port={self.ports["postgres"]} dbname={database} user={database} sslmode=disable connect_timeout=5'

    def environment(self, name, keys):
        env = base_env()
        e, p = self.env, self.ports
        if name in BACKEND or name == 'bootstrap':
            env.update({k.upper().replace('-', '_') + '_PORT': str(v) for k, v in p.items()})
            if name.endswith('-rpc') or name == 'bootstrap':
                env.update(ICARUS_BACKEND_DSN=self.dsn('icarus_backend'),
                           ICARUS_BACKEND_POSTGRES_PASSWORD=keys['backend_db'])
            if name in ('service-rpc', 'bootstrap'):
                env['ICARUS_BACKEND_AGENT_KEY_ENCRYPTION_KEY'] = keys['encryption_key']
            if name == 'service-rpc':
                env['ICARUS_BACKEND_REDIS_PASSWORD'] = keys['redis']
            if name == 'bootstrap':
                env.update(ICARUS_BACKEND_AGENT_URL=self.url('agent'), ICARUS_BACKEND_MEM_URL=self.url('mem'))
            return env
        if name == 'webui':
            env.update(ICARUS_WEBUI_HOST=self.host, ICARUS_WEBUI_PORT=str(p[name]), ICARUS_WEBUI_ORIGIN=self.origin,
                       ICARUS_LOCAL_LOGIN_USERNAME=e['USERNAME'], ICARUS_LOCAL_LOGIN_PASSWORD=e['PASSWORD'],
                       ICARUS_SERVICE_USER_KEY=keys[name]['user_key'], ICARUS_AGENT_WORKSPACE=str(self.workspace),
                       ICARUS_SERVICE_MANAGER_ENDPOINT=self.url('service-api'), ICARUS_EVENT_ENDPOINT=self.url('event-api'),
                       ICARUS_AGENT_TARGET='agent', ICARUS_MEMORY_TARGET='mem', ICARUS_MEMORY_WRITE='1',
                       ICARUS_MEMORY_KNOWLEDGE_WRITE='1')
        elif name == 'agent':
            env.update(ICARUS_ENVIRONMENT_READY='1', ICARUS_DATA_DIR=str(self.data),
                       ICARUS_SETTINGS_PATH=str(self.data / 'config/agent-settings.json'),
                       ICARUS_AGENT_WORKSPACE=str(self.workspace), ICARUS_AGENT_OWNER=e['USERNAME'],
                       ICARUS_AGENT_SERVICE_KEY=keys[name]['service_key'], ICARUS_AGENT_USER_KEY=keys[name]['user_key'],
                       ICARUS_SERVICES_URL=self.url('service-api'), ICARUS_EVENTS_URL=self.url('event-api'),
                       ICARUS_WEB_SEARCH_API_KEY=e.get('WEB_SEARCH_API_KEY', ''))
            env.update({k: e[k] for k in ('LLM_PROTOCOL', 'LLM_API_KEY', 'LLM_BASE_URL') if k in e})
        elif name == 'mem':
            env.update(GIN_MODE='release', ICARUS_MEM_SERVER_HOST='127.0.0.1', ICARUS_MEM_SERVER_PORT=str(p[name]),
                       ICARUS_MEM_DATABASE_DSN=self.dsn('icarus_mem') + ' password=' + keys['memory_db'],
                       ICARUS_MEM_FALKORDB_ADDRESS=f'127.0.0.1:{p["falkordb"]}', ICARUS_MEM_FALKORDB_PASSWORD=keys['falkordb'],
                       ICARUS_MEM_USER_KEY=keys[name]['user_key'], ICARUS_MEM_SERVICE_KEY=keys[name]['service_key'],
                       ICARUS_SERVICES_URL=self.url('service-api'), ICARUS_MEM_WIKI_DIR=str(self.data / 'wiki'))
            env.update({'ICARUS_MEM_' + k: e.get(k, '') for k in ('EMBEDDING_MODEL', 'EMBEDDING_URL', 'EMBEDDING_API_KEY')})
        return env


def load_config(root=ROOT):
    raw = tomllib.loads((root / 'icarus.toml').read_text(encoding='utf8'))
    web = raw['webui']
    host = web['host']
    if host not in ('127.0.0.1', 'localhost'):
        raise ValueError('WebUI 仅允许回环地址；对外请使用同机 HTTPS 反向代理')
    ports = {'agent': raw['agent']['port'], 'mem': raw['memory']['port'], 'webui': web['port']}
    for section, names in [('backend', BACKEND), ('middleware', ('postgres', 'redis', 'nats', 'nats-monitor', 'falkordb'))]:
        for name in names:
            ports[name] = raw[section][name.replace('-', '_') + '_port']
    used = set()
    for name, port in ports.items():
        if type(port) is not int or not 0 < port < 65536 or port in used:
            raise ValueError(f'{name}: 端口无效或重复 {port}')
        used.add(port)
    data, workspace = (Path(raw[k]).expanduser() for k in ('data_dir', 'workspace'))
    if not data.is_absolute() or not workspace.is_absolute():
        raise ValueError('data_dir 和 workspace 必须为绝对路径或以 ~/ 开头')
    local = f'http://{host}:{ports["webui"]}'
    origin = web.get('origin', local).rstrip('/')
    url = urlsplit(origin)
    if origin != local and (url.scheme != 'https' or not url.hostname or url.username is not None
                            or url.path or url.query or url.fragment):
        raise ValueError('webui.origin 需为同机 HTTPS 反代的外部地址，不含路径或凭据')
    return Config(root, data.resolve(), workspace.resolve(), ports, read_env(root / '.env'), host, origin)
