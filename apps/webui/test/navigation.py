from playwright.sync_api import expect


def open_navigation(page):
    if page.viewport_size['width'] < 768:
        page.get_by_role('button', name='打开会话列表', exact=True).click()
        expect(page.get_by_role('complementary', name='会话管理', exact=True)).to_be_visible()


def follow_link(page, name):
    if page.url == 'about:blank':
        page.goto({'对话': '/#/chat', '记忆': '/#/memories/service'}[name])
        return
    if page.url.split('#')[-1].startswith('/chat'):
        expect(page.get_by_role('region', name='Agent 对话')).to_be_visible()
    if name == '对话':
        name = '返回对话' if page.get_by_role('link', name='返回对话', exact=True).is_visible() else '会话'
    page.get_by_role('link', name=name, exact=True).click()


def open_sessions(page):
    open_navigation(page)


def open_settings(page):
    open_navigation(page)
    page.get_by_role('button', name='设置', exact=True).click()
    expect(page.get_by_role('dialog', name='设置', exact=True)).to_be_visible()


def open_process(page):
    process = page.locator('.chat-process')
    expect(process).to_have_count(1)
    if not process.evaluate('(node) => node.open'):
        process.locator(':scope > summary').click()
    expect(process).to_have_attribute('open', '')


def delete_session(page, title):
    page.get_by_role('button', name=f'会话操作：{title}', exact=True).click()
    page.get_by_role('menuitem', name=f'删除会话：{title}', exact=True).click()
