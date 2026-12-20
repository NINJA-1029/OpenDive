"""Run the real console on loopback. Simulate audio and outages without a microphone."""
import os
import subprocess
import sys
import time

from playwright.sync_api import sync_playwright


def check(page, url):
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.set_default_timeout(10000)
    page.goto(url)
    connected = page.locator("body:not(.disconnected)")
    connected.wait_for()
    assert not page.evaluate("location.hash")
    for width in (390, 768, 1280):
        page.set_viewport_size({"width": width, "height": 800})
        page.click("#settings")
        page.select_option("#vendor", "local")
        assert page.is_visible("#cloudVoice") and not page.is_checked("#cloudVoice")
        page.click("#cancel")
    page.keyboard.press("Escape")
    connected.wait_for()
    page.reload()
    connected.wait_for()
    print("PASS authenticated console, settings, stop and reload")

    # Keep production CSP active. Replace only the API for simulated capture.
    page.evaluate("""() => {
        testActive = false, failuresLeft = 0, stopAttempts=0, ignoreStop=false, logs=[], delayed=false, release=null, failedStop=false;
        window.fetch = async (url,args) => {
          const payload = JSON.parse(args.body);
          logs.push([url,payload]);
          if(url.endsWith('/status')){
           if(failuresLeft>0){failuresLeft--;throw new Error("outage");}
           const state={assistant:{active:testActive,phase:"Listening"},stream:{active:false},watch:{active:false},handsfree:false,listening:false,mcp:false};
           if(delayed){delayed=false;await new Promise(res=>release=res)}
           return Response.json(state);
          }
          if(url.endsWith('/stop')){
           stopAttempts++; if(failedStop)throw new Error('stop failed');
           if(!ignoreStop)testActive=false;
          }
          if(url.endsWith('/assistant'))testActive=payload.enabled;
          return Response.json({});
        }
    }""")

    def wait(condition):
        deadline = time.monotonic() + 12
        while not page.evaluate(condition):
            if time.monotonic() >= deadline:
                raise AssertionError(condition)
            page.wait_for_timeout(40)

    page.click("#settings")
    page.select_option("#vendor", "local")
    for field, value in [("#model", "test"), ("#endpoint", "http://127.0.0.1:8000/v1")]:
        page.check("#cloudVoice")
        page.fill(field, value)
        assert not page.is_checked("#cloudVoice")
    page.evaluate("$('prefs').requestSubmit()")
    page.click("#assistant")
    wait("voiceActive && !voiceChanging")
    assert page.evaluate("logs.find(([url])=>url.endsWith('/assistant'))[1].provider.vendor") == "offline"
    page.evaluate("failuresLeft=1; void poll()")
    wait("offline && document.body.dataset.voice==='Unknown'")
    assert page.is_visible("#stop") and page.is_hidden("#assistant")
    wait("!offline && voiceActive")
    assert page.evaluate("stopAttempts") == 0
    print("PASS consent resets and transient outage")

    page.evaluate("delayed=true; void poll()")
    wait("!!release")
    page.click("#assistant")
    wait("!offline && !voiceActive")
    page.evaluate("release()")
    assert not page.evaluate("voiceActive || busy || offline")
    page.click("#settings")
    page.check("#cloudVoice")
    page.evaluate("$('prefs').requestSubmit()")
    page.click("#assistant")
    wait("voiceActive && !voiceChanging")
    assert page.evaluate("logs.filter(([url])=>url.endsWith('/assistant')).at(-1)[1].provider.vendor") == "local"
    page.evaluate("failuresLeft=3; ignoreStop=true; void poll()")
    wait("stopping && !polling && offline && stopAttempts===2")
    assert page.is_hidden("#assistant")
    page.evaluate("ignoreStop=false; failedStop=true; document.dispatchEvent(new Event('visibilitychange'))")
    wait("stopAttempts===3 && !polling && offline")
    page.evaluate("failedStop=false; document.dispatchEvent(new Event('visibilitychange'))")
    wait("!offline && !voiceActive && !busy && !stopping")
    assert page.is_enabled("#assistant") and not errors, errors
    print("PASS stale responses, failed stop, resume and recovery")


if __name__ == "__main__":
    with subprocess.Popen([sys.argv[1]], stdout=subprocess.PIPE, text=True) as app:
        try:
            url = app.stdout.readline().strip()
            with sync_playwright() as pw:
                browser = pw.chromium.launch(executable_path=os.getenv("CHROMIUM_PATH"))
                check(browser.new_page(), url)
                browser.close()
        finally:
            app.terminate()
