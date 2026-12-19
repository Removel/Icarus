from pathlib import Path
import shutil

import pytest

ROOT = Path(__file__).resolve().parents[2]


def test_ports_propagate_without_cross_app_secrets(tmp_path, monkeypatch):
    from cli.config import load_config
    monkeypatch.setenv('HOME', str(tmp_path))
    monkeypatch.setenv('OPENAI_API_KEY', 'ambient')
    (tmp_path / 'icarus.toml').write_text((ROOT / 'icarus.toml').read_text().replace('18090', '39001'))
    (tmp_path / '.env').write_text('USERNAME=one\nPASSWORD="x #$(!) long secret"\nLLM_API_KEY=model\nEMBEDDING_API_KEY=vec\n')
    cfg = load_config(tmp_path)
    assert cfg.ports['postgres'] == 15432
    assert cfg.data == tmp_path / '.icarus'
    keys = {'webui': {'user_key': 'uk_1'}, 'agent': {'user_key': 'uk_2', 'service_key': 'sk_2'},
            'mem': {'user_key': 'uk_3', 'service_key': 'sk_3'}, 'memory_db': 'db', 'falkordb': 'graph'}
    web, agent, mem = (cfg.environment(n, keys) for n in ('webui', 'agent', 'mem'))
    assert web['ICARUS_LOCAL_LOGIN_PASSWORD'] == 'x #$(!) long secret'
    assert web['ICARUS_SERVICE_MANAGER_ENDPOINT'] == agent['ICARUS_SERVICES_URL'] == mem['ICARUS_SERVICES_URL'] == 'http://127.0.0.1:39001'
    assert web['ICARUS_AGENT_WORKSPACE'] == agent['ICARUS_AGENT_WORKSPACE']
    assert mem['ICARUS_MEM_EMBEDDING_API_KEY'] == 'vec'
    assert not {'vec', 'model', 'ambient', 'sk_2', 'graph'} & set(web.values())
    assert 'vec' not in agent.values() and 'model' not in mem.values()


def test_invalid_reverse_proxy_origin_is_rejected(tmp_path):
    from cli.config import load_config
    text = (ROOT / 'icarus.toml').read_text().replace('# origin = "https:', 'origin = "http:')
    (tmp_path / 'icarus.toml').write_text(text)
    with pytest.raises(ValueError, match='origin'):
        load_config(tmp_path)


def test_duplicate_ports_rejected_before_writes(tmp_path):
    from cli.config import load_config
    shutil.copy(ROOT / '.example.env', tmp_path / '.env')
    (tmp_path / 'icarus.toml').write_text((ROOT / 'icarus.toml').read_text().replace('8081', '8080'))
    with pytest.raises(ValueError, match='8080'):
        load_config(tmp_path)
