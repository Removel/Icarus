import pytest
import re
from playwright.sync_api import expect
from test.navigation import open_navigation, open_settings


@pytest.fixture
def page(blank_page):
    blank_page.goto('/#/chat')
    return blank_page


def test_design_reference_is_not_an_application_route(page):
    page.goto(page.url.split('#')[0] + '#/design')
    page.wait_for_url('**/#/chat')
    expect(page.get_by_role('heading', name='设计规范', exact=True)).to_have_count(0)


def test_theme_follows_system_and_remembers_explicit_choice(page):
    page.emulate_media(color_scheme='dark')
    expect(page.locator('html')).to_have_attribute('data-theme', 'dark')
    open_settings(page)
    page.get_by_role('button', name='浅色', exact=True).click()
    page.keyboard.press('Escape')
    expect(page.locator('html')).to_have_attribute('data-theme', 'light')
    page.reload()
    expect(page.locator('html')).to_have_attribute('data-theme', 'light')


def test_mobile_navigation_traps_focus_and_preserves_page_state(page):
    page.set_viewport_size({'width': 390, 'height': 844})
    open_navigation(page)
    sidebar = page.get_by_role('complementary', name='会话管理')
    for _ in range(12):
        page.keyboard.press('Tab')
        assert sidebar.evaluate('el => el.contains(document.activeElement)')
    page.keyboard.press('Escape')
    expect(sidebar).not_to_be_visible()


@pytest.mark.parametrize(('old', 'new'), [
    ('/people?person=old-id', '/memories/service?view=person'),
    ('/knowledge/graph?base=old', '/memories/service?kind=knowledge'),
    ('/memory/old-id', '/memories/service'),
])
def test_old_bookmarks_open_new_memory_view(page, old, new):
    page.goto('/#' + old)
    expect(page).to_have_url(re.compile(re.escape('/#' + new) + '$'))
