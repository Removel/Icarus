"""Test that local user sessions and Service Manage credentials stay separate."""

import json
import os
import subprocess
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from threading import Thread


ROOT = Path(__file__).resolve().parents[2]
SERVICE_KEY = "uk_fixture_webui"
LOCAL_PASSWORD = "fixture-password-1234"


def test_local_session_calls_only_the_new_memory_proxy():
    calls = []
    status = 200

    class Manager(BaseHTTPRequestHandler):
        def do_GET(self):
            calls.append((self.path, dict(self.headers.items())))
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            data = {"total": 0, "items": []} if status == 200 else None
            self.wfile.write(json.dumps({"code": 0 if status == 200 else status, "data": data}).encode())

        def log_message(self, *_):
            pass

    with ThreadingHTTPServer(("127.0.0.1", 0), Manager) as manager:
        worker = Thread(target=manager.serve_forever, daemon=True)
        worker.start()
        env = {
            **os.environ,
            "ICARUS_MEMORY_TARGET": "mem-fixture",
            "ICARUS_SERVICE_MANAGER_ENDPOINT": f"http://127.0.0.1:{manager.server_port}",
            "ICARUS_SERVICE_USER_KEY": SERVICE_KEY,
            "ICARUS_LOCAL_LOGIN_USERNAME": "tester",
            "ICARUS_LOCAL_LOGIN_PASSWORD": LOCAL_PASSWORD,
        }
        cmd = [
            "node", "--input-type=module", "-e",
            "import { createServer } from 'node:http';"
            "import { createUnifiedApi } from './server/unified.mjs';"
            "const server = createServer(createUnifiedApi(process.env));"
            "server.listen(0, '127.0.0.1', () => console.log(server.address().port));",
        ]
        with subprocess.Popen(cmd, cwd=ROOT, env=env, stdout=subprocess.PIPE, text=True) as webui:
            try:
                port = int(webui.stdout.readline().strip())
                origin = f"http://127.0.0.1:{port}"
                cookie = ""

                def call(path, body=None, origin_header=origin):
                    conn = HTTPConnection("127.0.0.1", port, timeout=5)
                    try:
                        headers = {"X-Icarus-WebUI": "1", "Cookie": cookie, "Origin": origin_header}
                        if body is not None:
                            headers["Content-Type"] = "application/json"
                        conn.request(
                            "GET" if body is None else "POST", "/api/unified/" + path,
                            None if body is None else json.dumps(body), headers,
                        )
                        response = conn.getresponse()
                        raw = response.read().decode()
                        assert SERVICE_KEY not in raw and LOCAL_PASSWORD not in raw
                        return response.status, json.loads(raw), response.getheaders()
                    finally:
                        conn.close()

                assert call("session")[1]["data"] == {
                    "enabled": True, "signedIn": False, "eventsEnabled": False, "agentEnabled": False,
                }
                assert call("memory-check")[0] == 401
                assert call("login", {"username": "tester", "password": SERVICE_KEY})[0] == 401
                creds = {"username": "tester", "password": LOCAL_PASSWORD}
                assert call("login", creds, origin_header="https://another.example")[0] == 403
                login = call("login", creds)
                assert login[0] == 200 and calls == []
                cookies = [v for k, v in login[2] if k.lower() == "set-cookie"]
                assert len(cookies) == 1
                assert "HttpOnly" in cookies[0] and "SameSite=Strict" in cookies[0]
                assert SERVICE_KEY not in cookies[0] and "icarus_device" not in cookies[0]
                cookie = cookies[0].split(";", 1)[0]
                assert call('session')[1]['data']['username'] == 'tester'
                assert call("memory-check")[1] == {"code": 0, "data": {"total": 0}}
                path, headers = calls[-1]
                assert path == "/proxy/mem-fixture/api/domain/memories?status=active&page=1&limit=1"
                assert headers["Authorization"] == f"Bearer {SERVICE_KEY}"
                assert not {"x-device-id", "cookie"} & {k.lower() for k in headers}
                for status in (401, 403, 503):
                    assert call("memory-check")[0] == status
                    assert call("session")[1]["data"]["signedIn"] is True
                assert call("logout", {})[0] == 200
                assert call("memory-check")[0] == 401
            finally:
                webui.terminate()
                webui.wait(timeout=10)
                manager.shutdown()
                worker.join(timeout=10)
