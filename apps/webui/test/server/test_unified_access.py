"""Exercise the same account flow through real Vite and Node with an isolated Service Manage."""
import json
import os
import re
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from types import SimpleNamespace
from urllib.parse import parse_qs, urlparse

import pytest
from playwright.sync_api import expect

ROOT = Path(__file__).resolve().parents[2]
KEY = 'uk_offline_webui'
PASSWORD = 'fixture-password-1234'
EVENT_ID = '019b6fc0-0000-7000-8000-000000000001'
SERVICE_ID = '019b6fc0-0000-7000-8000-000000000002'
MANAGED_ID = '019b6fc0-0000-7000-8000-000000000003'
TOPIC_PATH = '/proxy/test-mem/api/app/channels'


def memory(index, kind, **detail):
    key = f'019b6fc0-0000-7000-8000-{index:012d}'
    return {
        'memory': {'id': key, 'kind': kind, 'tier': 'long', 'source': 'manual',
                   'status': 'active', 'embedding': 'not-for-browser'},
        'detail': {'memory_id': key, **detail},
    }


@pytest.fixture(scope='module', params=['vite', 'node'])
def unified_server(request):
    state = SimpleNamespace()

    class Backend(BaseHTTPRequestHandler):
        def respond(self, code, data=None, status=200, error=None):
            self.send_response(status)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(json.dumps({'code': code, 'data': data, 'error': error}).encode())

        def do_POST(self):
            raw = self.rfile.read(int(self.headers.get('Content-Length', 0)))
            body = json.loads(raw) if raw else None
            state.calls.append((self.server, self.path, self.headers, body))
            if self.path == '/services':
                if state.managed_service:
                    return self.respond(300002)
                state.managed_service = {'service_id': MANAGED_ID, 'enabled': True,
                                         'online': False, **body}
                return self.respond(0, {'service': state.managed_service,
                                        'keys': {'service_key': 'sk_one_time_registration'}})
            if self.path == f'/services/{MANAGED_ID}':
                state.managed_service.update(body)
                return self.respond(0, {'service': state.managed_service})
            if self.path == f'/services/{MANAGED_ID}/keys/reset':
                if state.reset_code:
                    return self.respond(state.reset_code)
                key = {'service': 'sk', 'user': 'uk', 'agent': 'ak'}[body['key_type']]
                return self.respond(0, {'key': f'{key}_one_time_reset', 'internal': 'not-for-browser'})
            if self.path == TOPIC_PATH:
                if not body['description'].strip():
                    return self.respond(100001)
                state.topic = {'id': MANAGED_ID, 'status': 'active', **body}
                return self.respond(0, {'channel': state.topic})
            if self.path == f'{TOPIC_PATH}/{MANAGED_ID}':
                if body.get('description') == '':
                    return self.respond(100001)
                state.topic.update(body)
                return self.respond(0, {'channel': state.topic})
            if self.path == '/events':
                stored = body.copy()
                if body.get('kind') == 'chat':
                    for field in ('content', 'resources', 'request_options'):
                        stored.pop(field, None)
                state.event = {
                    'event': {'event_id': EVENT_ID, 'source': 'webui', 'service_id': SERVICE_ID,
                              'identity_type': 'user', 'kind': 'observation',
                              'occurred_at': '2026-12-17T02:00:00Z', **stored},
                    'delivery_status': 'pending', 'result': None,
                    'created_at': '2026-12-17T02:00:00Z',
                }
                return self.respond(0, {'event_id': EVENT_ID})
            if self.path == '/proxy/agent/events/approval':
                state.event['result'] = {'event_id': EVENT_ID, 'status': 'completed',
                                         'outcome': 'ignored', 'summary': '审批已处理'}
                self.send_response(200)
                self.send_header('Content-Type', 'application/json')
                self.end_headers()
                self.wfile.write(json.dumps(state.event['result']).encode())
                return
            if self.path == '/proxy/test-mem/api/app/links':
                edge = {'id': memory(800 + len(state.links), 'entity')['memory']['id'],
                        'status': 'active', **body}
                state.links.append(edge)
                if state.link_uncertain:
                    return self.respond(900005, error={'pg_outcome': 'committed'})
                return self.respond(0, {'link': edge})
            paths = {'events': 'event', 'rules': 'rule', 'entities': 'entity'}
            resource = self.path.removeprefix('/proxy/test-mem/api/app/').split('/', 1)[0]
            if resource in paths:
                state.writes.append((self.command, self.path, body))
                if state.failure == 'disconnect':
                    self.close_connection = True
                    return
                if state.failure:
                    return self.respond(900005, error=state.failure)
                if self.command == 'POST':
                    used = {row['memory']['id'] for row in state.rows}
                    index = 99
                    while memory(index, paths[resource])['memory']['id'] in used:
                        index += 1
                    row = memory(index, paths[resource])
                    state.rows.append(row)
                else:
                    row = next(r for r in state.rows if self.path.endswith(r['memory']['id']))
                for k, v in body.items():
                    if k == 'status':
                        row['memory'][k] = v
                    elif k in ('condition', 'content', 'time_text', 'name', 'entity_type',
                               'node_type', 'attr_key', 'attr_value'):
                        row['detail'][k] = v
                return self.respond(0, {'memory': row['memory']})
            if self.path == '/proxy/test-mem/api/app/memories/search':
                if state.search_code:
                    return self.respond(state.search_code, status=state.search_status,
                                        error=state.search_error)
                hits = [row for row in state.rows
                        if any(body['query'] in (row['detail'].get(key) or '')
                               for key in ('content', 'name', 'attr_key'))
                        and (body['include_archived'] or row['memory']['status'] == 'active')
                        and ('kinds' not in body or row['memory']['kind'] in body['kinds'])
                        and ('tiers' not in body or row['memory']['tier'] in body['tiers'])]
                return self.respond(0, {'items': hits[:20], 'total_candidates': len(hits)})
            if self.path == '/proxy/test-mem/api/app/memories/batch-get':
                if state.batch_code:
                    return self.respond(state.batch_code)
                records = {row['memory']['id']: row for row in state.rows}
                if not all(key in records and (body['include_archived'] or
                           records[key]['memory']['status'] == 'active') for key in body['ids']):
                    return self.respond(200001)
                return self.respond(0, {'items': [
                    {**records[key], **({'links': [
                        edge for edge in state.links if edge['status'] == 'active'
                        and key in (edge['from_ref'], edge['to_ref'])
                    ]} if body['include_links'] else {})}
                    for key in body['ids']
                ]})
            self.respond(0)

        do_PATCH = do_POST

        def do_DELETE(self):
            raw = self.rfile.read(int(self.headers.get('Content-Length', 0)))
            body = json.loads(raw) if raw else None
            state.calls.append((self.server, self.path, self.headers, body))
            if self.path == f'/services/{MANAGED_ID}':
                state.managed_service = None
                return self.respond(0)
            if self.path == f'{TOPIC_PATH}/{MANAGED_ID}':
                state.topic['status'] = 'deleted'
                return self.respond(0, {'deleted_ids': [MANAGED_ID]})
            if self.path == f'{TOPIC_PATH}/{MANAGED_ID}/hard':
                state.topic = None
                return self.respond(0, {'deleted_ids': [MANAGED_ID], 'cascaded_link_ids': [],
                                        'broken_evolution_links': []})
            if self.path == '/proxy/test-mem/api/app/memories/batch/hard':
                ids = body['ids']
                state.rows = [row for row in state.rows if row['memory']['id'] not in ids]
                return self.respond(0, {'deleted_ids': ids, 'cascaded_link_ids': [],
                                        'broken_evolution_links': []})
            key = self.path.rsplit('/', 1)[-1]
            edge = next((e for e in state.links if e['id'] == key), None)
            if not edge or not self.path.startswith('/proxy/test-mem/api/app/links/'):
                return self.respond(200001)
            edge['status'] = 'deleted'
            self.respond(0, {'deleted_ids': [key]})

        def do_GET(self):
            state.calls.append((self.server, self.path, self.headers, None))
            url = urlparse(self.path)
            if url.path == '/services':
                return self.respond(0, {'items': [s for s in (state.webui_service, state.managed_service) if s]})
            if url.path == f'/services/{MANAGED_ID}' and state.managed_service:
                return self.respond(0, {'service': state.managed_service, 'capabilities': []})
            if url.path == f'/services/{SERVICE_ID}':
                return self.respond(0, {'service': state.webui_service, 'capabilities': [],
                                        'last_heartbeat_at': '2026-12-17T02:00:00Z'})
            if url.path == '/events':
                filters = parse_qs(url.query)
                items = [state.event] if state.event else []
                if filters.get('status') == ['waiting_approval']:
                    items = [item for item in items if (item['result'] or {}).get('status') == 'waiting_approval']
                return self.respond(0, {'items': items, 'total': len(items)})
            if url.path == f'/events/{EVENT_ID}':
                return self.respond(0, state.event) if state.event else self.respond(300001)
            if url.path.startswith('/proxy/test-mem/api/app/knowledge/') and url.path.endswith('/content'):
                key = url.path.split('/')[-2]
                record = next((row for row in state.rows if row['memory']['id'] == key), None)
                if not record or (record['memory']['status'] == 'archived' and
                                  url.query != 'include_archived=true'):
                    return self.respond(200001)
                if state.content_error:
                    return self.respond(900006, error={'path': 'not-for-browser'})
                return self.respond(0, {
                    'memory_id': key, 'content': state.content, 'document_path': 'not-for-browser',
                })
            query = parse_qs(urlparse(self.path).query)
            if url.path == '/proxy/test-mem/api/domain/channels':
                topics = [{
                    'id': SERVICE_ID, 'name': '测试主题', 'description': '主题来自后端', 'status': 'active',
                }]
                if state.topic:
                    topics.append(state.topic)
                topics = [item for item in topics if [item['status']] == query.get('status')]
                return self.respond(0, {'items': topics, 'total': len(topics)})
            if url.path == '/proxy/test-mem/api/domain/memories' and query.get('limit') in (['20'], ['100']):
                limit = int(query['limit'][0])
                matches = [row['memory'] for row in state.rows if all(
                    row['memory'][field] == query[field][0]
                    for field in ('kind', 'status', 'tier') if field in query)]
                start = (int(query['page'][0]) - 1) * limit
                return self.respond(0, {'items': matches[start:start + limit], 'total': len(matches)})
            if state.status is None:
                self.close_connection = True
                return
            self.respond(state.code, None if state.code else {
                'total': state.total, 'items': [{'id': 'private-record'}] if state.total else []
            }, state.status)

        def log_message(self, *_):
            pass

    node = request.param == 'node'
    if node and not request.config.getoption('--use-existing-build'):
        subprocess.run([shutil.which('pnpm'), 'build'], cwd=ROOT, check=True, capture_output=True)
    with socket.socket() as candidate:
        candidate.bind(('127.0.0.1', 0))
        port = candidate.getsockname()[1]
    origin = f'http://127.0.0.1:{port}'
    proxy = ThreadingHTTPServer(('127.0.0.1', 0), Backend)
    threading.Thread(target=proxy.serve_forever, daemon=True).start()
    env = {
        **os.environ, 'ICARUS_WEBUI_HOST': '127.0.0.1', 'ICARUS_WEBUI_PORT': str(port),
        'ICARUS_WEBUI_ORIGIN': origin, 'ICARUS_WEBUI_USER': 'webui', 'ICARUS_WEBUI_PASSWORD': 'local',
        'ICARUS_SERVICE_MANAGER_ENDPOINT': f'http://127.0.0.1:{proxy.server_port}',
        'ICARUS_EVENT_ENDPOINT': f'http://127.0.0.1:{proxy.server_port}',
        'ICARUS_AGENT_TARGET': 'agent',
        'ICARUS_AGENT_WORKSPACE': 'F:/project/workspace-fixture',
        'ICARUS_SERVICE_USER_KEY': KEY, 'ICARUS_LOCAL_LOGIN_USERNAME': 'tester',
        'ICARUS_LOCAL_LOGIN_PASSWORD': PASSWORD,
        'ICARUS_MEMORY_TARGET': 'test-mem', 'ICARUS_MEMORY_WRITE': '1',
    }
    # Do not race the offline runner's Vite optimizer on a cold cache.
    cache = tempfile.TemporaryDirectory(dir=ROOT / 'apps/shell/node_modules')
    cmd = ['node', 'server/index.mjs'] if node else [
        'node', '--input-type=module', '-e',
        'import { createServer } from "vite";'
        'const server = await createServer({cacheDir: process.argv[1],'
        'server: {host: "127.0.0.1", port: Number(process.argv[2]), strictPort: true}});'
        'await server.listen();', cache.name, str(port),
    ]
    process = subprocess.Popen(cmd, env=env, cwd=ROOT if node else ROOT / 'apps/shell',
                               stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
    try:
        for _ in range(200):
            if process.poll() is not None:
                raise AssertionError(process.stderr.read().decode(errors='replace'))
            try:
                with socket.create_connection(('127.0.0.1', port), timeout=1):
                    break
            except OSError:
                time.sleep(.1)
        else:
            raise AssertionError('WebUI did not start')
        yield origin, state, proxy
    finally:
        process.terminate()
        process.communicate(timeout=10)
        cache.cleanup()
        proxy.shutdown()
        proxy.server_close()


@pytest.fixture
def unified(unified_server, browser):
    origin, state, proxy = unified_server
    state.calls, state.status, state.code, state.total = [], 200, 0, 7
    state.writes, state.failure = [], None
    state.links, state.link_uncertain = [], False
    state.content, state.content_error = '', False
    state.search_code, state.search_status, state.search_error = 0, 200, None
    state.batch_code, state.rows = 0, []
    state.event = None
    state.managed_service = state.topic = None
    state.reset_code = None
    state.webui_service = {'service_id': SERVICE_ID, 'service_name': 'webui', 'enabled': True,
                           'online': True, 'allow_user_control': True, 'allow_agent_control': False}
    context = browser.new_context(base_url=origin, http_credentials={'username': 'webui', 'password': 'local'})
    try:
        yield context.new_page(), state, proxy
    finally:
        context.close()


def test_login_read_only_check_and_logout(unified):
    page, state, proxy = unified
    page.goto('/#/activity/feed', wait_until='domcontentloaded')
    dialog = page.get_by_role('dialog', name='账户')

    def open_login():
        page.get_by_role('button', name='账户', exact=True).click()

    def login(password):
        dialog.get_by_label('用户名').fill('tester')
        dialog.get_by_label('密码').fill(password)
        with page.expect_response('**/api/unified/login') as response:
            dialog.get_by_role('button', name='登录 WebUI').click()
        assert KEY not in response.value.text()
        assert response.value.headers['cache-control'] == 'no-store'

    open_login()
    expect(dialog).to_contain_text('未登录')
    dialog.get_by_role('button', name='登录', exact=True).click()
    login('incorrect')
    expect(dialog.get_by_role('alert')).to_contain_text('用户名或密码不正确')
    login(PASSWORD)
    check = dialog.get_by_role('button', name='检查记忆连接')
    expect(check).to_be_visible()
    expect(dialog.get_by_text('tester', exact=True)).to_be_visible()
    assert not any('/proxy/test-mem/' in path for _, path, *_ in state.calls)
    assert len(page.context.cookies()) == 1
    assert all(c['httpOnly'] and c['sameSite'] == 'Strict' and KEY not in c['value']
               for c in page.context.cookies())
    page.reload(wait_until='domcontentloaded')
    open_login()
    expect(dialog.get_by_text('tester', exact=True)).to_be_visible()
    with page.expect_response('**/api/unified/memory-check') as response:
        check.click()
    assert response.value.json() == {'code': 0, 'data': {'total': 7}}
    expect(dialog).to_contain_text('7 条活跃记忆')
    server, path, headers, _ = state.calls[-1]
    assert (server, path) == (proxy, '/proxy/test-mem/api/domain/memories?status=active&page=1&limit=1')
    assert headers['Authorization'] == f'Bearer {KEY}'
    assert not headers.get('Cookie') and not headers.get('X-Device-ID')
    for status, code, message in [(403, 403, '未开放用户调用'),
                                  (404, 404, '未找到记忆服务'), (503, 503, '记忆服务未在线'),
                                  (200, 900002, '900002'), (None, 0, 'HTTP 502'), (200, 0, '0 条活跃记忆')]:
        state.status, state.code, state.total = status, code, 0
        check.click()
        expect(dialog).to_contain_text(message)
        expect(dialog).not_to_contain_text('7 条活跃记忆')
    before = len(state.calls)
    dialog.get_by_role('button', name='退出登录').click()
    expect(dialog.get_by_text('未登录', exact=True)).to_be_visible()
    expect(dialog.get_by_text('tester', exact=True)).to_have_count(0)
    assert page.evaluate('''async () => (await fetch('/api/unified/memory-check', {
        headers: {'X-Icarus-WebUI': '1'}
    })).status''') == 401
    assert len(state.calls) == before


def open_activity(unified):
    page, state, _ = unified
    page.goto('/#/activity/feed', wait_until='domcontentloaded')
    expect(page.get_by_role('alert')).to_contain_text('请先')
    assert not state.calls
    page.get_by_role('button', name='账户', exact=True).click()
    account = page.get_by_role('dialog', name='账户')
    account.get_by_role('button', name='登录', exact=True).click()
    account.get_by_label('用户名').fill('tester')
    account.get_by_label('密码').fill(PASSWORD)
    account.get_by_role('button', name='登录 WebUI').click()
    expect(account.get_by_text('tester', exact=True)).to_be_visible()
    page.keyboard.press('Escape')
    expect(page.get_by_text('没有符合条件的事件。')).to_be_visible()
    return page, state


def post_event(page, body, path='events'):
    return page.evaluate('''async ([path, body]) => {
        const response = await fetch('/api/unified/' + path, {
            method: 'POST', headers: {'X-Icarus-WebUI': '1', 'Content-Type': 'application/json'},
            body: JSON.stringify(body),
        });
        return [response.status, await response.json()];
    }''', [path, body])


def test_chat_event_forwards_original_text_options_and_image_only_messages(unified):
    page, state = open_activity(unified)
    chat = {
        'kind': 'chat', 'workspace_key': '0cc06f422b5151d4', 'session_id': 'session-1',
        'submission_id': 'submit-1', 'priority': 'urgent', 'content': '  ' + '原文\n' * 6000,
        'request_options': {'web_search': False, 'deep_search': True,
                            'local_time': '2026-12-19T08:00:00', 'time_zone': 'Asia/Shanghai'},
    }
    image = {
        'kind': 'chat', 'workspace_key': '0cc06f422b5151d4', 'session_id': 'session-1',
        'submission_id': 'submit-2', 'priority': 'normal', 'content': '',
        'resources': [{'resource_id': 'webui/image.png', 'media_type': 'image/png'},
                      {'resource_id': 'webui/image2.jpg'}],
    }
    for body in (chat, image):
        assert post_event(page, body) == [200, {'code': 0, 'data': {'event_id': EVENT_ID}}]
    posts = [call for call in state.calls if call[1] == '/events']
    assert [call[3] for call in posts] == [{**chat, 'sender': 'webui'}, {**image, 'sender': 'webui'}]
    assert all(call[2]['Authorization'] == f'Bearer {KEY}' and not call[2].get('Cookie') for call in posts)


def test_chat_event_rejects_untrusted_fields_and_invalid_references_before_forwarding(unified):
    page, state = open_activity(unified)
    chat = {'kind': 'chat', 'workspace_key': '0cc06f422b5151d4', 'session_id': 'session-1',
            'submission_id': 'submit-1', 'priority': 'urgent', 'content': '原始内容'}
    for fields in [
        {'sender': 'other'}, {'identity_type': 'service'}, {'workspace_path': '/other'},
        {'metadata': {'role': 'admin'}}, {'session_id': '..'}, {'submission_id': ' '},
        {'content': '  ', 'resources': []}, {'resources': [{'resource_id': '../image.png'}]},
        {'resources': [{'resource_id': 'webui/image.png', 'url': 'file:///other'}]},
        {'request_options': {'allow_user_control': True}}, {'request_options': {'web_search': 'false'}},
        {'kind': 'observation'},
    ]:
        assert post_event(page, {**chat, **fields})[0] == 400, fields
    assert not any(path == '/events' for _, path, *_ in state.calls)


@pytest.mark.parametrize(('priority', 'mode', 'workspace_key', 'linked'), [
    # The Agent hashes the resolved native path F:\project\workspace-fixture.
    ('urgent', '直接发送', '0cc06f422b5151d4', True),
    ('normal', '后台执行', '1111111111111111', False),
])
def test_chat_event_record_links_only_the_current_workspace(unified, priority, mode, workspace_key, linked):
    page, state = open_activity(unified)
    chat = {'kind': 'chat', 'priority': priority, 'workspace_key': workspace_key,
            'session_id': 'session-1', 'submission_id': 'submit-1', 'content': '不会保存在事件记录里'}
    assert post_event(page, chat)[0] == 200
    page.get_by_role('button', name='刷新', exact=True).click()
    event_link = page.get_by_role('link', name=re.compile('会话消息'))
    expect(event_link).to_contain_text(mode)
    event_link.click()
    expect(page.get_by_role('heading', name='会话消息', exact=True)).to_be_visible()
    expect(page.get_by_text(mode, exact=True)).to_be_visible()
    expect(page.get_by_text('session-1', exact=True)).to_be_visible()
    expect(page.get_by_role('main')).not_to_contain_text('undefined')
    expect(page.get_by_role('main')).not_to_contain_text(chat['content'])
    session = page.get_by_role('link', name='查看会话')
    if linked:
        expect(session).to_have_attribute('href', '#/chat?workspace=F%3A%2Fproject%2Fworkspace-fixture&session=session-1')
    else:
        expect(session).to_have_count(0)
    assert any(path == f'/events/{EVENT_ID}' for _, path, *_ in state.calls)


def test_event_submission_filters_details_approval_and_service_status(unified):
    page, state = open_activity(unified)
    assert post_event(page, {'content': ' 整理今日事项 ', 'priority': 'urgent'}) == [
        200, {'code': 0, 'data': {'event_id': EVENT_ID}},
    ]
    page.get_by_role('button', name='刷新', exact=True).click()
    page.get_by_role('link', name='整理今日事项').click()
    expect(page.get_by_role('heading', name='事件详情')).to_be_visible()
    expect(page.get_by_text('整理今日事项', exact=True)).to_be_visible()
    expect(page.get_by_text('待投递', exact=True).first).to_be_visible()
    assert page.url.endswith('/#/activity/feed?id=' + EVENT_ID)
    post = next(call for call in state.calls if call[1] == '/events')
    assert post[2]['Authorization'] == f'Bearer {KEY}' and not post[2].get('Cookie')
    assert post[3] == {'content': '整理今日事项', 'sender': 'webui', 'priority': 'urgent'}

    state.event.update(delivery_status='delivered', result={
        'event_id': EVENT_ID, 'status': 'waiting_approval', 'outcome': 'needs_user',
        'approval_request': {'request_id': 'review-request', 'action': '确认结果',
                             'summary': '确认处理本次事件'},
    })
    page.get_by_role('link', name='返回动态').click()
    page.get_by_label('处理状态').select_option('waiting_approval')
    link = page.get_by_role('link', name='整理今日事项', exact=False)
    expect(link).to_contain_text('已投递')
    expect(link).to_contain_text('待审批')
    assert any('status=waiting_approval' in path for _, path, *_ in state.calls)
    link.click()
    assert post_event(page, {'request_id': 'old-request', 'decision': 'allow'},
                      f'events/{EVENT_ID}/approval') == [409, {'code': 300003, 'data': None}]
    assert all(path != '/proxy/agent/events/approval' for _, path, *_ in state.calls)
    page.get_by_label('审批备注（可选）').fill('留待稍后处理')
    page.get_by_role('button', name='拒绝').click()
    expect(page.get_by_text('审批已处理')).to_be_visible()
    approval = next(call for call in state.calls if call[1] == '/proxy/agent/events/approval')
    assert approval[2]['Authorization'] == f'Bearer {KEY}'
    assert approval[3] == {'request_id': 'review-request', 'decision': 'deny', 'note': '留待稍后处理'}
    expect(page.get_by_role('button', name='拒绝')).to_have_count(0)

    page.get_by_role('link', name='服务状态', exact=True).click()
    service = page.get_by_role('link', name=re.compile(r'^webui\b'))
    expect(service.get_by_text('在线', exact=True)).to_be_visible()
    service.click()
    expect(page.get_by_role('heading', name='webui')).to_be_visible()
    expect(page.get_by_text('暂无已上报的能力。')).to_be_visible()


def test_service_memory_page_and_batch_details(unified):
    page, state, proxy = unified
    state.rows = [
        memory(1, 'event', content='演出结束', time_text='昨晚'),
        memory(2, 'rule', content='优先地铁', condition='有早会时'),
        memory(3, 'knowledge', title='日程说明', description='排期摘要', document_path='not-for-browser'),
        memory(4, 'entity', node_type='entity', name='会议室', entity_type='location'),
        memory(5, 'entity', node_type='attribute', attr_key='座位数', attr_value=12),
        *[memory(i, 'event', content=f'记录 {i}') for i in range(6, 22)],
        memory(22, 'rule', content='归档规则'),
    ]
    state.rows[-1]['memory']['status'] = 'archived'
    page.set_default_timeout(45000)
    page.goto('/#/memories/service', wait_until='domcontentloaded')
    expect(page.get_by_role('alert')).to_contain_text('请先')
    assert not state.calls
    page.get_by_role('button', name='账户', exact=True).click()
    account = page.get_by_role('dialog', name='账户')
    account.get_by_role('button', name='登录', exact=True).click()
    account.get_by_label('用户名').fill('tester')
    account.get_by_label('密码').fill(PASSWORD)
    with page.expect_response('**/api/unified/memories') as response:
        account.get_by_role('button', name='登录 WebUI').click()
    account.get_by_role('link', name='查看服务端记忆').click()
    assert 'not-for-browser' not in response.value.text()
    expect(page.get_by_role('status')).to_contain_text('共 21 条')
    expect(page.locator('.a-item')).to_have_count(20)
    expect(page.get_by_role('link', name='座位数 12', exact=False)).to_be_visible()
    expect(page.get_by_role('link', name='会议室 location', exact=False)).to_be_visible()
    expect(page.get_by_role('link', name='日程说明 排期摘要', exact=False)).to_be_visible()
    memory_calls = [call for call in state.calls if '/memories' in call[1]]
    assert memory_calls[-2][1] == '/proxy/test-mem/api/domain/memories?status=active&page=1&limit=20'
    server, path, headers, body = memory_calls[-1]
    assert server == proxy and path == '/proxy/test-mem/api/app/memories/batch-get'
    assert headers['Authorization'] == f'Bearer {KEY}' and not headers.get('X-Device-ID')
    assert body == {'ids': [r['memory']['id'] for r in state.rows[:20]],
                    'include_archived': False, 'include_links': False}
    before = len(state.calls)
    page.get_by_role('link', name='优先地铁', exact=False).click()
    drawer = page.get_by_role('dialog', name='记忆详情')
    expect(drawer).to_contain_text('有早会时')
    expect(drawer).to_contain_text(state.rows[1]['memory']['id'])
    assert len(state.calls) == before
    page.keyboard.press('Escape')
    expect(drawer).not_to_be_visible()
    page.get_by_role('button', name='下一页').click()
    expect(page.get_by_role('status')).to_contain_text('第 2 页')
    expect(page.get_by_role('link', name='记录 21', exact=False)).to_be_visible()
    expect(page.get_by_role('button', name='下一页')).to_be_disabled()
    page.get_by_role('button', name='规则', exact=True).click()
    page.get_by_role('button', name='筛选', exact=True).click()
    expect(page.get_by_role('status')).to_contain_text('共 1 条 · 第 1 页')
    page.get_by_label('记忆状态').select_option('archived')
    expect(page.get_by_role('link', name='归档规则', exact=False)).to_be_visible()
    assert state.calls[-1][3]['include_archived'] is True
    page.get_by_label('记忆层级').select_option('short')
    expect(page.get_by_text('没有符合条件的服务端记忆。')).to_be_visible()
    assert state.calls[-1][1].endswith('status=archived&page=1&limit=20&kind=rule&tier=short')
    state.batch_code = 200001
    page.get_by_label('记忆层级').select_option('long')
    expect(page.get_by_role('alert')).to_contain_text('记忆不存在或不可见')
    expect(page.get_by_text('归档规则')).not_to_be_visible()
    state.batch_code = 0
    state.rows[-1]['detail']['memory_id'] = 'wrong-id'
    page.get_by_role('button', name='重新读取').click()
    expect(page.get_by_role('alert')).to_contain_text('502')
    page.set_viewport_size({'width': 390, 'height': 844})
    key = state.rows[20]['memory']['id']
    page.goto(f'/#/memories/service?id={key}')
    expect(drawer).to_contain_text('记录 21')
    assert [body for _, path, _, body in state.calls if path.endswith('/memories/batch-get')][-1]['ids'] == [key]
    page.keyboard.press('Escape')
    expect(drawer).not_to_be_visible()
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    page.get_by_role('banner').get_by_role('button', name='账户', exact=True).click()
    expect(account.get_by_text('tester', exact=True)).to_be_visible()
    account.get_by_role('button', name='退出登录').click()
    expect(account.get_by_text('未登录', exact=True)).to_be_visible()
    page.keyboard.press('Escape')
    expect(page.get_by_role('alert')).to_contain_text('请先')
    expect(page.locator('.a-item')).to_have_count(0)


def test_memory_sections_use_backend_topics_entities_and_event_dates(unified):
    page, state, _ = unified
    state.rows = [
        memory(1, 'entity', node_type='entity', entity_type='person', name='测试联系人'),
        memory(2, 'entity', node_type='entity', entity_type='device', name='测试设备'),
        memory(3, 'entity', node_type='attribute', attr_key='地址', attr_value='测试属性'),
        memory(4, 'event', content='较早事件', time_text='2026-12-08'),
        memory(5, 'event', content='无日期事件', time_text='某时'),
        memory(6, 'event', content='较晚事件', time_range='[2026-12-10T00:00:00Z,2026-12-11T00:00:00Z]'),
    ]
    page.goto('/#/memories/service', wait_until='domcontentloaded')
    page.get_by_role('button', name='账户', exact=True).click()
    account = page.get_by_role('dialog', name='账户')
    account.get_by_role('button', name='登录', exact=True).click()
    account.get_by_label('用户名').fill('tester')
    account.get_by_label('密码').fill(PASSWORD)
    account.get_by_role('button', name='登录 WebUI').click()
    account.get_by_role('link', name='查看服务端记忆').click()
    nav = page.get_by_role('navigation', name='记忆导航')
    nav.get_by_role('link', name='主题', exact=True).click()
    expect(page.locator('.a-topic-row .a-item')).to_have_attribute('href', f'#/memories/service?channel={SERVICE_ID}')
    expect(page.get_by_role('link', name='查看主题图谱：测试主题', exact=True)).to_have_attribute(
        'href', f'#/memories/service/graph?id={SERVICE_ID}&kind=channel&category=membership',
    )
    nav.get_by_role('link', name='全部记忆', exact=True).click()
    page.get_by_role('button', name='人物', exact=True).click()
    expect(page.locator('.a-item strong')).to_have_text(['测试联系人'])
    page.get_by_role('button', name='事物', exact=True).click()
    expect(page.locator('.a-item strong')).to_have_text(['测试设备'])
    page.get_by_role('button', name='事件时间线', exact=True).click()
    expect(page.locator('.a-item strong')).to_have_text(['较晚事件', '较早事件', '无日期事件'])


def test_keyword_search_uses_ranked_details_without_paging(unified):
    page, state, proxy = unified
    state.rows = [memory(1, 'rule', content='星舟规则', condition='仅限测试'),
                  memory(2, 'rule', content='星舟归档'),
                  *[memory(i, 'event', content=f'星舟事件 {i}') for i in range(3, 24)]]
    state.rows[1]['memory']['status'] = 'archived'
    page.goto('/#/memories/service', wait_until='domcontentloaded')
    page.get_by_role('button', name='账户', exact=True).click()
    account = page.get_by_role('dialog', name='账户')
    account.get_by_role('button', name='登录', exact=True).click()
    account.get_by_label('用户名').fill('tester')
    account.get_by_label('密码').fill(PASSWORD)
    account.get_by_role('button', name='登录 WebUI').click()
    account.get_by_role('link', name='查看服务端记忆').click()
    status = page.get_by_role('status')
    expect(status).to_contain_text('共 22 条')
    field = page.get_by_label('搜索服务端记忆')
    field.fill('   ')
    expect(page.get_by_role('button', name='搜索', exact=True)).to_be_disabled()
    before = len(state.calls)
    field.fill('  星舟  ')
    with page.expect_response('**/api/unified/memories/search') as response:
        field.press('Enter')
    expect(status).to_contain_text('显示 20 条匹配记忆')
    assert 'not-for-browser' not in response.value.text()
    assert len(state.calls) == before + 1
    server, path, headers, body = state.calls[-1]
    assert (server, path) == (proxy, '/proxy/test-mem/api/app/memories/search')
    assert headers['Authorization'] == f'Bearer {KEY}' and not headers.get('X-Device-ID')
    assert body == {'query': '星舟', 'mode': 'keyword', 'top_k': 20, 'include_archived': False}
    expect(page.get_by_role('button', name='下一页')).to_have_count(0)
    page.get_by_role('link', name='星舟规则').click()
    expect(page.get_by_role('dialog', name='记忆详情')).to_contain_text('仅限测试')
    assert len(state.calls) == before + 1
    page.keyboard.press('Escape')
    page.get_by_role('button', name='规则', exact=True).click()
    page.get_by_role('button', name='筛选', exact=True).click()
    expect(status).to_contain_text('显示 1 条')
    with page.expect_response('**/api/unified/memories/search?*tier=long'):
        page.get_by_label('记忆层级').select_option('long')
    expect(status).to_contain_text('显示 1 条')
    page.get_by_label('记忆状态').select_option('all')
    expect(status).to_contain_text('显示 2 条')
    expect(page.get_by_role('link', name='星舟归档')).to_be_visible()
    assert state.calls[-1][3] == {**body, 'include_archived': True, 'kinds': ['rule'], 'tiers': ['long']}
    field.fill('无匹配')
    field.press('Enter')
    expect(page.get_by_text('没有匹配的服务端记忆。')).to_be_visible()
    state.search_code = 900002
    field.fill('星舟')
    field.press('Enter')
    expect(page.get_by_role('alert')).to_contain_text('900002')
    expect(page.locator('.a-item')).to_have_count(0)
    state.search_code = 0
    state.rows[0]['detail']['memory_id'] = 'wrong'
    page.get_by_role('button', name='重新读取').click()
    expect(page.get_by_role('alert')).to_contain_text('HTTP 502')
    state.rows[0]['detail']['memory_id'] = state.rows[0]['memory']['id']
    page.get_by_role('button', name='清空搜索').click()
    expect(status).to_contain_text('共 1 条 · 第 1 页')
    expect(field).to_have_value('')
    assert state.calls[-2][1].endswith('status=active&page=1&limit=20&kind=rule&tier=long')


def test_switching_search_mode_preserves_filters_and_handles_model_errors(unified):
    page, state, proxy = unified
    row = memory(1, 'rule', content='星舟归档规则')
    row['memory']['status'] = 'archived'
    state.rows = [row]
    page.goto('/#/memories/service', wait_until='domcontentloaded')
    page.get_by_role('button', name='账户', exact=True).click()
    account = page.get_by_role('dialog', name='账户')
    account.get_by_role('button', name='登录', exact=True).click()
    account.get_by_label('用户名').fill('tester')
    account.get_by_label('密码').fill(PASSWORD)
    account.get_by_role('button', name='登录 WebUI').click()
    account.get_by_role('link', name='查看服务端记忆').click()
    field = page.get_by_label('搜索服务端记忆')
    mode = page.get_by_label('搜索方式')
    expect(mode).to_have_value('keyword')
    field.fill('星舟')
    mode.select_option('vector')
    expect(field).to_have_value('星舟')
    assert not any(path.endswith('/search') for _, path, *_ in state.calls)
    field.press('Enter')
    expect(page.get_by_role('status')).to_contain_text('显示 0 条')
    page.get_by_role('button', name='规则', exact=True).click()
    page.get_by_role('button', name='筛选', exact=True).click()
    page.get_by_label('记忆层级').select_option('long')
    page.get_by_label('记忆状态').select_option('all')
    expect(page.get_by_role('link', name='星舟归档规则')).to_be_visible()

    def searches():
        return [body for server, path, _, body in state.calls
                if server is proxy and path == '/proxy/test-mem/api/app/memories/search']

    expected = {'query': '星舟', 'mode': 'vector', 'top_k': 20, 'include_archived': True,
                'kinds': ['rule'], 'tiers': ['long']}
    assert searches()[-1] == expected
    state.search_code = 900002
    state.search_error = {'stage': 'embedding', 'internal': 'private-model-error'}
    before = len(searches())
    with page.expect_response('**/api/unified/memories/search?*') as response:
        mode.select_option('hybrid')
    expect(page.get_by_role('alert')).to_contain_text('模型暂不可用')
    assert 'private-model-error' not in response.value.text()
    expect(page.locator('.a-item')).to_have_count(0)
    expect(field).to_have_value('星舟')
    expected['mode'] = 'hybrid'
    assert searches()[before:] == [expected]

    for code, status in ((900003, 200), (-1, 504)):
        state.search_code, state.search_status = code, status
        page.get_by_role('button', name='重新读取').click()
        expect(page.get_by_role('alert')).to_contain_text('搜索超时')
        assert searches()[-1] == expected

    before = len(searches())
    response = page.request.post('/api/unified/memories/search', data={
        'query': '星舟', 'mode': 'unsupported',
    }, headers={'X-Icarus-WebUI': '1', 'Origin': page.url.split('/#')[0]})
    assert response.status == 400
    assert response.json()['code'] == 100001
    assert len(searches()) == before


def open_service(page):
    page.set_default_timeout(30000)
    page.goto('/#/memories/service', wait_until='domcontentloaded')
    page.get_by_role('button', name='账户', exact=True).click()
    account = page.get_by_role('dialog', name='账户')
    account.get_by_role('button', name='登录', exact=True).click()
    account.get_by_label('用户名').fill('tester')
    account.get_by_label('密码').fill(PASSWORD)
    account.get_by_role('button', name='登录 WebUI').click()
    account.get_by_role('link', name='查看服务端记忆').click()


def open_create(page):
    open_service(page)
    page.get_by_role('button', name='新增记忆').click()
    return page.get_by_role('dialog', name='新增记忆')


def test_register_update_and_remove_service(unified):
    page, state, _ = unified
    open_service(page)
    page.goto('/#/activity/connect')
    form = page.locator('form.activity-form')
    form.get_by_label('服务名称').fill('test-service_2')
    with page.expect_response('**/api/unified/services') as registration:
        form.get_by_role('button', name='注册服务').click()
    assert registration.value.headers['cache-control'] == 'no-store'
    expect(page.get_by_label('service_key')).to_have_value('sk_one_time_registration')
    page.get_by_role('link', name='查看服务详情').click()
    expect(page.get_by_label('service_key')).to_have_count(0)
    page.get_by_role('button', name='管理服务').click()
    form.get_by_label('服务名称').fill('test-service-renamed')
    form.get_by_role('button', name='保存服务').click()
    expect(page.get_by_role('heading', name='test-service-renamed')).to_be_visible()
    assert any(path == f'/services/{MANAGED_ID}' and body == {'service_name': 'test-service-renamed'}
               for _, path, _, body in state.calls)
    page.get_by_role('button', name='管理服务').click()
    form.get_by_role('button', name='移除服务', exact=True).click()
    assert state.managed_service is not None
    form.get_by_role('button', name='确认移除').click()
    expect(page.get_by_role('heading', name='服务状态')).to_be_visible()
    assert state.managed_service is None


def test_reset_service_credentials(unified):
    page, state, _ = unified
    state.managed_service = {**state.webui_service, 'service_id': MANAGED_ID,
                             'service_name': 'reset-fixture', 'allow_agent_control': True}
    open_service(page)
    page.goto(f'/#/activity/services?id={MANAGED_ID}')
    upstream = f'/services/{MANAGED_ID}/keys/reset'
    path = '/api/unified' + upstream

    def calls():
        return [(headers, body) for _, target, headers, body in state.calls if target == upstream]

    for count, (kind, prefix) in enumerate((('service', 'sk'), ('user', 'uk'), ('agent', 'ak'))):
        page.get_by_role('button', name='管理服务').click()
        page.get_by_role('button', name='重置凭据').click()
        page.get_by_label('凭据类型').select_option(kind)
        assert len(calls()) == count
        with page.expect_response('**' + path) as response:
            page.get_by_role('button', name='确认重置').click()
        assert response.value.headers['cache-control'] == 'no-store'
        assert response.value.json()['data'] == {'key': f'{prefix}_one_time_reset'}
        headers, payload = calls()[-1]
        assert payload == {'key_type': kind}
        assert headers['Authorization'] == f'Bearer {KEY}' and not headers.get('Cookie')
        field = page.get_by_label(f'{kind}_key')
        expect(field).to_have_value(f'{prefix}_one_time_reset')
        page.get_by_role('button', name='返回服务详情').click()
        expect(field).to_have_count(0)

    headers = {'X-Icarus-WebUI': '1', 'Origin': page.url.split('/#')[0]}
    for url, body in ((path, {'key_type': 'invalid'}), (path, {'key_type': 'user', 'extra': True}),
                      (path + '?extra=1', {'key_type': 'user'})):
        assert page.request.post(url, headers=headers, data=body).status == 400
    assert len(calls()) == 3

    page.get_by_role('button', name='管理服务').click()
    page.get_by_role('button', name='重置凭据').click()
    page.get_by_label('凭据类型').select_option('agent')
    state.reset_code = 300003
    page.get_by_role('button', name='确认重置').click()
    expect(page.get_by_role('alert')).to_contain_text('后端拒绝了重置')
    state.reset_code = 900003
    page.get_by_role('button', name='确认重置').click()
    expect(page.get_by_role('alert')).to_contain_text('旧凭据可能已失效')
    expect(page.get_by_role('button', name='确认重置')).to_have_count(0)


def test_create_edit_and_delete_topic(unified):
    page, state, _ = unified
    open_service(page)
    page.goto('/#/memories/service/topics')
    page.get_by_role('button', name='新建主题').click()
    page.get_by_label('主题名称').fill('临时主题')
    page.get_by_role('button', name='保存主题').click()
    assert state.topic is None
    page.get_by_label('主题说明').fill('管理说明')
    page.get_by_role('button', name='保存主题').click()
    row = page.locator('.a-topic-row').filter(has_text='管理说明')
    expect(row).to_contain_text('临时主题')
    row.get_by_role('button', name='编辑主题').click()
    page.get_by_label('主题名称').fill('更新后的主题')
    page.get_by_role('button', name='保存主题').click()
    expect(row).to_contain_text('更新后的主题')
    shortcut = page.get_by_role('navigation', name='记忆导航').get_by_role('link', name='更新后的主题')
    expect(shortcut).to_be_visible()
    assert any(path == f'{TOPIC_PATH}/{MANAGED_ID}' and body == {'name': '更新后的主题'}
               for _, path, _, body in state.calls)
    row.get_by_role('button', name='删除主题').click()
    assert state.topic is not None
    page.get_by_role('button', name='确认删除主题').click()
    expect(row).to_have_count(0)
    expect(page.get_by_role('status')).to_contain_text('共 1 个主题')
    assert state.topic['status'] == 'deleted'
    expect(shortcut).to_have_count(0)
    page.get_by_role('link', name='主题回收站').click()
    expect(page.get_by_text('更新后的主题')).to_be_visible()
    page.get_by_role('button', name='恢复主题').click()
    page.get_by_role('button', name='确认恢复为活跃').click()
    expect(page.get_by_text('主题已恢复为活跃，原有关系保持解除。')).to_be_visible()
    assert state.topic['status'] == 'active'
    expect(shortcut).to_be_visible()

    page.goto('/#/memories/service/topics')
    row.get_by_role('button', name='删除主题').click()
    page.get_by_role('button', name='确认删除主题').click()
    expect(row).to_have_count(0)
    page.get_by_role('link', name='主题回收站').click()
    page.get_by_role('checkbox', name=f'选择主题 更新后的主题 {MANAGED_ID}').check()
    page.get_by_role('button', name='永久删除所选（1）').click()
    assert state.topic['status'] == 'deleted'
    page.get_by_role('button', name='确认永久删除', exact=True).click()
    expect(page.get_by_text('已永久删除 1 条主题。')).to_be_visible()
    assert state.topic is None


def test_permanently_delete_selected_trash_memories(unified):
    page, state, _ = unified
    state.rows = [memory(i, 'event', content=f'回收记录 {i}') for i in range(1, 5)]
    for row in state.rows[:3]:
        row['memory']['status'] = 'deleted'
    open_service(page)
    page.goto('/#/memories/service/trash')
    ids = [row['memory']['id'] for row in state.rows]
    mixed = page.request.post('/api/unified/memories/write', data={
        'kind': 'memory-lifecycle', 'action': 'hard-delete', 'ids': [ids[0], ids[-1]], 'page': '1',
    }, headers={'X-Icarus-WebUI': '1', 'Origin': page.url.split('/#')[0]})
    assert mixed.json()['data']['outcome'] == 'rejected'
    assert not any(target.endswith('/hard') for _, target, _, _ in state.calls)
    for key in ids[:2]:
        page.get_by_role('checkbox', name=f'选择记忆 {key}').check()
    page.get_by_role('button', name='永久删除所选（2）').click()
    confirmation = page.get_by_role('region', name='确认永久删除')
    expect(confirmation).to_contain_text(ids[0])
    expect(confirmation).to_contain_text(ids[1])
    assert len(state.rows) == 4
    confirmation.get_by_role('button', name='确认永久删除', exact=True).click()
    expect(page.get_by_text('已永久删除 2 条记忆。')).to_be_visible()
    assert [row['memory']['id'] for row in state.rows] == ids[2:]
    assert any(target.endswith('/memories/batch/hard') and body == {'ids': ids[:2]}
               for _, target, _, body in state.calls)


def open_writer(page):
    editor = open_create(page)
    editor.get_by_label('记录类型').select_option('rule')
    editor.get_by_label('内容').fill('联调规则')
    editor.get_by_label('适用条件').fill('模拟测试')
    editor.get_by_label('重要度').fill('0')
    editor.get_by_label('来源可信度').fill('1')
    return editor


def test_write_rule_edit_archive_restore(unified):
    page, state, *_ = unified
    editor = open_writer(page)
    with page.expect_response('**/api/unified/memories/write') as response:
        editor.get_by_text('保存记忆').click()
    assert 'not-for-browser' not in response.value.text()
    key = state.rows[0]['memory']['id']
    path = '/proxy/test-mem/api/app/rules'
    assert state.writes == [('POST', path, {'content': '联调规则', 'condition': '模拟测试',
        'importance': 0, 'source_trust': 1, 'source': 'manual', 'decay_days': None})]
    detail = page.get_by_role('dialog', name='记忆详情')
    expect(detail).to_contain_text(key)
    detail.get_by_text('编辑记忆').click()
    page.get_by_label('适用条件').fill('')
    page.get_by_text('保存记忆').click()
    expect(detail).to_be_visible()
    expect(detail).not_to_contain_text('模拟测试')
    for action, after in [('归档记忆', '恢复记忆'), ('恢复记忆', '归档记忆')]:
        detail.get_by_text(action).click()
        page.get_by_text('确认' + action).click()
        expect(detail.get_by_text(after)).to_be_visible()
        page.reload()
        expect(detail).to_contain_text(key)
    assert state.writes[1:] == [('PATCH', path + '/' + key, changes) for changes in (
        {'condition': None}, {'status': 'archived'}, {'status': 'active'})]
    before = len(state.calls)
    for change in [{'status': 'deleted'}, {'status': 'active', 'content': 'x'},
                   {'embedding': [0]}, {'time_text': 'x'}, {'content': '   '}]:
        assert page.evaluate('''async body => (await fetch('/api/unified/memories/write', {
          method:'POST',headers:{'X-Icarus-WebUI':'1','Content-Type':'application/json'},
          body:JSON.stringify(body)})).status''', {'kind': 'rule', 'id': key, 'changes': change}) == 400
    assert len(state.calls) == before


@pytest.mark.parametrize('failure', ['graph', 'unknown', 'readback', 'disconnect'])
def test_write_preserves_draft_and_never_replays(unified, failure):
    page, state, *_ = unified
    editor = open_writer(page)
    key = memory(99, 'rule')['memory']['id']
    state.failure = {'outcome': 'rolled_back'}
    editor.get_by_text('保存记忆').click()
    expect(editor.get_by_role('alert')).to_contain_text('已回滚')
    state.failure = None
    if failure == 'disconnect':
        state.failure = 'disconnect'
    elif failure == 'readback':
        state.batch_code = 200001
    else:
        state.failure = {'outcome': 'unknown', 'ids': [key], 'internal': 'hidden-error'}
        if failure == 'graph':
            state.failure = {'pg_outcome': 'committed', 'graph_outcome': 'unknown',
                             'memory_ids': [key], 'internal': 'hidden-error'}
    with page.expect_response('**/api/unified/memories/write') as response:
        editor.get_by_text('保存记忆').click()
    assert 'hidden-error' not in response.value.text()
    expect(editor.get_by_role('alert')).to_contain_text(
        {'graph': '数据库已保存', 'unknown': '提交结果未知', 'readback': '回读未能核实',
         'disconnect': '提交结果未知'}[failure])
    if failure != 'disconnect':
        expect(editor).to_contain_text(key)
    expect(editor.get_by_label('内容')).to_have_value('联调规则')
    expect(editor.get_by_text('保存记忆')).to_have_count(0)
    state.batch_code = 0
    state.rows = [memory(99, 'rule', content='联调规则', condition='模拟测试')]
    editor.get_by_text('只读核对').click()
    expect(editor).to_contain_text('已读到匹配记录')
    assert len(state.writes) == 2
    editor.get_by_text('取消').click()
    expect(page.get_by_role('dialog', name='放弃未保存的修改？')).to_be_visible()


def test_write_event_edit_keeps_time_range(unified):
    page, state, *_ = unified
    state.rows = [memory(5, 'event', time_range='原时间范围', content='模拟事件')]
    editor = open_writer(page)
    editor.get_by_text('取消').click()
    page.get_by_role('button', name='放弃', exact=True).click()
    page.get_by_role('link', name='模拟事件').click()
    page.get_by_role('button', name='编辑记忆').click()
    expect(page.get_by_label('时间描述')).to_have_value('')
    page.get_by_role('dialog', name='编辑记忆').get_by_label('内容').fill('修改事件')
    page.get_by_text('保存记忆').click()
    expect(page.get_by_role('dialog', name='记忆详情')).to_contain_text('原时间范围')
    assert state.writes == [('PATCH', '/proxy/test-mem/api/app/events/' + state.rows[0]['memory']['id'],
                             {'content': '修改事件'})]


@pytest.mark.parametrize('kind', ['entity', 'attribute'])
def test_write_entity_and_attribute(unified, kind):
    page, state, *_ = unified
    attr = kind == 'attribute'
    editor = open_create(page)
    editor.get_by_label('记录类型').select_option(kind)
    name_label = '属性名称' if attr else '实体名称'
    value_label = '属性值' if attr else '实体类型'
    name = '所属港口' if attr else '云帆号'
    value = '东港' if attr else '模拟船只'
    editor.get_by_label(name_label).fill(f' {name} ')
    editor.get_by_label(value_label, exact=True).fill(value)
    editor.get_by_label('重要度').fill('0.8')
    editor.get_by_label('来源可信度').fill('1')
    if attr:
        expect(editor).to_contain_text('不会自动关联实体')
    editor.get_by_text('保存记忆').click()
    detail = page.get_by_role('dialog', name='记忆详情')
    expect(detail.get_by_role('heading', name=name)).to_be_visible()
    expect(detail).to_contain_text(value)
    key = state.rows[0]['memory']['id']
    path = '/proxy/test-mem/api/app/entities'
    payload = {'attr_key': name, 'attr_value': value} if attr else {
        'name': name, 'entity_type': value}
    assert state.writes == [('POST', path, {
        **payload, 'node_type': kind, 'tier': 'long', 'importance': 0.8,
        'source_trust': 1, 'source': 'manual', 'decay_days': None,
    })]

    detail.get_by_text('编辑记忆').click()
    editor = page.get_by_role('dialog', name='编辑记忆')
    if attr:
        editor.get_by_label(value_label, exact=True).fill('西港')
        state.failure = {'stage': 'embedding', 'outcome': 'not_applied'}
        editor.get_by_text('保存记忆').click()
        expect(editor.get_by_role('alert')).to_contain_text('向量生成失败')
        expect(editor.get_by_label(value_label, exact=True)).to_have_value('西港')
        state.failure = None
        editor.get_by_text('保存记忆').click()
        expect(detail).to_contain_text('西港')
        detail.get_by_text('编辑记忆').click()
        editor.get_by_label('属性值格式').select_option('json')
        editor.get_by_label(value_label, exact=True).fill('1e999')
        editor.get_by_text('保存记忆').click()
        expect(editor.get_by_role('alert')).to_contain_text('有效的 JSON')
        assert len(state.writes) == 3
        editor.get_by_label(value_label, exact=True).fill('{"open":false,"flag":null,"ports":["西港",0]}')
        editor.get_by_text('保存记忆').click()
        expect(detail).to_contain_text('"open":false')
        detail.get_by_text('编辑记忆').click()
        expect(editor.get_by_label('属性值格式')).to_have_value('json')
    editor.get_by_label(name_label).fill(name + '（更新）')
    editor.get_by_text('保存记忆').click()
    expect(detail.get_by_role('heading', name=name + '（更新）')).to_be_visible()
    for action, after in [('归档记忆', '恢复记忆'), ('恢复记忆', '归档记忆')]:
        detail.get_by_text(action).click()
        page.get_by_text('确认' + action).click()
        expect(detail.get_by_text(after)).to_be_visible()
        page.reload()
        expect(detail).to_contain_text(key)
    expected = (
        [{'attr_value': '西港'}] * 2
        + [{'attr_value': {'open': False, 'flag': None, 'ports': ['西港', 0]}}]
        if attr else []
    )
    expected += [{'attr_key' if attr else 'name': name + '（更新）'},
                 {'status': 'archived'}, {'status': 'active'}]
    assert state.writes[1:] == [('PATCH', path + '/' + key, change) for change in expected]


def test_attribute_failed_readback_can_only_verify(unified):
    page, state, *_ = unified
    editor = open_create(page)
    editor.get_by_label('记录类型').select_option('attribute')
    editor.get_by_label('属性名称').fill('模拟开放状态')
    editor.get_by_label('属性值格式').select_option('json')
    editor.get_by_label('属性值', exact=True).fill('null')
    editor.get_by_label('重要度').fill('0')
    editor.get_by_label('来源可信度').fill('1')
    state.batch_code = 200001
    editor.get_by_text('保存记忆').click()
    expect(editor.get_by_role('alert')).to_contain_text('回读未能核实')
    expect(editor.get_by_label('属性值', exact=True)).to_have_value('null')
    expect(editor.get_by_text('保存记忆')).to_have_count(0)
    assert 'attr_value' in state.writes[0][2] and state.writes[0][2]['attr_value'] is None
    state.batch_code = 0
    editor.get_by_text('只读核对').click()
    expect(editor.get_by_role('status')).to_contain_text('已读到匹配记录')
    assert len(state.writes) == 1


@pytest.mark.parametrize('uncertain', [False, True])
def test_manage_entity_attribute_links(unified, uncertain):
    page, state, proxy = unified
    owner = memory(1, 'entity', node_type='entity', name='云帆号', entity_type='船')
    attr = memory(2, 'entity', node_type='attribute', attr_key='所属港口', attr_value='西港')
    wrong = memory(3, 'entity', node_type='entity', name='所属港口同名实体', entity_type='港')
    state.rows = [owner, attr, wrong]
    state.link_uncertain = uncertain
    owner_id, attr_id, wrong_id = [row['memory']['id'] for row in state.rows]
    state.links = [{
        'id': memory(800, 'entity')['memory']['id'], 'from_kind': 'memory', 'to_kind': 'memory',
        'from_ref': owner_id, 'to_ref': attr_id, 'status': 'active', 'category': 'related',
    }]
    open_service(page)
    page.get_by_role('link', name='云帆号', exact=False).click()
    detail = page.get_by_role('dialog', name='记忆详情')
    expect(detail).to_contain_text('还没有关联属性')
    search = detail.get_by_role('textbox', name='搜索已有属性')
    search.fill('所属港口')
    search.press('Enter')
    select = detail.get_by_label('选择已有属性')
    expect(select).not_to_contain_text('同名实体')
    assert [body.get('entity_view') for _, path, _, body in state.calls
            if path.endswith('/memories/search')] == ['attribute']
    select.select_option(attr_id)
    detail.get_by_role('button', name='关联所选属性').click()
    if uncertain:
        expect(detail.get_by_role('alert')).to_contain_text('图同步未确认')
        expect(detail.get_by_role('button', name='关联所选属性')).to_have_count(0)
    else:
        expect(detail.get_by_role('status', name='')).to_contain_text('属性已关联')
    expect(detail.get_by_role('listitem')).to_contain_text('所属港口：西港')
    assert [body for server, path, _, body in state.calls
            if server is proxy and path == '/proxy/test-mem/api/app/links'] == [{
        'from_kind': 'memory', 'from_ref': owner_id, 'to_kind': 'memory', 'to_ref': attr_id,
        'category': 'attribute', 'description': '实体属性', 'source': 'manual',
    }]
    page.reload()
    expect(detail.get_by_role('listitem')).to_contain_text('所属港口：西港')

    # Neither a caller-provided edge ID nor an entity target can be used to mutate edges.
    for extra in ({'attributeId': wrong_id}, {'linkId': state.links[0]['id']}):
        response = page.request.post('/api/unified/memories/write', data={
            'kind': 'attribute-link', 'action': 'detach', 'entityId': owner_id,
            'attributeId': attr_id, **extra,
        }, headers={'X-Icarus-WebUI': '1', 'Origin': page.url.split('/#')[0]})
        assert response.json()['data']['outcome'] == 'rejected'
    assert state.links[0]['status'] == state.links[1]['status'] == 'active'

    detail.get_by_role('button', name='解除关联：所属港口').click()
    expect(detail).to_contain_text('不会删除属性记录')
    detail.get_by_role('button', name='确认解除关联').click()
    expect(detail).to_contain_text('还没有关联属性')
    page.reload()
    expect(detail).to_contain_text('还没有关联属性')
    assert state.links[0]['status'] == 'active'
    assert state.links[1]['status'] == 'deleted'
    assert attr['memory']['status'] == 'active'


def test_knowledge_content_lazy_read_archived_and_retry(unified):
    page, state, proxy = unified
    item = memory(7, 'knowledge', title='实验航线手册', description='独立摘要',
                  document_path='not-for-browser')
    item['memory']['status'] = 'archived'
    state.rows = [item]
    state.content = '# 正文\n<img src="https://invalid.test" onerror="alert(1)">'
    state.content_error = True
    open_service(page)
    page.get_by_role('button', name='筛选', exact=True).click()
    page.get_by_label('记忆状态').select_option('archived')
    page.get_by_role('link', name='实验航线手册', exact=False).click()
    detail = page.get_by_role('dialog', name='记忆详情')
    expect(detail).to_contain_text('独立摘要')
    assert not [p for _, p, *_ in state.calls if '/content?' in p]
    detail.get_by_role('button', name='阅读正文').click()
    expect(detail.get_by_role('alert')).to_contain_text('文档存储异常')
    expect(detail).not_to_contain_text('not-for-browser')
    state.content_error = False
    with page.expect_response('**/api/unified/memories/detail?*') as pending:
        detail.get_by_role('button', name='重新读取正文').click()
    expect(detail.get_by_role('heading', name='正文', exact=True)).to_be_visible()
    expect(detail.locator('.kb-prose img')).to_have_count(0)
    detail.get_by_role('button', name='查看原文').click()
    expect(detail.locator('pre')).to_have_text(state.content)
    expect(detail.locator('pre img')).to_have_count(0)
    assert pending.value.json() == {'code': 0, 'data': {'content': state.content}}
    assert pending.value.headers['cache-control'] == 'no-store'
    assert [p for s, p, *_ in state.calls if s is proxy and '/content?' in p] == [
        f"/proxy/test-mem/api/app/knowledge/{item['memory']['id']}/content?include_archived=true"
    ] * 2
    expect(detail.get_by_role('button', name='编辑记忆')).to_have_count(0)


def test_write_route_is_opt_in():
    script = '''
        import { createServer } from 'node:http';
        import { createUnifiedApi } from './server/unified.mjs';
        const api = createUnifiedApi({
          ICARUS_SERVICE_MANAGER_ENDPOINT:'http://127.0.0.1:9',
          ICARUS_SERVICE_USER_KEY:'uk_fixture', ICARUS_MEMORY_TARGET:'mem',
          ICARUS_LOCAL_LOGIN_USERNAME:'tester', ICARUS_LOCAL_LOGIN_PASSWORD:'fixture-password-1234',
        });
        const server = createServer(api);
        await new Promise((done) => server.listen(0, '127.0.0.1', done));
        try {
          const origin = 'http://127.0.0.1:' + server.address().port;
          const headers = {origin, 'x-icarus-webui':'1', 'content-type':'application/json'};
          const login = await fetch(origin + '/api/unified/login', {
            method:'POST', headers,
            body:JSON.stringify({username:'tester', password:'fixture-password-1234'}),
          });
          const result = await fetch(origin + '/api/unified/memories/write', {
            method:'POST', headers:{...headers, cookie:login.headers.get('set-cookie').split(';')[0]},
            body:'{}',
          });
          console.log(result.status);
        } finally {
          server.close();
        }
    '''
    assert subprocess.check_output(['node', '--input-type=module', '-e', script],
                                   cwd=ROOT, text=True).strip() == '404'
