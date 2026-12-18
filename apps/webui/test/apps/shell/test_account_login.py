from playwright.sync_api import expect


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
    login.click()
    page.wait_for_function('window.pendingCheck && !window.pendingCheck.aborted')
    page.keyboard.press('Escape')
    page.wait_for_function('window.pendingCheck.aborted')
    page.evaluate("window.responseMode = 'invalid'")
    account.click()
    login.click()
    expect(dialog.get_by_role('alert')).to_be_visible()
    expect(dialog.get_by_label('密码')).to_have_count(0)
    page.evaluate("window.responseMode = 'ok'")
    dialog.get_by_role('button', name='重新检查登录状态').click()
    expect(dialog.get_by_label('用户名')).to_be_visible()
