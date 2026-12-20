import re
from urllib.parse import parse_qs, urlsplit

import pytest
from playwright.sync_api import expect


@pytest.mark.parametrize('width', [390, 1280])
def test_topic_browsing_filters_and_details_keep_the_scoped_list(blank_page, width):
    page = blank_page
    page.set_viewport_size({'width': width, 'height': 840})
    channel = '019b6fc0-0000-7000-8000-000000000041'
    record = {
        'id': '019b6fc0-0000-7000-8000-000000000042', 'title': '雪山行程', 'text': '检查装备',
        'kind': 'knowledge', 'tier': 'long', 'source': 'manual', 'status': 'active',
        'updatedAt': '2026-12-17T09:00:00Z',
    }
    topic = {'id': channel, 'name': '周末出行', 'description': '备忘'}
    related = {
        'id': '019b6fc0-0000-7000-8000-000000000043', 'label': '防雨清单', 'kind': 'memory',
        'category': 'related', 'direction': 'out', 'status': 'active',
    }
    content = '# 装备清单'

    def memory(route):
        nonlocal content
        p = parse_qs(urlsplit(route.request.url).query)
        if p.get('section') == ['topics']:
            data = {'items': [topic], 'limit': 20, 'total': 1}
        elif p.get('section') == ['connections']:
            data = {'topics': [topic], 'related': [related]}
        elif p.get('section') == ['content']:
            data = {'content': content}
        elif p.get('section') == ['graph']:
            anchor = 'channel:' + channel
            data = {
                'anchor': anchor, 'truncated': False,
                'nodes': [{'kind': 'channel', 'id': channel, 'depth': 0, 'label': ''},
                          {'kind': 'memory', 'id': record['id'], 'depth': 1, 'label': '雪山行程出发前需核对的准备事项'}],
                'edges': [{'id': 'edge', 'from': 'memory:' + record['id'], 'to': anchor,
                           'category': 'membership', 'description': '周末计划'}],
            }
        elif route.request.url.endswith('/knowledge'):
            fields = route.request.post_data_json
            assert fields['id'] == record['id']
            content = fields['content']
            data = {'id': record['id'], 'outcome': 'saved', 'status': 'active'}
        else:
            scoped = p.get('channel') == [channel]
            assert 'display' not in p
            if '/search' in route.request.url:
                scoped = scoped and p.get('kind') == ['knowledge'] and route.request.post_data_json['query'] == '装备'
            data = {'items': [record] if scoped else [], 'total': int(scoped), 'limit': 20,
                    'knowledgeWritable': True, 'writable': True}
            if p.get('view') == ['graph']:
                data['edges'] = []
        route.fulfill(json={'code': 0, 'data': data})

    page.route('**/api/unified/memories**', memory)
    page.goto('/#/memories/service')
    if width == 390:
        page.get_by_role('button', name='展开侧栏').click()
    nav = page.get_by_role('navigation', name='记忆导航')
    expect(nav.get_by_text('内容分类')).to_have_count(0)
    nav.get_by_role('link', name='周末出行').click()
    board = page.get_by_role('region', name='主题图谱')
    expect(board.get_by_role('button', name='知识：雪山行程')).to_be_visible()
    page.get_by_role('link', name='列表', exact=True).click()
    expect(page.get_by_role('status')).to_contain_text('共 1 条')
    page.get_by_role('button', name='知识', exact=True).click()
    field = page.get_by_role('searchbox', name='搜索服务端记忆')
    field.fill('装备')
    field.press('Enter')
    expect(page.get_by_role('status')).to_contain_text('1 条匹配记忆')
    page.get_by_role('link', name='雪山行程').click()
    detail = page.get_by_role('dialog', name='记忆详情')
    expect(detail).to_contain_text('检查装备')
    detail.get_by_text('元数据', exact=True).click()
    expect(detail).to_contain_text('2026')
    detail.get_by_role('button', name='关联', exact=True).click()
    expect(detail.get_by_role('link', name='周末出行')).to_be_visible()
    expect(detail.get_by_role('link', name='防雨清单')).to_be_visible()
    detail.get_by_role('button', name='内容', exact=True).click()
    detail.get_by_role('button', name='阅读正文').click()
    detail.get_by_role('button', name='编辑正文').click()
    editor = page.get_by_role('dialog', name='编辑知识正文')
    expect(editor.get_by_label('文档正文')).to_have_value('# 装备清单')
    editor.get_by_label('文档正文').fill('# 装备清单\n\n**带水**')
    editor.get_by_role('button', name='保存正文').click()
    detail.get_by_role('button', name='阅读正文').click(timeout=4000)
    expect(detail.locator('strong').filter(has_text='带水')).to_be_visible()
    page.keyboard.press('Escape')
    expect(field).to_have_value('装备')
    assert 'channel=' + channel in page.url and 'kind=knowledge' in page.url
    categories = page.get_by_role('group', name='按类型筛选')
    assert categories.evaluate('el => el.scrollWidth <= el.clientWidth')
    assert page.get_by_role('button', name='筛选', exact=True).evaluate('el => el.scrollWidth <= el.clientWidth')
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    page.get_by_role('link', name='主题图谱').click()
    node = board.get_by_role('button', name='知识：雪山行程')
    expect(node).to_be_visible()
    node.click()
    expect(detail.get_by_role('heading', name='装备清单')).to_be_visible()
    expect(detail.locator('strong').filter(has_text='带水')).to_be_visible()
    detail.get_by_role('button', name='编辑正文').click()
    editor.get_by_label('文档正文').fill('# 修订版\n\n**保暖**')
    editor.get_by_role('button', name='保存正文').click()
    expect(detail.get_by_role('heading', name='修订版')).to_be_visible()
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    page.keyboard.press('Escape')
    expect(node).to_be_visible()
    # Saved neighborhood URLs still open the legacy graph and offer a list exit.
    page.goto(f'/#/memories/service/graph?id={channel}&kind=channel&category=membership')
    expect(page.locator('.is-root .a-graph-node-title')).to_have_text('周末出行')
    assert page.locator('.a-graph-node-title').evaluate_all('''nodes => nodes.every(node =>
        node.getComputedTextLength() <= node.parentNode.querySelector('rect').width.baseVal.value)''')
    page.get_by_role('link', name='查看主题全部记忆').click()
    expect(page.get_by_role('heading', name='周末出行')).to_be_visible()


def test_channel_board_nodes_and_navigation(blank_page):
    page = blank_page
    topics = [{'id': 'hike', 'name': '徒步'}, {'id': 'slow', 'name': '旧主题'}]
    records = [
        {'id': 'guide', 'kind': 'knowledge', 'title': '雪山行程', 'text': '检查装备'},
        {'id': 'leader', 'kind': 'entity', 'title': '小李', 'text': 'Person'},
        {'id': 'tent', 'kind': 'entity', 'title': '帐篷', 'text': '装备'},
        {'id': 'weight', 'kind': 'entity', 'attribute': True, 'title': '净重', 'text': '2kg'},
        {'id': 'meet', 'kind': 'event', 'text': '山脚集合'},
        {'id': 'rule', 'kind': 'rule', 'text': '结伴出行'},
    ]
    for row in records:
        row.update(status='active', source='manual', tier='long')
    edges = [{'id': 'trip', 'from': 'guide', 'to': 'leader', 'category': 'related', 'description': '领队'}]

    reads = []

    def reply(route):
        p = parse_qs(urlsplit(route.request.url).query)
        if p.get('section') == ['topics']:
            data = {'items': topics, 'total': 2, 'limit': 20}
        elif p.get('section') == ['connections']:
            data = {'topics': topics[:1], 'related': []}
        elif p.get('section') == ['content']:
            reads.append('content')
            data = {'content': '# 装备清单\n\n| 物品 | 数量 |\n| --- | --- |\n| 帐篷 | 1 |\n\n<script>alert(1)</script>'}
        else:
            assert p == {'channel': ['hike'], 'view': ['graph']}
            reads.append('graph')
            data = {'items': records, 'edges': edges, 'total': 6, 'limit': 6}
        route.fulfill(json={'code': 0, 'data': data})

    page.add_init_script('''
      const original = window.fetch;
      window.fetch = (path, init) => String(path).includes('channel=slow') ? new Promise(resolve => {
        window.previous = init.signal;
        window.finish = () => resolve(Response.json({code:0,data:{items:[],edges:[],total:0,limit:100}}));
      }) : original(path, init);
    ''')
    page.route('**/api/unified/memories**', reply)
    page.goto('/#/memories/service?channel=slow')
    page.wait_for_function('window.previous && !window.previous.aborted')
    page.get_by_role('link', name='徒步').click()
    board = page.get_by_role('region', name='主题图谱')
    nodes = board.locator('[data-graph-node]')
    expect(nodes).to_have_count(6)
    assert page.evaluate('window.previous.aborted')
    page.evaluate('window.finish()')
    for name, icon in [('知识：雪山行程', 'book-open'), ('人物：小李', 'user-round'),
                       ('事物：帐篷', 'box'), ('属性：净重', 'tag'),
                       ('事件：山脚集合', 'calendar-days'), ('规则：结伴出行', 'scroll-text')]:
        expect(board.get_by_role('button', name=name).locator(f'.lucide-{icon}')).to_be_visible()
    guide = board.get_by_role('button', name='知识：雪山行程')
    guide.hover()
    expect(board.get_by_role('tooltip')).to_contain_text('检查装备')
    expect(board.locator('[data-graph-node].is-dimmed')).to_have_count(4)
    page.mouse.move(0, 0)
    guide.focus()
    expect(board.get_by_role('tooltip')).to_contain_text('雪山行程')
    field = board.get_by_role('searchbox', name='查找节点')
    field.fill('雪山')
    expect(board.locator('[data-graph-node].is-dimmed')).to_have_count(5)
    board.get_by_role('button', name='放大').click()
    board.get_by_role('button', name='规则：结伴出行').click()
    detail = page.get_by_role('dialog', name='记忆详情')
    expect(detail).to_contain_text('结伴出行')
    narrow = detail.bounding_box()['width']
    page.keyboard.press('Escape')
    expect(detail).not_to_be_visible()
    assert reads == ['graph']
    guide.press('Enter')
    expect(detail.get_by_role('heading', name='装备清单')).to_be_visible()
    expect(detail.get_by_role('table')).to_contain_text('帐篷')
    expect(detail.locator('script')).to_have_count(0)
    wide = detail.bounding_box()['width']
    assert narrow < wide < page.viewport_size['width']
    detail.get_by_role('button', name='全屏阅读').click()
    expect(detail).to_have_css('width', f"{page.viewport_size['width']}px")
    detail.get_by_role('button', name='关联', exact=True).click()
    expect(detail.get_by_role('button', name='退出全屏')).to_be_visible()
    detail.get_by_role('button', name='内容', exact=True).click()
    detail.get_by_role('button', name='查看原文').click()
    expect(detail.locator('pre')).to_contain_text('# 装备清单')
    detail.get_by_role('button', name='退出全屏').click()
    page.keyboard.press('Escape')
    expect(detail).not_to_be_visible()
    expect(field).to_have_value('雪山')
    expect(board.get_by_role('group', name='画布缩放')).to_contain_text('125%')
    assert reads == ['graph', 'content']
    field.clear()
    board.get_by_role('button', name='事物', exact=True).click()
    expect(board.locator('[data-graph-node].is-dimmed')).to_have_count(5)
    expect(nodes).to_have_count(6)
    page.set_viewport_size({'width': 390, 'height': 840})
    expect(page.get_by_role('button', name='展开侧栏')).to_be_visible()
    board.get_by_role('button', name='事物', exact=True).click()
    expect(guide.locator('text')).to_have_text('雪山行程')
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')


def test_channel_board_dense_search_and_history_after_delete(blank_page):
    page = blank_page
    rows = [{'id': str(i), 'kind': 'event', 'status': 'active', 'text': f'出发记录{i}',
             'tier': 'short', 'source': 'manual'} for i in range(120)]

    def respond(route):
        if 'section=topics' in route.request.url:
            data = {'items': [{'id': 'trip', 'name': '登山'}], 'limit': 20, 'total': 1}
        elif route.request.url.endswith('/write'):
            assert route.request.post_data_json['id'] == '119'
            rows.pop()
            data = {'outcome': 'saved'}
        else:
            data = {'items': rows, 'edges': [], 'total': len(rows), 'limit': 120, 'writable': True}
        route.fulfill(json={'code': 0, 'data': data})

    page.route('**/api/unified/memories**', respond)
    page.goto('/#/memories/service?channel=trip')
    node = page.get_by_role('button', name='事件：出发记录119')
    node.press('Enter')
    detail = page.get_by_role('dialog', name='记忆详情')
    detail.get_by_role('button', name='移至回收站', exact=True).click()
    detail.get_by_role('button', name='确认移至回收站').click()
    expect(detail.get_by_role('status')).to_contain_text('已移至回收站')
    page.go_back()
    expect(detail).not_to_be_visible()
    expect(node).to_have_count(0)
    page.get_by_role('searchbox', name='查找节点').fill('出发记录118')
    for _ in range(4):
        page.get_by_role('button', name='缩小').click()
    match = page.get_by_role('button', name='事件：出发记录118')
    match.focus()
    expect(page.get_by_role('tooltip')).to_contain_text('出发记录118')
    expect(match.locator('text')).not_to_be_visible()


def test_paste_markdown_preview_and_upload_without_executing_html(blank_page):
    page = blank_page
    writes = []

    def memory(route):
        if '/knowledge' in route.request.url:
            writes.append(route.request.post_data_json)
            route.fulfill(json={'code': 0, 'data': {'outcome': 'rejected'}})
        else:
            route.fulfill(json={'code': 0, 'data': {
                'items': [], 'total': 0, 'limit': 20, 'writable': True, 'knowledgeWritable': True,
            }})

    page.route('**/api/unified/memories**', memory)
    page.goto('/#/memories/service')
    page.get_by_role('button', name='上传知识文件').click()
    form = page.get_by_role('dialog', name='上传知识文件')
    form.get_by_label('标题').fill('清单')
    form.get_by_label('摘要').fill('近期安排')
    form.get_by_role('button', name='直接输入').click()
    content = '# 事项\n\n- **准备**\n\n<img onerror="alert(1)" src="x">'
    form.get_by_label('文档正文').fill(content)
    form.get_by_role('button', name='预览', exact=True).click()
    expect(form.get_by_role('heading', name='事项')).to_be_visible()
    expect(form.locator('strong').filter(has_text='准备')).to_be_visible()
    expect(form.locator('img')).to_have_count(0)
    form.get_by_role('button', name='上传', exact=True).click()
    expect(form.get_by_role('alert')).to_be_visible()
    page.keyboard.press('Escape')
    discard = page.get_by_role('dialog', name='放弃未保存的修改？')
    expect(discard).to_be_visible()
    discard.get_by_role('button', name='继续编辑').click()
    form.get_by_role('button', name='继续编辑').click()
    expect(form.get_by_label('文档正文')).to_have_value(content)
    page.keyboard.press('Escape')
    discard.get_by_role('button', name='放弃', exact=True).click()
    expect(form).not_to_be_visible()
    assert len(writes) == 1 and writes[0]['content'] == content and writes[0]['filename'].endswith('.md')


def test_uncertain_soft_delete_can_be_checked_in_trash_without_resubmitting(blank_page):
    page = blank_page
    record_id = '019b6fc0-0000-7000-8000-000000000005'
    metadata = {'id': record_id, 'kind': 'event', 'tier': 'short', 'source': 'manual'}
    writes = []

    def memory(route):
        path = route.request.url
        if path.endswith('/write'):
            writes.append(route.request.post_data_json)
            route.fulfill(status=504, json={'code': -1, 'data': {'outcome': 'unknown'}})
            return
        items = ([metadata] if writes else []) if 'status=deleted' in path else [
            {**metadata, 'status': 'active', 'text': '虚构测试事件'},
        ]
        route.fulfill(json={'code': 0, 'data': {
            'items': items, 'total': len(items), 'limit': 20, 'writable': True,
        }})

    page.route('**/api/unified/memories**', memory)
    page.goto(f'/#/memories/service?id={record_id}')
    detail = page.get_by_role('dialog', name='记忆详情')
    detail.get_by_role('button', name='移至回收站', exact=True).click()
    detail.get_by_role('button', name='确认移至回收站').click()
    expect(detail.get_by_role('alert')).to_contain_text('删除结果未确认')
    expect(detail.get_by_role('button', name='确认移至回收站')).to_have_count(0)
    detail.get_by_role('link', name='打开回收站').click()
    expect(page.get_by_role('listitem').filter(has_text=record_id)).to_be_visible()
    assert writes == [{'kind': 'memory-lifecycle', 'action': 'delete', 'id': record_id}]


def test_knowledge_upload_and_file_replacement(blank_page):
    page = blank_page
    record_id = '019b6fc0-0000-7000-8000-000000000005'
    record = {
        'id': record_id, 'kind': 'knowledge', 'title': '虚构手册', 'text': '摘要',
        'status': 'active', 'tier': 'long', 'source': 'manual',
    }
    writes, rows = [], []

    def memory(route):
        if '/knowledge' in route.request.url:
            writes.append(route.request.post_data_json)
            rows[:] = [record]
            route.fulfill(json={'code': 0, 'data': {
                'id': record_id, 'outcome': 'saved', 'status': 'active',
            }})
        elif 'section=topics' in route.request.url:
            route.fulfill(json={'code': 0, 'data': {'items': [],'total': 0,'limit': 20}})
        elif '/detail?' in route.request.url:
            route.fulfill(json={'code': 0, 'data': {'content': writes[-1]['content']}})
        else:
            route.fulfill(json={'code': 0, 'data': {
                'writable': True, 'knowledgeWritable': True, 'items': rows,
                'total': len(rows), 'limit': 20,
            }})

    page.route('**/api/unified/memories**', memory)
    page.goto('/#/memories/service')
    page.get_by_role('button', name='上传知识文件').click()
    upload = page.get_by_role('dialog', name='上传知识文件')
    upload.get_by_label('标题').fill('虚构手册')
    upload.get_by_label('摘要').fill('摘要')
    upload.get_by_label('文件', exact=True).set_input_files({
        'name': 'first.md', 'mimeType': 'text/markdown', 'buffer': '原始正文'.encode(),
    })
    upload.get_by_role('button', name='上传', exact=True).click()
    detail = page.get_by_role('dialog', name='记忆详情')
    expect(detail).to_contain_text('虚构手册')
    detail.get_by_role('button', name='替换知识文件').click()
    replace = page.get_by_role('dialog', name='替换知识文件')
    replace.get_by_label('文件', exact=True).set_input_files({
        'name': 'new.txt', 'mimeType': 'text/plain', 'buffer': '替换后的正文'.encode(),
    })
    replace.get_by_role('button', name='确认替换').click()
    detail.get_by_role('button', name='阅读正文').click()
    expect(detail).to_contain_text('替换后的正文')
    assert writes == [
        {'filename': 'first.md', 'content': '原始正文', 'title': '虚构手册', 'description': '摘要',
         'importance': 0.5, 'source_trust': 1},
        {'id': record_id, 'filename': 'new.txt', 'content': '替换后的正文'},
    ]


@pytest.mark.parametrize('bookmark', [
    '/#/memories/all?id=person-lin&topic=work',
    '/#/memory/all?id=old-mem0-record',
])
def test_service_requires_configuration_and_old_bookmark_discards_sample_id(blank_page, bookmark):
    page = blank_page
    page.goto(bookmark)
    expect(page).to_have_url(re.compile(r'/#/memories/service$'))
    expect(page.get_by_role('alert')).to_contain_text('记忆服务尚未配置')
    expect(page.get_by_text('林晨', exact=True)).to_have_count(0)
    expect(page.get_by_role('button', name='添加记忆')).to_have_count(0)
    expect(page.get_by_role('link', name='浏览样例数据')).to_have_count(0)
    expect(page.get_by_role('dialog', name='记忆详情')).to_have_count(0)


def test_filter_change_cancels_previous_page_without_overwriting_new_result(blank_page):
    page = blank_page
    page.add_init_script('''
      const originalFetch = window.fetch;
      window.fetch = (path, init) => {
        if (!String(path).startsWith('/api/unified/memories')) return originalFetch(path, init);
        if (path.includes('kind=event')) return new Promise(resolve => {
          window.previous = init.signal;
          window.finish = () => resolve(Response.json({code: 0, data: {items: [], total: 0, limit: 20}}));
        });
        return Promise.resolve(Response.json({code: 0, data: {items: [{
          id: '019b6fc0-0000-7000-8000-000000000002', kind: 'rule', text: '保留当前筛选结果',
          source: 'manual', status: 'active', tier: 'short'
        }], total: 1, limit: 20}}));
      };
    ''')
    page.goto('/#/memories/service?kind=event')
    page.wait_for_function('window.previous && !window.previous.aborted')
    page.get_by_role('button', name='规则', exact=True).click()
    expect(page.get_by_text('保留当前筛选结果')).to_be_visible()
    assert page.evaluate('window.previous.aborted')
    page.evaluate('window.finish()')
    expect(page.get_by_role('status')).to_contain_text('共 1 条')
    expect(page.get_by_text('保留当前筛选结果')).to_be_visible()


def test_clearing_keyword_aborts_search_and_ignores_late_result(blank_page):
    page = blank_page
    page.add_init_script('''
      const original = window.fetch;
      window.fetch = (path, init) => {
        if (!String(path).startsWith('/api/unified/memories')) return original(path, init);
        const result = total => Response.json({code: 0, data: {items: [], total, limit: 20}});
        if (path.endsWith('/search')) return new Promise(resolve => {
          window.previous = init.signal;
          window.finish = () => resolve(result(7));
        });
        return Promise.resolve(result(0));
      };
    ''')
    page.goto('/#/memories/service?q=slow')
    page.wait_for_function('window.previous && !window.previous.aborted')
    page.get_by_role('button', name='清空搜索').click()
    expect(page.get_by_role('status')).to_contain_text('共 0 条')
    assert page.evaluate('window.previous.aborted')
    page.evaluate('window.finish()')
    expect(page.get_by_role('status')).to_contain_text('共 0 条')


def test_switching_mode_aborts_search_and_ignores_late_result(blank_page):
    page = blank_page
    page.add_init_script('''
      const original = window.fetch;
      window.fetch = (path, init) => {
        if (!path.startsWith('/api/unified/memories/search')) return original(path, init);
        function result(text) {
          return Response.json({code: 0, data: {items: [{
            id: '019b6fc0-0000-7000-8000-000000000001', kind: 'rule', text,
            source: 'manual', status: 'active', tier: 'short'
          }], total: 1, limit: 20}});
        }
        if (JSON.parse(init.body).mode === 'vector') return new Promise(resolve => {
          window.previous = init.signal;
          window.finish = () => resolve(result('过时的语义结果'));
        });
        return Promise.resolve(result('当前的混合结果'));
      };
    ''')
    page.goto('/#/memories/service?q=fiction&mode=vector')
    page.wait_for_function('window.previous && !window.previous.aborted')
    page.get_by_label('搜索方式').select_option('hybrid')
    expect(page.get_by_text('当前的混合结果')).to_be_visible()
    assert page.evaluate('window.previous.aborted')
    page.evaluate('window.finish()')
    expect(page.get_by_text('当前的混合结果')).to_be_visible()
    expect(page.get_by_text('过时的语义结果')).to_have_count(0)
