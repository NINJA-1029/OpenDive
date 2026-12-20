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
