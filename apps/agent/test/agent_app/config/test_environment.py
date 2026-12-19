import os

import httpx

from agent_app.config.environment import load_icarus_environment


def test_managed_process_does_not_reopen_dotenv(monkeypatch, tmp_path):
    path = tmp_path / '.env'
    path.write_text('UNRELATED_PRIVATE_VALUE=not-for-agent\n')
    monkeypatch.setenv('ICARUS_ENVIRONMENT_READY', '1')
    monkeypatch.setenv('ICARUS_ENV_FILE', str(path))
    monkeypatch.delenv('UNRELATED_PRIVATE_VALUE', raising=False)
    load_icarus_environment()
    assert 'UNRELATED_PRIVATE_VALUE' not in os.environ


def test_load_icarus_environment去掉NO_PROXY里IPv6的方括号(monkeypatch):
    monkeypatch.delenv("ICARUS_ENV_FILE", raising=False)
    monkeypatch.setenv(
        "NO_PROXY", "localhost,127.0.0.1,::1,[::1],[fe80::1],example.com:8080"
    )
    monkeypatch.setenv("no_proxy", "[::1]")

    load_icarus_environment()

    assert os.environ["NO_PROXY"] == (
        "localhost,127.0.0.1,::1,fe80::1,example.com:8080"
    )
    assert os.environ["no_proxy"] == "::1"
    # Regression: httpx raises InvalidURL for bracketed IPv6 NO_PROXY
    # entries, which broke knowledge plugin assembly.
    httpx.Client(base_url="http://127.0.0.1:9").close()
