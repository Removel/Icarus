"""Load application environment without depending on the caller's directory."""

import ipaddress
import os
from pathlib import Path

from dotenv import load_dotenv


def _normalize_no_proxy() -> None:
    """Unbracket IPv6 entries in NO_PROXY/no_proxy.

    httpx parses NO_PROXY entries as URL patterns: it accepts a bare IPv6
    address such as ``::1`` but rejects the bracketed form ``[::1]`` with
    ``InvalidURL``, which makes client construction fail during plugin
    assembly. Some environments export both forms, so rewrite bracketed
    IPv6 entries to the bare form and drop duplicates; hostnames, IPv4
    addresses, and ``host:port`` entries are left untouched.
    """
    for name in ("NO_PROXY", "no_proxy"):
        value = os.environ.get(name)
        if not value:
            continue
        entries = []
        for entry in value.split(","):
            entry = entry.strip()
            if entry.startswith("[") and entry.endswith("]"):
                inner = entry[1:-1]
                try:
                    address = ipaddress.ip_address(inner)
                except ValueError:
                    pass
                else:
                    if isinstance(address, ipaddress.IPv6Address):
                        entry = inner
            if entry and entry not in entries:
                entries.append(entry)
        os.environ[name] = ",".join(entries)


def repository_root() -> Path | None:
    app = Path(__file__).resolve().parents[3]
    if app.name == "agent" and app.parent.name == "apps" and (app.parent.parent / "AGENTS.md").is_file():
        return app.parent.parent
    return None


def load_icarus_environment() -> None:
    if os.getenv('ICARUS_ENVIRONMENT_READY') == '1':
        return
    explicit = os.getenv("ICARUS_ENV_FILE")
    if explicit:
        path = Path(explicit).expanduser()
        if not path.is_file():
            raise FileNotFoundError("ICARUS_ENV_FILE does not name a readable file")
        load_dotenv(dotenv_path=path, override=False)
        _normalize_no_proxy()
        return
    root = repository_root()
    if root is not None and (root / ".env").is_file():
        load_dotenv(dotenv_path=root / ".env", override=False)
    _normalize_no_proxy()
