"""Check that button interactions preserve the layout."""
from playwright.sync_api import expect


def test_button_keeps_its_size_when_hovered_pressed_and_focused(page):
    page.route('**/api/unified/services', lambda route: route.fulfill(
        json={'code': 0, 'data': {'items': []}}))
    page.goto('/#/activity/services')
    button = page.get_by_role('button', name='刷新', exact=True)
    expect(page.get_by_text('暂无已注册服务。')).to_be_visible()
    page.evaluate('() => document.fonts.ready')
    # Offset dimensions measure the layout without counting the press animation.
    def layout():
        return button.evaluate('el => [el.offsetLeft, el.offsetTop, el.offsetWidth, el.offsetHeight]')

    page.mouse.move(0, 0)
    before = layout()
    button.hover()
    assert layout() == before
    page.mouse.down()
    assert layout() == before
    page.mouse.move(0, 0)
    page.mouse.up()
    button.focus()
    assert layout() == before
