from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect

from test.packages.chat_app.test_chat import gateway


TOPIC = '0cfa6204-87cf-47f0-9444-4ede93ce53f4'


def topics(page):
    def read(route):
        params = parse_qs(urlsplit(route.request.url).query)
        assert params['section'] == ['topics']
        items = [{'id': 'da39046f-5a8e-479b-a688-ee0ca11ebc60', 'name': 'personal-' + 'a' * 32, 'description': ''},
                 {'id': TOPIC, 'name': '旅行计划', 'description': '路线与预算'}]
        index = int(params.get('page', ['1'])[0]) - 1
        route.fulfill(json={'code': 0, 'data': {'items': [items[index]], 'total': 2, 'limit': 1}})
    page.route('**/api/unified/memories/detail?*', read)


def test_browse_topic_open_chat_change_and_restore_personal(page):
    topics(page)
    state, _ = gateway(page, sessions=[{'session_id': 'session-1', 'first_user_input': '问候'},
                                    {'session_id': 'second', 'first_user_input': '海边', 'channel_id': TOPIC}])
    page.get_by_role('button', name='按主题浏览').click()
    dialog = page.get_by_role('dialog', name='按主题浏览')
    dialog.get_by_role('button', name='旅行计划').click()
    expect(dialog.get_by_text('问候')).to_have_count(0)
    dialog.get_by_role('button', name='海边').click()
    pill = page.get_by_role('button', name='会话主题')
    expect(pill).to_have_text('旅行计划')
    expect(pill).to_be_enabled()
    pill.click()
    choices = page.get_by_role('dialog', name='选择会话主题')
    expect(choices.get_by_text('personal-' + 'a' * 32)).to_have_count(0)
    state['reject_channel'] = True
    choices.get_by_role('button', name='未分类').click()
    expect(choices.get_by_role('alert')).to_contain_text('不可用')
    expect(pill).to_have_text('旅行计划')
    state['reject_channel'] = False
    choices.get_by_role('button', name='未分类').click()
    expect(pill).to_have_text('未分类')
    assert state['calls'][-1]['params'] == {'workspace_path': '/tmp/webui-test', 'session_id': 'second', 'channel_id': None}
    page.reload()
    expect(page.get_by_role('textbox', name='发送消息')).to_be_enabled()
    expect(pill).to_have_text('未分类')


def test_choose_before_first_send_creates_bound_chat_not_channel_event(page):
    topics(page)
    state, _ = gateway(page, selected='', sessions=[])
    page.set_viewport_size({'width': 390, 'height': 780})
    pill = page.get_by_role('button', name='会话主题')
    pill.click()
    page.get_by_role('dialog', name='选择会话主题').get_by_role('button', name='旅行计划').click()
    expect(pill).to_have_text('旅行计划')
    assert not any(c['method'] == 'session.create' for c in state['calls'])
    editor = page.get_by_role('textbox', name='发送消息')
    editor.fill('路线')
    editor.press('Enter')
    expect(page.get_by_text('正在执行', exact=True)).to_be_visible()
    assert next(c['params'] for c in state['calls'] if c['method'] == 'session.create')['channel_id'] == TOPIC
    assert 'channel_id' not in next(c['params'] for c in state['calls'] if c['method'] == 'POST /events')
    expect(pill).to_be_disabled()


def test_topic_navigation_preserves_drafts_and_marks_event_read_only(page):
    topics(page)
    state, _ = gateway(page, sessions=[{'session_id': 'session-1', 'first_user_input': '问候'},
                                     {'session_id': 'peer', 'first_user_input': '通知', 'channel_id': TOPIC,
                                      'channel_locked': True}])
    editor = page.get_by_role('textbox', name='发送消息')
    editor.fill('未发送的行程')
    for cancel in (True, False):
        page.get_by_role('button', name='按主题浏览').click()
        dialog = page.get_by_role('dialog', name='按主题浏览')
        dialog.get_by_role('button', name='旅行计划').click()
        dialog.get_by_role('button', name='通知').click()
        guard = page.get_by_role('dialog', name='放弃未发送的消息？')
        guard.get_by_role('button', name='继续编辑' if cancel else '放弃', exact=True).click()
        if cancel:
            expect(editor).to_have_value('未发送的行程')
    expect(page.get_by_role('button', name='会话主题')).to_be_disabled()
    expect(editor).to_be_disabled()
    expect(page.get_by_text('主动事件会话仅供查看', exact=True)).to_be_visible()
    assert not any(c['method'] == 'POST /events' for c in state['calls'])


def test_topic_no_longer_available_can_be_reassigned(page):
    topics(page)
    gateway(page, sessions=[{'session_id': 'session-1', 'first_user_input': '旧话题',
                             'channel_id': '502dd64f-7d8c-4332-bdb5-44ee1d76f1fa'}])
    pill = page.get_by_role('button', name='会话主题')
    expect(pill).to_have_text('主题不可用')
    pill.click()
    page.get_by_role('dialog', name='选择会话主题').get_by_role('button', name='旅行计划').click()
    expect(pill).to_have_text('旅行计划')
