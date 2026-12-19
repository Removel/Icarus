"""Independent chat layout and settings navigation, using existing RPC fixtures."""
import pytest
from playwright.sync_api import expect

from test.packages.chat_app.test_chat import gateway
from test.navigation import open_settings, follow_link



def test_connected_header_displays_only_an_accessible_dot(page):
    gateway(page)
    header = page.locator('.chat-conversation-heading')
    dot = header.get_by_role('status', name='Agent 已连接', exact=True)
    expect(dot).to_be_visible()
    expect(dot).to_have_attribute('title', 'Agent 已连接')
    assert '已连接' not in header.inner_text()
    assert dot.evaluate('el => getComputedStyle(el, "::before").borderRadius') == '50%'


@pytest.mark.parametrize('suffix', ['', '#/unknown'])
def test_chat_is_default_in_workbench(page, suffix):
    page.goto('/' + suffix)
    expect(page.get_by_role('region', name='Agent 对话')).to_be_visible()
    expect(page.get_by_role('banner')).to_be_visible()
    expect(page.get_by_role('link', name='会话', exact=True)).to_have_attribute('aria-current', 'page')
    expect(page.get_by_role('complementary', name='Icarus 导航')).not_to_be_visible()
    expect(page.get_by_role('button', name='账户', exact=True)).to_be_visible()
    assert page.locator('.chat-sessions:visible').count() == 1


@pytest.mark.parametrize('width', [390, 768, 1280])
def test_settings_navigation_returns_to_same_chat_and_preserves_management(page, width):
    state, _ = gateway(page)
    page.set_viewport_size({'width': width, 'height': 900})
    open_settings(page)
    settings = page.get_by_role('dialog', name='设置', exact=True)
    expect(settings).to_be_visible()
    page.keyboard.press('Escape')
    follow_link(page, '记忆')
    expect(settings).not_to_be_visible()
    expect(page.get_by_role('heading', name='全部记忆', exact=True)).to_be_visible()
    page.get_by_role('link', name='会话', exact=True).click()
    expect(page.get_by_role('region', name='Agent 对话')).to_be_visible()
    assert 'session=session-1' in page.url
    assert len(state['sockets']) == 1
    assert sum(c['method'] == 'session.subscribe' for c in state['calls']) == 1
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')


def test_settings_keep_draft_theme_and_close_before_leave_guard(page):
    gateway(page)
    editor = page.get_by_role('textbox', name='发送消息')
    editor.fill('设置不能清空草稿')
    trigger = page.get_by_role('button', name='设置', exact=True)
    open_settings(page)
    settings = page.get_by_role('dialog', name='设置', exact=True)
    settings.get_by_role('button', name='深色', exact=True).click()
    expect(page.locator('html')).to_have_attribute('data-theme', 'dark')
    page.keyboard.press('Escape')
    expect(settings).not_to_be_visible()
    expect(trigger).to_be_focused()
    expect(editor).to_have_value('设置不能清空草稿')
    open_settings(page)
    page.keyboard.press('Escape')
    follow_link(page, '记忆')
    expect(settings).not_to_be_visible()
    guard = page.get_by_role('dialog', name='放弃未发送的消息？', exact=True)
    expect(guard).to_be_visible()
    guard.get_by_role('button', name='继续编辑', exact=True).click()
    expect(editor).to_have_value('设置不能清空草稿')
    follow_link(page, '记忆')
    guard.get_by_role('button', name='放弃', exact=True).click()
    expect(page.get_by_role('heading', name='全部记忆', exact=True)).to_be_visible()
    page.get_by_role('link', name='会话', exact=True).click()
    expect(editor).to_have_value('')
    expect(page.locator('html')).to_have_attribute('data-theme', 'dark')


def test_sidebar_collapse_is_shared_across_workspaces(page):
    gateway(page)
    page.get_by_role('button', name='收起会话列表', exact=True).click()
    expect(page.get_by_role('complementary', name='会话管理')).not_to_be_visible()
    follow_link(page, '记忆')
    expect(page.get_by_role('heading', name='全部记忆')).to_be_visible()
    expect(page.get_by_role('complementary', name='记忆导航')).not_to_be_visible()
    expect(page.get_by_role('button', name='设置', exact=True)).to_be_visible()
    follow_link(page, '对话')
    page.get_by_role('button', name='展开会话列表', exact=True).click()
    expect(page.get_by_role('complementary', name='会话管理')).to_be_visible()
    assert 'session=session-1' in page.url


@pytest.mark.parametrize('theme', ['light', 'dark'])
def test_loading_chat_styles_does_not_restyle_memory(page, theme):
    page.goto('/#/memories/service')
    page.emulate_media(color_scheme=theme)
    # Media-query changes arrive asynchronously; compare the same applied theme
    # before and after crossing lazy module boundaries. The attribute flips
    # before the computed style settles, so wait for the painted theme itself.
    expect(page.locator('html')).to_have_attribute('data-theme', theme)
    def appearance():
        return page.locator('.a-workspace:visible .a-scroll').evaluate('''el => {
            const style = getComputedStyle(el);
            const entry = el.querySelector('h1');
            const card = getComputedStyle(entry);
            return [style.backgroundColor, style.color, style.fontFamily, style.fontSize,
                    card.backgroundColor, card.borderRadius, card.padding, entry.getBoundingClientRect().width];
        }''')
    before = appearance()
    follow_link(page, '对话')
    follow_link(page, '记忆')
    assert appearance() == before
    page.screenshot(path=f'test-results/dswui-integration/b-memory-after-chat-{theme}.png')


@pytest.mark.parametrize('theme', ['light', 'dark'])
def test_chat_primary_action_and_centered_title(page, theme):
    page.emulate_media(color_scheme=theme)
    _, emit = gateway(page)
    primary = page.get_by_role('button', name='新建会话', exact=True)
    expect(primary).to_be_visible()
    # The lazy-loaded chat stylesheet must not replace the workbench action colors.
    assert primary.evaluate(r'''button => {
        const style = getComputedStyle(button);
        const rgb = color => color.match(/\d+/g).map(Number);
        const luminance = color => rgb(color).reduce((sum, channel, i) => {
            const value = channel / 255;
            const linear = value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
            return sum + linear * [0.2126, 0.7152, 0.0722][i];
        }, 0);
        const fg = luminance(style.color), bg = luminance(style.backgroundColor);
        return (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
    }''') >= 4.5
    emit('user.message', {'text': '标题对齐'})
    heading = page.locator('.chat-title-edit')
    expect(heading).to_have_text('测试会话')
    for width in [1280, 320]:
        page.set_viewport_size({'width': width, 'height': 844})
        title = heading.bounding_box()
        bar = page.locator('.chat-conversation-heading').bounding_box()
        assert abs(title['x'] + title['width'] / 2 - bar['x'] - bar['width'] / 2) < 1
