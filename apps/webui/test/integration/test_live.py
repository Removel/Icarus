"""Opt-in checks against running backends; create only uniquely named test data."""

import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import time
from urllib.parse import urlencode
from urllib.request import urlopen
from uuid import uuid4

import pytest
from playwright.sync_api import expect


pytestmark = pytest.mark.skipif(
    os.environ.get('WEBUI_LIVE_TESTS') != '1', reason='Set WEBUI_LIVE_TESTS=1 for real backends'
)
ROOT = Path(__file__).resolve().parents[2]
REPO = ROOT.parents[1]


@pytest.fixture(scope='module')
def live_env():
    sys.path.insert(0, str(REPO))
    from cli.config import load_config

    cfg = load_config(REPO)
    keys = cfg.data / 'secrets.json'
    env = cfg.environment('webui', json.loads(keys.read_text())) if keys.exists() else {}
    return {**env, **os.environ}


@pytest.fixture(scope='module')
def live_origin(live_env):
    if os.environ.get('WEBUI_LIVE_URL'):
        yield os.environ['WEBUI_LIVE_URL'], os.environ['WEBUI_LIVE_PASSWORD']
        return
    env = live_env.copy()
    with socket.socket() as candidate:
        candidate.bind(('127.0.0.1', 0))
        port = candidate.getsockname()[1]
    origin = f'http://127.0.0.1:{port}'
    password = uuid4().hex
    env.update(ICARUS_WEBUI_HOST='127.0.0.1', ICARUS_WEBUI_PORT=str(port),
               ICARUS_WEBUI_ORIGIN=origin, ICARUS_WEBUI_USER='live-test',
               ICARUS_WEBUI_PASSWORD=password)
    process = subprocess.Popen(['node', 'server/index.mjs'], cwd=ROOT, env=env,
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        for _ in range(100):
            assert process.poll() is None, 'Production entry exited'
            try:
                with urlopen(origin + '/health', timeout=1) as response:
                    if response.status == 200:
                        break
            except OSError:
                time.sleep(.05)
        else:
            pytest.fail('Production entry did not start')
        yield origin, password
    finally:
        process.terminate()
        process.wait(timeout=10)


@pytest.fixture
def live(browser, live_origin):
    origin, password = live_origin
    context = browser.new_context(
        http_credentials={'username': 'live-test', 'password': password},
        extra_http_headers={'Origin': origin},
    )
    context.set_default_timeout(15000)
    try:
        yield context, origin
    finally:
        context.close()


@pytest.fixture
def live_unified(live, live_env):
    context, origin = live
    response = context.request.post(origin + '/api/unified/login',
        headers={'X-Icarus-WebUI': '1', 'Origin': origin},
        data={'username': live_env['ICARUS_LOCAL_LOGIN_USERNAME'],
              'password': live_env['ICARUS_LOCAL_LOGIN_PASSWORD']})
    assert response.ok and response.json()['code'] == 0
    return context, origin


@pytest.fixture
def chat_workspace(live_unified):
    context, origin = live_unified
    workspace = os.environ.get('WEBUI_LIVE_WORKSPACE')
    if not workspace:
        pytest.skip('Set WEBUI_LIVE_WORKSPACE to the dedicated Agent acceptance workspace')
    session = context.request.get(origin + '/api/unified/session', headers={'X-Icarus-WebUI': '1', 'Origin': origin})
    assert session.json()['data'].get('workspace') == workspace, 'Use the workspace configured for event delivery'
    page = context.new_page()
    created = set()

    def on_frame(data):
        rpc = json.loads(data)
        if rpc.get('method') == 'session.create':
            created.add(rpc['params']['session_id'])

    page.on('websocket', lambda socket: socket.on('framesent', on_frame))
    yield page, origin + '/#/chat?' + urlencode({'workspace': workspace})
    # The Agent's workspace is fixed. Only delete sessions created by this test.
    for session_id in created:
        page.goto('about:blank')
        page.goto(origin + '/#/chat?' + urlencode({'workspace': workspace, 'session': session_id}))
        active = page.locator('.chat-session[aria-current=page]')
        expect(active).to_be_enabled(timeout=30000)
        active.hover()
        assert page.evaluate("id => new URLSearchParams(location.hash.split('?')[1]).get('session') === id", session_id)
        page.locator('.session-item.active .row-actions button').click()
        page.get_by_role('menuitem', name='删除会话：').click()
        dialog = page.get_by_role('dialog', name='删除这段对话？', exact=True)
        dialog.get_by_role('button', name='删除', exact=True).click()
        expect(dialog).to_have_count(0)
        page.wait_for_function("id => new URLSearchParams(location.hash.split('?')[1]).get('session') !== id", arg=session_id)


def test_real_unified_reads_and_agent_rpc(live_unified):
    context, origin = live_unified
    page = context.new_page()
    page.goto(origin + '/#/activity/feed')
    assert page.evaluate('''async () => {
      const headers = {'X-Icarus-WebUI': '1'};
      for (const path of ['services', 'events?page=1&page_size=1', 'memories']) {
        const response = await fetch('/api/unified/' + path, {headers});
        if (!response.ok || (await response.json()).code !== 0) return false;
      }
      return true;
    }''')
    state = page.evaluate('''() => new Promise((resolve, reject) => {
      const url = new URL('/api/unified/agent/rpc', location.href);
      url.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
      const socket = new WebSocket(url);
      const timer = setTimeout(() => { socket.close(); reject(Error('Agent timed out')); }, 8000);
      socket.onopen = () => socket.send(JSON.stringify({
        jsonrpc: '2.0', id: 1, method: 'runtime.get_status', params: {},
      }));
      socket.onerror = () => { clearTimeout(timer); reject(Error('Agent connection failed')); };
      socket.onmessage = ({data}) => {
        clearTimeout(timer);
        socket.close();
        resolve(JSON.parse(data).result?.status);
      };
    })''')
    assert state == 'ready'


@pytest.mark.skipif(os.environ.get('WEBUI_LIVE_MODEL') != '1', reason='Set WEBUI_LIVE_MODEL=1 to invoke the configured model')
def test_real_gateway_model_history_reconnect_and_cancel(chat_workspace):
    page, chat_url = chat_workspace
    page.add_init_script('''
      window.liveSockets = [];
      const Original = window.WebSocket;
      window.WebSocket = class extends Original {
        constructor(...args) { super(...args); window.liveSockets.push(this); }
      };
    ''')
    page.goto(chat_url)
    expect(page.get_by_role('status', name='Agent 已连接', exact=True)).to_be_visible(timeout=60000)
    page.get_by_role('button', name='新建会话').click()
    editor = page.get_by_role('textbox', name='发送消息')
    expect(editor).to_be_visible(timeout=60000)
    editor.fill('仅回复 ICARUS_LIVE_OK。不要调用工具，不记录记忆。')
    page.get_by_role('button', name='发送', exact=True).click()
    expect(page.locator('.chat-assistant')).to_contain_text('ICARUS_LIVE_OK', timeout=180000)
    expect(page.get_by_role('button', name='停止执行')).to_have_count(0, timeout=60000)
    heading = page.locator('.chat-conversation-heading h2')
    expect(heading).not_to_have_text('仅回复 ICARUS_LIVE_OK。不要调用工具，不记录记忆。', timeout=30000)
    generated_title = heading.inner_text()
    assert generated_title and len(generated_title) <= 80
    page.reload()
    expect(page.locator('.chat-assistant')).to_contain_text('ICARUS_LIVE_OK', timeout=60000)
    expect(heading).to_have_text(generated_title)
    page.evaluate('window.liveSockets.at(-1).close()')
    expect(page.get_by_role('alert')).to_contain_text('连接已断开')
    expect(page.get_by_role('status', name='Agent 已连接', exact=True)).to_be_visible(timeout=30000)
    expect(page.locator('.chat-assistant')).to_contain_text('ICARUS_LIVE_OK')
    editor.fill('请逐条列出一百种动物。不要调用工具，不记录记忆。')
    page.get_by_role('button', name='发送', exact=True).click()
    page.get_by_role('button', name='停止执行').click(timeout=30000)
    expect(page.get_by_role('button', name='停止执行')).to_have_count(0, timeout=60000)


@pytest.mark.skipif(os.environ.get('WEBUI_LIVE_MODEL') != '1', reason='Set WEBUI_LIVE_MODEL=1 to invoke the configured model')
def test_real_gateway_queue_and_steer(chat_workspace):
    page, chat_url = chat_workspace
    page.add_init_script('''
        window.chatOperations = [];
        const fetchRequest = window.fetch.bind(window);
        window.fetch = (url, init) => {
            if (url === '/api/unified/events' && init?.method === 'POST')
                window.chatOperations.push({kind: 'chat', params: JSON.parse(init.body)});
            return fetchRequest(url, init);
        };
        const Original = window.WebSocket;
        window.WebSocket = class extends Original {
            constructor(...args) {
                super(...args);
                this.addEventListener('message', event => {
                    const value = JSON.parse(event.data);
                    if (value.method === 'runtime.update' && value.params.type === 'task.finished')
                        window.chatOperations.push({kind: 'finished', task: value.params.task_id});
                });
            }
            send(raw) {
                const value = JSON.parse(raw);
                if (['session.submit', 'session.steer'].includes(value.method))
                    window.chatOperations.push({kind: value.method, params: value.params});
                super.send(raw);
            }
        };
    ''')
    page.goto(chat_url)
    expect(page.get_by_role('status', name='Agent 已连接', exact=True)).to_be_visible(timeout=30000)
    page.get_by_role('button', name='新建会话').click()
    editor = page.get_by_role('textbox', name='发送消息')
    expect(editor).to_be_enabled(timeout=30000)
    try:
        editor.fill('仅回复 ICARUS_QUEUE_FIRST。不要调用工具，不记录记忆。')
        editor.press('Enter')
        editor.fill('仅回复 ICARUS_QUEUE_SECOND。不要调用工具，不记录记忆。')
        editor.press('Enter')
        expect(page.locator('.chat-queue li')).to_have_count(1, timeout=1000)
        editor.fill('补充：第一条仍只回复 ICARUS_QUEUE_FIRST，不调用工具，不记录记忆。')
        steer = page.get_by_role('button', name='引导当前任务', exact=True)
        expect(steer).to_be_enabled(timeout=60000)
        steer.click()
        expect(editor).to_have_value('', timeout=30000)
        expect(page.locator('.chat-message-state')).to_contain_text('引导', timeout=30000)
        expect(page.locator('.chat-assistant').last).to_contain_text('ICARUS_QUEUE_SECOND', timeout=180000)
        expect(page.get_by_role('button', name='停止执行')).to_have_count(0, timeout=60000)
        expect(page.locator('.chat-queue')).to_have_count(0)
        operations = page.evaluate('window.chatOperations')
        assert not any(item['kind'] == 'session.submit' for item in operations)
        submissions = [item for item in operations if item['kind'] == 'chat']
        assert all(item['params']['priority'] == 'urgent' for item in submissions)
        assert len(submissions) == 2
        assert submissions[0]['params']['submission_id'] != submissions[1]['params']['submission_id']
        steer_request = next(item for item in operations if item['kind'] == 'session.steer')
        first_finished = next(item for item in operations if item['kind'] == 'finished')
        assert steer_request['params']['task_id'] == first_finished['task']
        assert operations.index(first_finished) < operations.index(submissions[1])
        expect(page.locator('.chat-message-state')).to_have_text('引导已应用')
        expect(page.locator('.chat-user')).to_have_count(3)
        page.reload()
        expect(page.locator('.chat-user')).to_have_count(3, timeout=60000)
        expect(page.locator('.chat-assistant').last).to_contain_text('ICARUS_QUEUE_SECOND')
        expect(page.locator('.chat-message-state')).to_have_text('引导已应用')
    finally:
        while page.get_by_role('button', name='删除待发送消息 1', exact=True).count():
            page.get_by_role('button', name='删除待发送消息 1', exact=True).click()
        editor.fill('')
        stop = page.get_by_role('button', name='停止执行')
        if stop.count():
            stop.click()
            expect(stop).to_have_count(0, timeout=60000)


@pytest.mark.skipif(os.environ.get('WEBUI_LIVE_MODEL') != '1', reason='Set WEBUI_LIVE_MODEL=1 to invoke the configured model')
def test_real_gateway_immediate_message_history_and_early_stop(chat_workspace):
    page, chat_url = chat_workspace
    page.goto(chat_url)
    expect(page.get_by_role('status', name='Agent 已连接', exact=True)).to_be_visible(timeout=60000)
    page.get_by_role('button', name='新建会话').click()
    editor = page.get_by_role('textbox', name='发送消息')
    expect(editor).to_be_enabled(timeout=60000)
    try:
        page.evaluate('''() => {
            window.replyFrames = [];
            new MutationObserver(() => {
                const length = document.querySelector('.chat-assistant .chat-markdown')?.textContent.length || 0;
                if (length > 0 && window.replyFrames.at(-1) !== length) window.replyFrames.push(length);
            }).observe(document.querySelector('.chat-transcript'), {childList: true, subtree: true, characterData: true});
        }''')
        editor.fill('仅回复 ICARUS_IMMEDIATE_OK。不要调用工具，不记录记忆。')
        editor.press('Enter')
        expect(page.locator('.chat-user')).to_have_count(1, timeout=1000)
        expect(page.get_by_text('正在思考中', exact=True)).to_be_visible(timeout=1000)
        page.screenshot(path='test-results/chat-thinking-placeholder.png', full_page=True)
        expect(editor).to_have_value('', timeout=1000)
        expect(editor).to_be_enabled(timeout=1000)
        assert page.get_by_text('发送中…', exact=True).count() == 0
        expect(page.locator('.chat-assistant')).to_contain_text('ICARUS_IMMEDIATE_OK', timeout=180000)
        expect(page.get_by_text('正在思考中', exact=True)).to_have_count(0)
        assert page.evaluate('window.replyFrames.length') > 1, 'Live output should have intermediate presentation frames'
        expect(page.get_by_role('button', name='停止执行')).to_have_count(0, timeout=60000)
        expect(page.locator('.chat-user')).to_have_count(1)
        page.reload()
        expect(page.locator('.chat-assistant')).to_contain_text('ICARUS_IMMEDIATE_OK', timeout=60000)
        expect(page.locator('.chat-user')).to_have_count(1)
        # A new session exercises stopping while the runtime is still loading.
        page.get_by_role('button', name='新建会话').click()
        expect(editor).to_be_enabled(timeout=60000)
        editor.fill('请逐条列出一百种动物。不要调用工具，不记录记忆。')
        editor.press('Enter')
        stop = page.get_by_role('button', name='停止执行')
        expect(stop).to_be_enabled(timeout=1000)
        stop.click()
        expect(stop).to_have_count(0, timeout=60000)
        expect(editor).to_be_enabled()
    finally:
        stop = page.get_by_role('button', name='停止执行')
        if stop.count():
            stop.click()
            expect(stop).to_have_count(0, timeout=60000)
        editor.fill('')


def test_real_gateway_lazy_create_and_delete(live_unified, tmp_path):
    context, origin = live_unified
    page = context.new_page()
    page.goto(origin + '/#/chat?' + urlencode({'workspace': str(tmp_path.resolve())}))
    expect(page.get_by_role('status', name='Agent 已连接', exact=True)).to_be_visible(timeout=30000)
    start = time.monotonic()
    page.get_by_role('button', name='新建会话').click()
    expect(page.get_by_role('textbox', name='发送消息')).to_be_enabled(timeout=30000)
    elapsed = time.monotonic() - start
    assert elapsed < 5, f'Lazy creation took {elapsed:.2f}s'
    row = page.locator('.chat-session-list [aria-current=page]')
    expect(row).to_be_visible()
    row.hover()
    page.get_by_role('button', name='删除会话：新会话', exact=True).click()
    page.get_by_role('dialog', name='删除这段对话？', exact=True).get_by_role('button', name='删除', exact=True).click()
    expect(page.get_by_role('dialog', name='删除这段对话？', exact=True)).to_have_count(0)
    expect(page.get_by_role('textbox', name='发送消息')).to_have_count(0)
    page.reload()
    expect(page.get_by_role('status', name='Agent 已连接', exact=True)).to_be_visible(timeout=30000)
    expect(page.locator('.chat-session')).to_have_count(0)
