"""Keyboard, responsive settings and consent checks against the local console."""

from playwright.sync_api import expect


def check_settings(page):
    settings = page.locator("#settings")
    dialog = page.locator("#preferences")
    vendor = page.locator("#vendor")
    key = page.locator("#secret")
    consent = page.locator("#cloudVoice")
    for width in (390, 768, 1280):
        page.set_viewport_size({"width": width, "height": 800})
        settings.focus()
        page.keyboard.press("Enter")
        expect(dialog).to_be_visible()
        assert dialog.evaluate("el => el.contains(document.activeElement)")
        page.keyboard.press("Tab")
        assert dialog.evaluate("el => el.contains(document.activeElement)")
        vendor.select_option("local")
        expect(consent).to_be_visible()
        expect(consent).not_to_be_checked()
        assert dialog.evaluate("""el => {
            const rect = el.getBoundingClientRect();
            return rect.left >= 0 && rect.right <= innerWidth && el.scrollWidth <= el.clientWidth;
        }"""), f"settings overflow at {width}px"
        page.locator("#cancel").press("Enter")
        expect(dialog).to_be_hidden()
        expect(settings).to_be_focused()

    # Keyboard-only navigation, offline preview and dismissal at a narrow
    # logical viewport equivalent to 200% zoom on a 780px-wide window.
    page.set_viewport_size({"width": 390, "height": 420})
    page.emulate_media(forced_colors="active")
    page.locator("#console").focus()
    page.keyboard.press("Tab")
    expect(page.locator("#live")).to_be_focused()
    page.keyboard.press("Enter")
    expect(page.locator("#liveHeading")).to_be_focused()
    page.keyboard.press("Shift+Tab")
    expect(settings).to_be_focused()
    page.keyboard.press("Enter")
    page.keyboard.press("Escape")
    expect(settings).to_be_focused()
    page.keyboard.press("Shift+Tab")
    expect(page.locator("#activity")).to_be_focused()
    page.keyboard.press("Enter")
    expect(page.locator("#activityHeading")).to_be_focused()
    for _ in range(4):
        page.keyboard.press("Shift+Tab")
    expect(page.locator("#console")).to_be_focused()
    page.keyboard.press("Enter")
    expect(page.get_by_role("textbox", name="Command", exact=True)).to_be_focused()
    page.keyboard.type("click 250 750")
    page.keyboard.press("Enter")
    expect(page.locator("#review")).to_be_focused()
    page.keyboard.press("Tab")
    expect(page.get_by_role("button", name="Dismiss", exact=True)).to_be_focused()
    page.keyboard.press("Enter")
    expect(page.locator("#prompt")).to_be_focused()
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    page.emulate_media(forced_colors="none")
    page.set_viewport_size({"width": 1280, "height": 800})
    print("PASS keyboard page order, forced colors, preview and return to command")

    settings.press("Enter")
    page.locator("#voiceSettings summary").press("Enter")
    for option in ("requireWake", "longPause", "alwaysOnTop"):
        page.locator("#" + option).check()
    page.locator("#saveSettings").press("Enter")
    expect(dialog).to_be_hidden()
    settings.press("Enter")
    for option in ("requireWake", "longPause", "alwaysOnTop"):
        expect(page.locator("#" + option)).to_be_checked()
    page.locator("#resetPreferences").press("Enter")
    for option in ("requireWake", "longPause", "alwaysOnTop"):
        expect(page.locator("#" + option)).not_to_be_checked()
    page.locator("#cancel").press("Enter")
    print("PASS session wake, pause and always-on-top controls")

    # Simulate the Windows-only monitor metadata. The real dialog must never
    # enable a new output or submit on Cancel.
    saved = []
    def status_with_access(route):
        response = route.fetch()
        data = response.json()
        data.update(access={}, paused=False)
        route.fulfill(response=response, json=data)

    def record_grant(route):
        saved.append(route.request.post_data_json["access"])
        route.fulfill(json={})

    monitors = [dict(ID="left", X=-1920, Y=0, W=1920, H=1080, DPI=96),
                dict(ID="right", X=0, Y=0, W=1080, H=1920, DPI=144)]
    page.route("**/api/status", status_with_access)
    page.route("**/api/scope", lambda route: route.fulfill(json=dict(access={}, displays=monitors)))
    page.route("**/api/access", record_grant)
    try:
        expect(page.locator("#quickAccess")).to_be_visible()
        page.locator("#quickAccess").press("Enter")
        expect(page.locator("#accessPanel")).to_be_visible()
        expect(page.locator("#wholeDesktop")).not_to_be_checked()
        page.locator("#wholeDesktop").check()
        page.locator("#accessCancel").press("Enter")
        expect(page.locator("#accessPanel")).to_be_hidden()
        assert not saved
        # Cancel leaves the old checkbox checked until the next scope response.
        # Wait for the reopened dialog before acting on its replacement controls.
        expect(page.locator("#quickAccess")).to_be_visible()
        page.locator("#quickAccess").press("Enter")
        expect(page.locator("#accessPanel")).to_be_visible()
        expect(page.locator("#wholeDesktop")).not_to_be_checked()
        page.locator("#wholeDesktop").check()
        expect(page.locator("#outputs input:checked")).to_have_count(2)
        page.locator("#outputs input").last.uncheck()
        expect(page.locator("#outputs input:checked")).to_have_count(1)
        expect(page.locator("#outputs input").first).to_be_checked()
        expect(page.locator("#wholeDesktop")).not_to_be_checked()
        page.fill("#extraMask", "10, 20, 40, 50")
        page.locator("#accessForm button[type=submit]").press("Enter")
        expect(page.locator("#accessPanel")).to_be_hidden()
        assert saved[0]["Displays"] == ["left"] and saved[0]["Mask"] == [10, 20, 40, 50]
        assert not any(saved[0][k] for k in ("Mic", "Input", "Window", "MCP", "Text", "Pixels"))
    finally:
        for route in ("status", "scope", "access"):
            page.unroute("**/api/" + route)
    print("PASS access cancellation, display exclusions and separate permissions")

    # Inspect only synthetic values. A release check must require a button
    # press, and notes returned by GitHub remain plain text.
    checks = []
    def releases(route):
        checks.append(route.request.post_data_json)
        route.fulfill(json={"Latest": "v2.0.0", "Channel": "Stable", "Notes": "<b>fixture</b>",
                            "CanStage": False, "Status": "Missing signature"})
    page.route("**/api/checkRelease", releases)
    try:
        settings.press("Enter")
        page.locator("#budgetPanel summary").press("Enter")
        expect(page.locator("#usageSummary")).to_contain_text("Daily reset")
        page.fill("#dailyLimit", "50")
        page.locator("#saveLimits").press("Enter")
        expect(page.locator("#limitResult")).to_contain_text("updated")
        page.locator("#supportPanel summary").press("Enter")
        page.locator("#makeReport").press("Enter")
        expect(page.locator("#safeReport")).to_be_focused()
        report = page.input_value("#safeReport")
        assert "OS build" in report and "127.0.0.1" not in report
        page.locator("#updatesPanel summary").press("Enter")
        assert not checks
        page.locator("#checkRelease").press("Enter")
        expect(page.locator("#releaseNotes")).to_have_text("<b>fixture</b>")
        assert not checks[0]["enabled"] and page.is_hidden("#stageRelease")
        page.keyboard.press("Escape")
        expect(settings).to_be_focused()
        expect(page.locator("#safeReport")).to_have_value("")
    finally:
        page.unroute("**/api/checkRelease", releases)
    print("PASS budget settings, local report preview and opt-in release check")

    # Intercept the diagnostic at the app boundary. CI must never reach a model.
    requests = []
    marker = "synthetic-fixture-only"

    def probe(route):
        requests.append(route.request.post_data_json)
        route.fulfill(json={"message": "Connection verified."})

    page.route("**/api/testProvider", probe)
    try:
        settings.click()
        vendor.select_option("local")
        page.fill("#model", "fixture-model")
        key.fill(marker)
        page.click("#testProvider")
        expect(page.locator("#connectionFeedback")).to_contain_text("verified")
        assert len(requests) == 1 and set(requests[0]) == {"provider"}
        assert requests[0]["provider"]["model"] == "fixture-model"
        expect(consent).not_to_be_checked()
        consent.check()
        key.fill(marker + "-changed")
        expect(consent).not_to_be_checked()
        consent.check()
        page.click("#voiceSettings summary")
        page.uncheck("#autoFloat")
        page.click("#personalize summary")
        page.select_option("#speed", "deliberate")
        page.fill("#instructions", marker)
        with page.expect_request("**/api/savePreferences") as save:
            page.click("#saveSettings")
        expect(dialog).to_be_hidden()
        assert marker not in save.value.post_data
        assert page.evaluate(
            "marker => !JSON.stringify([localStorage, sessionStorage]).includes(marker)", marker
        )
        settings.click()
        expect(consent).to_be_checked()
        vendor.select_option("openai")
        expect(key).to_have_value("")
        expect(consent).not_to_be_checked()
        vendor.select_option("local")
        expect(key).to_have_value("")
        expect(consent).not_to_be_checked()
        page.click("#cancel")

        page.reload()
        page.locator("body:not(.disconnected)").wait_for()
        settings.click()
        expect(vendor).to_have_value("offline")
        expect(key).to_have_value("")
        expect(consent).not_to_be_checked()
        expect(page.locator("#instructions")).to_have_value("")
        expect(page.locator("#speed")).to_have_value("deliberate")
        expect(page.locator("#autoFloat")).not_to_be_checked()
        page.click("#resetPreferences")
        expect(page.locator("#settingsFeedback")).to_contain_text("Preferences reset")
        expect(page.locator("#speed")).to_have_value("balanced")
        expect(page.locator("#autoFloat")).to_be_checked()
        page.click("#cancel")
    finally:
        page.unroute("**/api/testProvider", probe)
    print("PASS keyboard focus, narrow and wide settings, consent, reload and reset")
