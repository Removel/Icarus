import re

import pytest
from playwright.sync_api import expect


@pytest.mark.parametrize('width', [390, 768, 1280])
def test_primary_navigation_and_activity(page, width):
    page.set_viewport_size({'width': width, 'height': 844})
    page.goto('/#/chat')
    nav = page.get_by_role('navigation', name='主导航')
    expect(nav.get_by_role('link')).to_have_text(['会话', '记忆', '观测与交互'])
    nav.get_by_role('link', name='记忆').click()
    expect(page).to_have_url(re.compile(r'/#/memories/service$'))
    expect(nav.get_by_role('link', name='记忆')).to_have_attribute('aria-current', 'page')
    expect(page.get_by_role('heading', name='全部记忆')).to_be_visible()
    assert (nav.bounding_box()['y'] > 700) == (width < 768)
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    assert page.locator('.a-scroll').evaluate('el => el.scrollWidth <= el.clientWidth')
    if width < 768:
        page.get_by_role('button', name='展开侧栏').click()
    memory_nav = page.get_by_role('complementary', name='记忆导航')
    expect(memory_nav.get_by_role('link')).to_have_text([
        '全部记忆', '主题', '知识', '人际关系', '事件', '规则', '事物',
        '关系图谱', '时间线', '已归档', '回收站',
    ])
    memory_nav.get_by_role('link', name='回收站', exact=True).click()
    expect(page.get_by_role('heading', name='回收站')).to_be_visible()
    nav.get_by_role('link', name='观测与交互').click()
    expect(page.get_by_role('heading', name='动态', exact=True)).to_be_visible()
    expect(page.get_by_text('Event 服务或审批代理尚未配置。')).to_be_visible()
    for example in ['两个附件已保存到工作电脑', '发布了新版本', '邮箱', '项目仓库']:
        expect(page.get_by_text(example, exact=True)).to_have_count(0)
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    nav.get_by_role('link', name='记忆').click()
    expect(page.get_by_role('heading', name='回收站')).to_be_visible()


def test_global_tools_in_mobile_drawer_do_not_claim_service_access(page):
    page.set_viewport_size({'width': 390, 'height': 844})
    page.goto('/#/activity/feed')
    expect(page.get_by_role('heading', name='动态', exact=True)).to_be_visible()
    page.get_by_role('button', name='展开侧栏').click()
    expect(page.get_by_role('button', name='我的设备')).to_have_count(0)
    expect(page.locator('.a-tools').get_by_role('button', name='账户')).to_have_count(0)
    page.get_by_role('button', name='技能与扩展', exact=True).click()
    dialog = page.get_by_role('dialog', name='技能与扩展')
    dialog.get_by_role('button', name='安装扩展', exact=True).click()
    expect(dialog).to_contain_text('暂未接入服务')
    page.keyboard.press('Escape')
    page.get_by_role('banner').get_by_role('button', name='账户').click()
    expect(page.get_by_role('dialog', name='账户')).to_contain_text('请先配置 Service Manage')
    page.keyboard.press('Escape')
    expect(page.get_by_role('dialog')).to_have_count(0)


@pytest.mark.parametrize('bookmark', [
    pytest.param('/#/activity/feed?type=observe&item=received', id='old-detail'),
    pytest.param('/#/activity/platform/mail/history', id='old-platform'),
    pytest.param('/#/activity/send', id='retired-send'),
])
def test_activity_bookmarks_open_current_workspace_without_demo_content(page, bookmark):
    page.goto(bookmark)
    expect(page).to_have_url(re.compile(r'/#/activity/feed$'))
    expect(page.get_by_role('dialog')).to_have_count(0)
    expect(page.get_by_role('link', name='发送指令', exact=True)).to_have_count(0)
    expect(page.get_by_label('指令内容')).to_have_count(0)
    page.get_by_role('link', name='服务状态', exact=True).click()
    expect(page.get_by_text('Service Manage 尚未配置。')).to_be_visible()
    expect(page.get_by_role('button', name='安装平台')).to_have_count(0)
    page.go_back()
    expect(page.get_by_role('heading', name='动态', exact=True)).to_be_visible()


def test_settings_open_from_memory_without_session_or_navigation(page):
    page.goto('/#/memories/service')
    page.get_by_role('button', name='设置', exact=True).click()
    dialog = page.get_by_role('dialog', name='设置', exact=True)
    dialog.get_by_role('button', name='隐私与数据').click()
    expect(dialog).to_contain_text('尚未接入')
    dialog.get_by_role('button', name='通用设置').click()
    dialog.get_by_role('button', name='深色').click()
    page.keyboard.press('Escape')
    expect(page.locator('html')).to_have_attribute('data-theme', 'dark')
    expect(page.get_by_role('heading', name='全部记忆', exact=True)).to_be_visible()
    expect(page.get_by_role('region', name='Agent 对话')).not_to_be_visible()


def test_chat_recovers_a_bookmark_for_the_same_workspace_on_windows(page):
    page.route('**/api/unified/session', lambda route: route.fulfill(json={
        'code': 0,
        'data': {'enabled': True, 'signedIn': True, 'workspace': 'F:/project/Icarus'},
    }))
    page.goto('/#/chat?workspace=%2Fmnt%2Ff%2Fproject%2FIcarus&session=old')
    expect(page).to_have_url(re.compile(r'/#/chat\?workspace=F%3A%2Fproject%2FIcarus$'))
