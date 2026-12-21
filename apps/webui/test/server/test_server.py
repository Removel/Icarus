import base64
import hashlib
import gzip
import http.client
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest


ROOT = Path(__file__).resolve().parents[2]
AUTH = "Basic " + base64.b64encode(b"webui:test-password").decode()
SERVICE_KEY = 'uk_fixture_webui'
AGENT_PROXY = '/api/unified/agent'


@pytest.fixture(scope="module")
def production(request):
    # Build the actual deployed asset tree, also when this test runs on its own.
    if request.config.getoption("--use-existing-build"):
        assert (ROOT / 'apps/shell/dist/index.html').is_file(), 'Run pnpm build before --use-existing-build'
    else:
        subprocess.run([shutil.which("pnpm"), "build"], cwd=ROOT, env={**os.environ, 'ICARUS_SERVICE_USER_KEY': 'uk_isolated-build-service-token'}, check=True, capture_output=True)

    class Backend(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def do_GET(self):
            if self.headers.get("Upgrade") == "websocket":
                if not getattr(self.server, 'gateway', False):
                    self.send_response(400)
                    self.send_header('Content-Length', '0')
                    self.end_headers()
                    return
                assert self.path == '/proxy/agent/rpc'
                assert self.headers.get('Authorization') == f'Bearer {SERVICE_KEY}'
                assert self.headers.get('Cookie') is None
                accept = base64.b64encode(
                    hashlib.sha1(
                        (
                            self.headers["Sec-WebSocket-Key"]
                            + "258EAFA5F-E914-47DA-95CA-C5AB0DC85B11"
                        ).encode()
                    ).digest()
                ).decode()
                self.send_response(101)
                self.send_header("Upgrade", "websocket")
                self.send_header("Connection", "Upgrade")
                self.send_header("Sec-WebSocket-Accept", accept)
                if self.headers.get("Sec-WebSocket-Extensions"):
                    self.send_header("Sec-WebSocket-Extensions", "permessage-deflate")
                self.end_headers()
                self.wfile.write(b"\x81\x05hello")
                self.wfile.flush()
                frame = self.rfile.read(2)
                mask = self.rfile.read(4)
                payload = self.rfile.read(frame[1] & 127)
                decoded = bytes(value ^ mask[index % 4] for index, value in enumerate(payload))
                self.wfile.write(bytes([0x81, len(decoded)]) + decoded)
                self.wfile.flush()
                self.close_connection = True
                return
            self.respond()

        def do_POST(self):
            self.respond()

        def respond(self):
            body_bytes = self.rfile.read(int(self.headers.get("Content-Length", "0")))
            body = body_bytes.decode(errors='replace')
            data = json.dumps(
                {"path": self.path, "headers": dict(self.headers), "body": body,
                 "body_base64": base64.b64encode(body_bytes).decode('ascii')}
            ).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def log_message(self, *_):
            pass

    gateway = ThreadingHTTPServer(("127.0.0.1", 0), Backend)
    gateway.gateway = True
    threading.Thread(target=gateway.serve_forever, daemon=True).start()
    with socket.socket() as candidate:
        candidate.bind(("127.0.0.1", 0))
        port = candidate.getsockname()[1]
    origin = f"http://127.0.0.1:{port}"
    env = {
        **os.environ,
        "ICARUS_WEBUI_HOST": "127.0.0.1",
        "ICARUS_WEBUI_PORT": str(port),
        "ICARUS_WEBUI_ORIGIN": origin,
        "ICARUS_WEBUI_USER": "webui",
        "ICARUS_WEBUI_PASSWORD": "test-password",
        "ICARUS_SERVICE_MANAGER_ENDPOINT": f'http://127.0.0.1:{gateway.server_port}',
        "ICARUS_AGENT_TARGET": "agent",
        "ICARUS_SERVICE_USER_KEY": SERVICE_KEY,
        "ICARUS_LOCAL_LOGIN_USERNAME": "tester",
        "ICARUS_LOCAL_LOGIN_PASSWORD": "fixture-password-1234",
    }
    process = subprocess.Popen(
        ["node", "server/index.mjs"],
        cwd=ROOT,
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    try:
        for _ in range(100):
            if process.poll() is not None:
                raise AssertionError(process.stderr.read().decode())
            try:
                connection = http.client.HTTPConnection("127.0.0.1", port, timeout=1)
                connection.request("GET", "/health")
                if connection.getresponse().status == 200:
                    break
            except OSError:
                time.sleep(0.05)
            finally:
                connection.close()
        else:
            raise AssertionError("Production server did not start")
        yield port, origin, env
    finally:
        process.terminate()
        process.communicate(timeout=10)
        gateway.shutdown()
        gateway.server_close()


def request(production, method="GET", path="/", body=None, headers=None):
    connection = http.client.HTTPConnection("127.0.0.1", production[0], timeout=5)
    try:
        connection.request(method, path, body=body, headers=headers or {})
        response = connection.getresponse()
        return response.status, dict(response.getheaders()), response.read()
    finally:
        connection.close()


def test_local_reverse_proxy_requires_https_origin():
    script = '''
    import {createUnifiedApi} from './server/unified.mjs';
    import assert from 'node:assert/strict';
    const env = {ICARUS_SERVICE_MANAGER_ENDPOINT: 'http://127.0.0.1:9',
      ICARUS_SERVICE_USER_KEY: 'uk_fixture', ICARUS_LOCAL_LOGIN_USERNAME: 'owner',
      ICARUS_LOCAL_LOGIN_PASSWORD: 'fixture-password-1234'};
    assert.throws(() => createUnifiedApi(env, 'http://remote.example.org'));
    const api = createUnifiedApi(env, 'https://remote.example.org');
    const req = {method:'GET',url:'/api/unified/session',headers:{host:'remote.example.org',
      'x-icarus-webui':'1'},socket:{localAddress:'127.0.0.1',remoteAddress:'127.0.0.1'}};
    const res = {setHeader(){},end(){},writeHead(code){this.statusCode=code;}};
    await api(req, res); assert.equal(res.statusCode,200);
    req.headers.origin = 'https://other.example.org';
    await api(req, res); assert.equal(res.statusCode,403);
    delete req.headers.origin; req.socket.remoteAddress='10.0.0.2';
    await api(req, res); assert.equal(res.statusCode,403);
    '''
    subprocess.run(['node', '--input-type=module', '-e', script], cwd=ROOT, check=True)


def test_static_authentication_and_paths(production):
    assert request(production)[0] == 401
    status, headers, body = request(production, headers={"Authorization": AUTH})
    assert status == 200
    assert b"<html" in body
    assert "text/html" in headers["Content-Type"]
    for path in ["/.env", "/../package.json", "/%2e%2e/server/index.mjs", "/%5c..%5cpackage.json"]:
        assert request(production, path=path, headers={"Authorization": AUTH})[0] in (400, 404)
    assert request(production, path="/health")[0] == 200
    assert (
        request(
            production,
            path="/api/unified/memories",
            headers={"Authorization": AUTH, "Host": "untrusted.example"},
        )[0]
        == 403
    )


@pytest.mark.parametrize('path', ['/api/rela/v1/persons', '/api/v1/kbs'])
def test_obsolete_service_routes_are_removed(production, path):
    assert request(production, path=path, headers={'Authorization': AUTH})[0] == 404


def local_session(production):
    status, headers, _ = request(
        production, 'POST', '/api/unified/login',
        json.dumps({'username': 'tester', 'password': 'fixture-password-1234'}),
        {'Authorization': AUTH, 'Origin': production[1], 'Content-Type': 'application/json',
         'X-Icarus-WebUI': '1'},
    )
    assert status == 200
    return headers['Set-Cookie'].split(';')[0]


def test_websocket_proxy_auth_origin_and_forwarding(production):
    cookie = local_session(production)

    def connect(authorization, origin, extensions=False, session=cookie):
        with socket.create_connection(("127.0.0.1", production[0]), timeout=5) as client:
            extra = "Sec-WebSocket-Extensions: permessage-deflate\r\n" if extensions else ""
            handshake = (
                f"GET {AGENT_PROXY}/rpc HTTP/1.1\r\nHost: 127.0.0.1:{production[0]}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nAuthorization: {authorization}\r\nOrigin: {origin}\r\nCookie: {session}\r\n{extra}\r\n"
            ).encode()
            mask = b"abcd"
            frame = (
                b"\x81\x84"
                + mask
                + bytes(value ^ mask[index % 4] for index, value in enumerate(b"ping"))
            )
            client.sendall(handshake + frame)
            result = b""
            while chunk := client.recv(4096):
                result += chunk
            return result

    assert b"401 Unauthorized" in connect("", production[1])
    assert b"401 Unauthorized" in connect(AUTH, production[1], session="")
    assert b"403 Forbidden" in connect(AUTH, "https://evil.example")
    result = connect(AUTH, production[1])
    assert b"101 Switching Protocols" in result
    assert b"\x81\x05hello" in result
    assert b"\x81\x04ping" in result
    assert b"sec-websocket-extensions: permessage-deflate" in connect(
        AUTH, production[1], extensions=True
    )


def test_image_resource_proxy_keeps_auth_origin_and_binary_body(production):
    payload = b'\x89PNG\r\n\x1a\nimage'
    path = AGENT_PROXY + '/resources'
    headers = {'Authorization': AUTH, 'Origin': production[1], 'Content-Type': 'image/png',
               'X-Icarus-WebUI': '1'}
    assert request(production, 'POST', path, payload, headers)[0] == 401
    cookie = local_session(production)
    headers['Cookie'] = cookie
    assert request(production, 'POST', path, payload, {**headers, 'Origin': 'https://evil.example'})[0] == 403
    status, upstream_headers, body = request(production, 'POST', path, payload, {
        **headers, 'X-API-Key': 'untrusted',
    })
    assert status == 200 and upstream_headers['cache-control'] == 'no-store'
    value = json.loads(body)
    assert value['path'] == '/proxy/agent/resources'
    assert base64.b64decode(value['body_base64']) == payload
    forwarded = {key.lower(): value for key, value in value['headers'].items()}
    assert forwarded['content-type'] == 'image/png'
    assert forwarded['authorization'] == f'Bearer {SERVICE_KEY}'
    assert not {'cookie', 'x-api-key', 'origin'} & forwarded.keys()
    status, _, body = request(production, path=path + '?resource_id=webui/test.png',
                              headers={'Authorization': AUTH, 'Cookie': cookie})
    assert status == 200
    assert json.loads(body)['path'] == '/proxy/agent/resources?resource_id=webui/test.png'


def test_public_binding_requires_authentication(production):
    env = {
        **production[2],
        "ICARUS_WEBUI_HOST": "0.0.0.0",
        "ICARUS_WEBUI_USER": "",
        "ICARUS_WEBUI_PASSWORD": "",
    }
    result = subprocess.run(
        ["node", "server/index.mjs"], cwd=ROOT, env=env, capture_output=True, timeout=10
    )
    assert result.returncode != 0
    assert b"Non-loopback listening requires" in result.stderr


def test_production_assets_exclude_demo_content(production):
    scripts = list((ROOT / 'apps' / 'shell' / 'dist' / 'assets').glob('*.js'))
    assert scripts
    for script in scripts:
        content = script.read_text(encoding='utf-8')
        assert '工作台阅读体验访谈' not in content
        assert '知识检索与来源追溯实验' not in content
        assert '浏览示例' not in content
        assert 'uk_isolated-build-service-token' not in content


@pytest.mark.parametrize('accept,encoding', [
    ('br, gzip', 'br'),
    ('gzip', 'gzip'),
    ('gzip;q=0.9, br;q=0.5, identity;q=0.1', 'gzip'),
    ('br;q=0, *;q=1', 'gzip'),
    ('identity', None),
])
def test_precompressed_assets_negotiate_and_keep_long_cache(production, accept, encoding):
    asset = max((ROOT / 'apps' / 'shell' / 'dist' / 'assets').glob('*.js'), key=lambda path: path.stat().st_size)
    headers = {'Authorization': AUTH, 'Accept-Encoding': accept}
    path = '/assets/' + asset.name
    status, response, body = request(production, path=path, headers=headers)
    assert status == 200
    assert response.get('Content-Encoding') == encoding
    assert response['Vary'] == 'Accept-Encoding'
    assert 'immutable' in response['Cache-Control']
    assert 'javascript' in response['Content-Type']
    assert int(response['Content-Length']) == len(body)
    original = asset.read_bytes()
    if encoding == 'gzip':
        assert gzip.decompress(body) == original
    elif encoding == 'br':
        decoded = subprocess.run(['node', '-e', "process.stdin.on('data', c => chunks.push(c)); const chunks = []; process.stdin.on('end', () => process.stdout.write(require('node:zlib').brotliDecompressSync(Buffer.concat(chunks))));"], input=body, capture_output=True, check=True)
        assert decoded.stdout == original
    else:
        assert body == original
    status, head, empty = request(production, method='HEAD', path=path, headers=headers)
    assert status == 200 and empty == b''
    assert head['Content-Length'] == response['Content-Length']
    assert head.get('Content-Encoding') == encoding


def test_compression_keeps_authentication_and_rejects_disallowed_representations(production):
    assert request(production, headers={'Accept-Encoding': 'br'})[0] == 401
    asset = next((ROOT / 'apps' / 'shell' / 'dist' / 'assets').glob('*.js'))
    assert request(production, path='/assets/' + asset.name, headers={
        'Authorization': AUTH, 'Accept-Encoding': '*;q=0'})[0] == 406
    status, headers, _ = request(production, headers={'Authorization': AUTH, 'Accept-Encoding': 'br'})
    assert status == 200
    assert headers['Cache-Control'] == 'no-cache'


def test_homepage_defers_optional_renderers_and_management(production, browser):
    context = browser.new_context(http_credentials={'username': 'webui', 'password': 'test-password'})
    try:
        page = context.new_page()
        scripts = []
        page.on('request', lambda request: scripts.append(request.url) if request.resource_type == 'script' else None)
        page.goto(production[1], wait_until='networkidle')
        page.locator('.a-shell').wait_for()
        for optional in ('mathRenderer-', 'ChatCodeHighlight-', 'ServiceMemories-'):
            assert not any(optional in script for script in scripts), scripts
        resources = page.evaluate('''() => performance.getEntriesByType('resource')
            .filter(entry => entry.name.endsWith('.js')).map(entry => ({
                name: new URL(entry.name).pathname.split('/').pop(),
                encoded: entry.encodedBodySize, decoded: entry.decodedBodySize}))''')
        print('HOMEPAGE_JS', json.dumps(resources))
        assert resources and all(resource['encoded'] > 0 for resource in resources)
    finally:
        context.close()
