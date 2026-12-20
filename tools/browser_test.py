"""Run the real console on loopback. Simulate audio and outages without a microphone."""
import os
import subprocess
import sys
import tempfile
import time

from playwright.sync_api import sync_playwright

from browser_settings import check_settings


def check_reviews(page, wait):
    # Two distinct synthetic previews. Switching must not share the first
    # image, and a stale review must not leave any actionable control behind.
    for width in (390, 1280):
        page.set_viewport_size({"width": width, "height": 800})
        page.click("#refresh")
        wait("!$('refresh').disabled && target.options.length === 3")
        # A pending window enumeration cannot roll back a newer selection.
        page.select_option("#window", "beta")
        page.evaluate("window.delayWindows = true")
        page.click("#refresh")
        wait("!!window.finishWindows")
        page.select_option("#window", "alpha")
        page.evaluate("window.finishWindows()")
        wait("!$('refresh').disabled && !window.finishWindows")
        assert page.input_value("#window") == "alpha"
        page.fill("#prompt", "Describe the color")
        page.press("#prompt", "Enter")
        wait("pending?.ticket === 'alpha-review' && !busy")
        assert page.evaluate("document.activeElement.id") == "review"
        assert page.is_disabled("#window")
        pixel = "$('capture').getContext('2d').getImageData(0,0,1,1).data"
        assert page.evaluate(pixel + "[0]") > 240
        page.click("#adjust summary")
        page.select_option("#newTarget", "beta")
        assert page.locator("#newTarget option[value=alpha]").count() == 0
        page.click("#switch")
        wait("pending?.ticket === 'beta-review' && !busy")
        assert page.input_value("#window") == "beta"
        assert "Beta" in page.inner_text("#scope") and "Alpha" not in page.inner_text("#scope")
        assert page.evaluate(pixel + "[2]") > 240
        switch = page.evaluate("logs.filter(([url])=>url.endsWith('/switch')).at(-1)[1]")
        assert switch == {"ticket": "alpha-review", "id": "beta"}

        page.evaluate("reviewLive=false; void poll()")
        wait("!pending && !busy && $('review').hidden")
        assert "Review ended" in page.inner_text("#status")
        assert page.is_enabled("#submit") and page.is_enabled("#window")
        assert page.evaluate("$('capture').width === 1 && !$('decisions').childElementCount")

        page.click("#submit")
        wait("pending?.ticket === 'beta-review' && !busy")
        stops = page.evaluate("stopAttempts")
        page.keyboard.press("Escape")
        wait(f"stopAttempts === {stops+1} && !pending && !offline && !stopping")
        assert page.is_hidden("#review") and page.is_enabled("#submit")
        assert not page.evaluate("logs.some(([url])=>url.endsWith('/advance'))")
    print("PASS target replacement, review focus, expiry and Escape at both widths")


def check(page, url):
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.set_default_timeout(10000)
    page.goto(url)
    connected = page.locator("body:not(.disconnected)")
    connected.wait_for()
    assert not page.evaluate("location.hash")
    check_settings(page)
    with page.expect_response("**/api/stop") as stopped:
        page.keyboard.press("Escape")
    assert stopped.value.ok
    connected.wait_for()
    page.reload()
    connected.wait_for()
    print("PASS authenticated console, settings, stop and reload")

    # Keep production CSP active. Replace only the API for simulated capture.
    page.evaluate("""() => {
        testActive = false, failuresLeft = 0, stopAttempts=0, ignoreStop=false, logs=[], delayed=false, release=null, failedStop=false;
        reviewLive = false;
        const windows = [
          {id:"alpha",title:"Alpha",app:"editor"},
          {id:"beta",title:"Beta",app:"editor"}
        ];
        window.fetch = async (url,args) => {
          const payload = JSON.parse(args.body);
          logs.push([url,payload]);
          if(url.endsWith('/windows')){
            if(window.delayWindows){
              window.delayWindows = false;
              await new Promise(resolve => {window.finishWindows = resolve});
              delete window.finishWindows;
            }
            return Response.json({windows});
          }
          if(url.endsWith('/start') || url.endsWith('/switch')){
            const frame = document.createElement("canvas");
            const ctx = frame.getContext("2d");
            ctx.fillStyle = payload.id==="alpha" ? "red" : "blue";
            ctx.fillRect(0,0,frame.width,frame.height);
            reviewLive = true;
            return Response.json({phase:"share", visual:true, ticket:payload.id+"-review",
              label:"Check window", image:frame.toDataURL("image/jpeg")});
          }
          if(url.endsWith('/status')){
           if(failuresLeft>0){failuresLeft--;throw new Error("outage");}
           const state={reviewPending:reviewLive,assistant:{active:testActive,phase:"Listening"},stream:{active:false},watch:{active:false},handsfree:false,listening:false,mcp:false};
           if(delayed){delayed=false;await new Promise(res=>release=res)}
           return Response.json(state);
          }
          if(url.endsWith('/stop')){
           stopAttempts++; reviewLive=false; if(failedStop)throw new Error('stop failed');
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
    check_reviews(page, wait)
    assert page.is_enabled("#assistant") and not errors, errors
    print("PASS stale responses, failed stop, resume and recovery")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as home, subprocess.Popen(
        [sys.argv[1]], stdout=subprocess.PIPE, text=True,
        env={**os.environ, "XDG_CONFIG_HOME": home, "XDG_CACHE_HOME": home},
    ) as app:
        try:
            url = app.stdout.readline().strip()
            with sync_playwright() as pw:
                browser = pw.chromium.launch(executable_path=os.getenv("CHROMIUM_PATH"))
                check(browser.new_page(), url)
                browser.close()
        finally:
            app.terminate()
