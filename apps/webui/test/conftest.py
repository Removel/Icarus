import os
from pathlib import Path

import pytest

pytest_plugins = ["test.ci"]


@pytest.fixture(scope="session")
def browser():
    # Imported lazily so non-browser tests can run without the Playwright extra.
    from playwright.sync_api import sync_playwright

    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(
            channel=os.environ.get("WEBUI_BROWSER_CHANNEL") or None,
        )
        yield browser
        browser.close()


@pytest.fixture
def blank_page(browser, request):
    context = browser.new_context(
        base_url=os.environ.get("WEBUI_BASE_URL", "http://127.0.0.1:5173"),
        viewport={"width": 1440, "height": 1080}, reduced_motion="reduce",
    )
    page = context.new_page()
    page.set_default_timeout(10000)
    page.set_default_navigation_timeout(60000)
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    yield page
    try:
        failed = any(getattr(request.node, f"rep_{phase}", None) and
                     getattr(request.node, f"rep_{phase}").failed for phase in ("setup", "call"))
        if failed:
            output = Path("test-results")
            output.mkdir(exist_ok=True)
            page.screenshot(path=str(output / f"{request.node.name}.png"), full_page=True)
            (output / f"{request.node.name}.html").write_text(page.content(), encoding="utf-8")
    finally:
        context.close()
    assert not errors, errors


@pytest.fixture
def page(blank_page):
    """An isolated page; callers register mocks before the first navigation."""
    return blank_page


@pytest.hookimpl(hookwrapper=True)
def pytest_runtest_makereport(item, call):
    outcome = yield
    report = outcome.get_result()
    setattr(item, f"rep_{report.when}", report)
