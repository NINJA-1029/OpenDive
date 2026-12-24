"""Exercise the shipped offline bundle using a deterministic native IPC fixture."""
import os
from pathlib import Path

from playwright.sync_api import sync_playwright

bundle = Path(__file__).resolve().parents[1] / "frontend" / "bundle"
css = (bundle / "island.css").read_text(encoding="utf-8")
js = (bundle / "island.js").read_text(encoding="utf-8")
fixture = """
<!doctype html><meta charset=utf-8>
<meta http-equiv="Content-Security-Policy" content="default-src 'none';script-src 'nonce-testkey1';style-src 'unsafe-inline';font-src data:;img-src data:;base-uri 'none';form-action 'none'">
<style>STYLE #root{width:180px;height:44px;margin:20px auto}body{background:#829fc4}</style>
<div id=root></div>
<script nonce="testkey1">
window.log=[];
Object.defineProperty(navigator,"hardwareConcurrency",{value: 4});
window.chrome??={};
window.chrome.webview={postMessage(raw){
  const m=JSON.parse(raw);
  if(m.key!=='testkey1')throw Error('Missing session key');
  if(m.op==='size'){
    window.lastSize=m;
    if(window.holdSize)return;
    root.style.width=m.width+'px';
    root.style.height=m.height+'px';
  }else log.push(m)
}};
</script><script nonce="testkey1">SCRIPT</script>
"""
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.getenv("ISLAND_CHROMIUM"))
    page = browser.new_page(viewport={"width": 720, "height": 520})
    page.set_default_timeout(4000)
    errors = []
    page.on("pageerror", lambda e: errors.append(str(e)))
    page.on("request", lambda r: errors.append(r.url) if r.url.startswith("http") else None)
    page.set_content(fixture.replace("STYLE", css).replace("SCRIPT", js))

    def event(**data):
        page.evaluate("e => islandReceive(e)", data)

    def reply(op, value=None, error=None):
        seq = page.evaluate("op => log.filter(m=>m.op===op).at(-1)?.seq", op)
        assert seq, op
        event(seq=seq, value=value, error=error)

    def check(state, width, height):
        page.locator(".state-" + state).wait_for()
        page.wait_for_timeout(480)
        box = page.locator("main").bounding_box()
        assert (box["width"], box["height"]) == (width, height), (state, box)
        assert page.locator("section").evaluate("el => el.scrollWidth <= el.clientWidth+1"), state
        if os.getenv("ISLAND_SHOTS"):
            page.locator("main").screenshot(path=f"{os.environ['ISLAND_SHOTS']}/{state}.png")
        print(state, width, height, flush=True)

    s = dict(epoch=0, voice={"active": False}, stream={"active": False},
             window=False, input=True, allowMic=True, whisper=True, qwen=True)
    event(status=dict(s, askSession=True, input=False, allowMic=False, qwen=False))
    check("settings",460,256)
    if os.getenv("ISLAND_SHOTS"):
        page.locator("main").screenshot(path=f"{os.environ['ISLAND_SHOTS']}/launch.png")
    assert not page.get_by_label("Low power").is_checked()
    page.get_by_text("Customize").click()
    assert page.locator(".permission-grid input:checked").count() == 5
    follow = page.get_by_label("Voice + all displays")
    assert not follow.is_checked()
    follow.check()
    remember = page.get_by_label("Remember access")
    assert remember.is_checked()
    remember.uncheck()
    page.get_by_text("Allow until quit", exact=True).click()
    assert page.evaluate("log.filter(m=>m.op==='access').at(-1).remember === false")
    reply("access", error="Retry settings")
    page.get_by_text("Retry settings", exact=True).wait_for()
    remember.check()
    page.get_by_text("Allow & remember", exact=True).click()
    assert page.evaluate("['follow','remember','session','mic','window','input','qwen','pixels'].every(k=> log.filter(m=>m.op==='access').at(-1)[k])")
    reply("access")
    event(status=s)
    check("collapsed",180,44)
    event(status=dict(s, setup=dict(label="Ollama 24%", detail="Downloading Ollama", running=True)))
    page.get_by_text("Ollama 24%", exact=True).click()
    page.get_by_text("Pause setup", exact=True).click()
    reply("pauseSetup")
    event(status=dict(s, setup=dict(label="Setup paused", detail="Retry to continue Ollama and Qwen setup.", retry=True)))
    page.get_by_text("Retry setup", exact=True).click()
    reply("retrySetup")
    event(status=dict(s, setup=dict(label="Qwen 50%", detail="Qwen layer · 900 of 1800 MB", running=True)))
    page.get_by_text("Qwen layer · 900 of 1800 MB", exact=True).wait_for()
    page.mouse.move(1, 1)
    page.get_by_label("Back", exact=True).click()
    page.get_by_title("Collapse", exact=True).click()
    page.mouse.move(1, 1)
    event(status=s)
    check("collapsed", 180, 44)
    page.evaluate("window.orb = document.querySelector('.ai-orb')")
    page.locator("main").hover()
    assert not page.evaluate("document.querySelector('main').classList.contains('light')")
    page.locator(".state-hover").wait_for()
    assert page.evaluate("window.lastSize.width===240")
    assert page.evaluate("!window.lastSize.reduced && orb === document.querySelector('.ai-orb')")
    page.mouse.move(1, 1)
    page.locator(".state-collapsed").wait_for()
    assert page.evaluate("window.lastSize.width===180")
    assert page.evaluate("orb === document.querySelector('.ai-orb')")
    page.locator("main").hover()
    check("hover", 240, 48)
    # Simulate the intermediate native client sizes, including mid-hover
    # reversals. The original controls must survive each change of direction.
    samples = page.evaluate("""async () => {
      const paint = () => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const hint = document.querySelector('.shortcut');
      const samples = [];
      for (const w of [240, 230, 220, 210, 180, 210, 220, 230, 240]) {
        root.style.width = w + 'px';
        await paint();
        samples.push(Number(getComputedStyle(hint).opacity));
        if (orb !== document.querySelector('.ai-orb')) throw Error('orb replaced');
      }
      return samples;
    }""")
    assert samples == samples[::-1] and samples[0] == 1 and samples[4] == 0, samples
    assert samples[:5] == sorted(samples[:5], reverse=True) and 0 < samples[1] < 1, samples
    # Hold the host small while the destination mounts. Text should already
    # have the final line lengths even before WebView2 catches up.
    page.evaluate("window.holdSize = true")
    page.get_by_text("Ask OpenDive").click()
    page.locator(".state-command").wait_for()
    assert page.evaluate("""() => {
      const panel = document.querySelector('section');
      const stable = panel.offsetWidth === 618 && panel.offsetHeight === 314 && root.offsetWidth === 240;
      root.style.width = lastSize.width + 'px';
      root.style.height = lastSize.height + 'px';
      window.holdSize = false;
      return stable;
    }""")
    check("command", 620, 316)
    page.get_by_title("Settings", exact=True).click()
    check("settings", 460, 256)
    assert page.get_by_text("Whisper · English").is_visible()
    page.get_by_text("Check model", exact=True).click()
    reply("checkQwen")
    page.get_by_text("Qwen3-VL 2B installed in Ollama.").wait_for()
    page.get_by_label("Back", exact=True).click()
    page.locator("textarea").fill("Explain gravity")
    page.get_by_text("Ask Qwen", exact=True).click()
    reply("ask", dict(phase="done", label="Gravity attracts masses.", detail="Qwen3-VL · local answer"))
    page.get_by_text("Gravity attracts masses.", exact=False).first.wait_for()
    reply("history", [])
    event(open=True)
    page.get_by_title("Ghost mode").click()
    check("idle", 48, 48)
    event(open=True)
    page.locator("textarea").fill("Open calculator")
    page.locator("textarea").press("Enter")
    check("thinking", 300, 48)
    reply("start", dict(ticket="t", label="Open calculator", phase="approve",
                        round=1, detail="Launch the Windows application."))
    check("approval", 460, 180)
    page.get_by_text("Pause", exact=True).click()
    assert page.get_by_text("Approve step").is_disabled()
    page.get_by_text("Resume", exact=True).click()
    page.get_by_text("Approve step").click()
    check("executing", 420, 56)
    reply("advance", dict(label="Open calculator", phase="done", detail="Input dispatched."))
    check("success", 320, 56)
    page.get_by_title("View result").click()
    check("timeline", 620, 420)
    reply("history", [])
    event(open=True)
    page.get_by_title("Start microphone").click()
    reply("mic")
    for j in range(42):
        event(status=dict(s, mic=True, peak=(j * 7) % 43,
                          voice={"active": True, "phase": "Listening"}))
        page.wait_for_timeout(28)
    check("listening", 360, 56)
    page.get_by_label("Stop all").click()
    check("executing", 420, 56)
    assert page.get_by_text("Stopping…").is_visible()
    page.mouse.move(1, 1)
    reply("stop")
    event(status=dict(s, epoch=1))
    check("collapsed", 180, 44)
    event(status=dict(s, epoch=1, stream={"active": True, "changed": 1, "title": "Notepad"}))
    check("observation", 440, 56)
    event(status=dict(s, epoch=1, stream={"active": False, "error": "Window closed"}))
    check("error", 420, 100)
    assert not errors, errors
    browser.close()
