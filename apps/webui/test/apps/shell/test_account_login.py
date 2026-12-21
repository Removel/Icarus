from playwright.sync_api import expect


def test_header_account_preview_and_keyboard_login(page):
    page.route('**/api/unified/session', lambda route: route.fulfill(json={
        'code': 0, 'data': {'enabled': True, 'signedIn': False},
    }))
    page.goto('/#/chat')
    button = page.get_by_role('banner').get_by_role('button', name='账户', exact=True)
    expect(button).to_be_visible()
    assert button.inner_text() == ''
    expect(page.locator('.a-tools').get_by_role('button', name='账户')).to_have_count(0)
    expect(page.get_by_role('button', name='我的设备')).to_have_count(0)
    button.hover()
    popover = page.get_by_role('dialog', name='账户', exact=True)
    expect(popover).to_contain_text('未登录')
    expect(popover.get_by_label('密码')).to_have_count(0)
    popover.get_by_role('button', name='登录', exact=True).hover()
    page.mouse.move(0, 0)
    expect(popover).to_be_hidden()
    button.focus()
    button.press('Enter')
    popover.get_by_role('button', name='登录', exact=True).click()
    expect(popover.get_by_label('用户名')).to_be_focused()
    page.keyboard.press('Escape')
    expect(popover).to_be_hidden()
    expect(button).to_be_focused()


def test_account_check_cancels_on_close_and_retries(page):
    page.add_init_script('''
      window.responseMode = 'pending';
      const original = window.fetch;
      window.fetch = (path, init) => {
        if (path !== '/api/unified/session') return original(path, init);
        if (window.responseMode === 'pending') return new Promise((_, reject) => {
          window.pendingCheck = init.signal;
          init.signal.addEventListener('abort', () => {
            reject(init.signal.reason);
          });
        });
        if (window.responseMode === 'invalid') return Promise.resolve(new Response('not json'));
        return Promise.resolve(Response.json({code: 0, data: {enabled: true, signedIn: false}}));
      };
    ''')
    page.goto('/#/memories/service')
    account = page.get_by_role('button', name='账户', exact=True)
    dialog = page.get_by_role('dialog', name='账户')
    login = dialog.get_by_role('button', name='登录', exact=True)
    account.click()
    page.wait_for_function('window.pendingCheck && !window.pendingCheck.aborted')
    page.keyboard.press('Escape')
    page.wait_for_function('window.pendingCheck.aborted')
    page.evaluate("window.responseMode = 'invalid'")
    account.click()
    expect(dialog.get_by_role('alert')).to_be_visible()
    expect(dialog.get_by_label('密码')).to_have_count(0)
    page.evaluate("window.responseMode = 'ok'")
    dialog.get_by_role('button', name='重新检查登录状态').click()
    login.click()
    expect(dialog.get_by_label('用户名')).to_be_visible()
