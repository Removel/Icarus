import re

import pytest
from playwright.sync_api import expect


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
    page.get_by_label('记忆类型').select_option('rule')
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
