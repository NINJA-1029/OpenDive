# OpenDive for Windows

[![Windows build](https://github.com/NINJA-1029/OpenDive/actions/workflows/windows.yml/badge.svg)](https://github.com/NINJA-1029/OpenDive/actions/workflows/windows.yml)

OpenDive 0.3.3 preview is a portable desktop assistant for Windows 10 and 11 on x64. Start a voice conversation or use the console to review a desktop task. Common voice commands work offline and run automatically. A vision model can answer questions about a window or propose the next step in a longer task.

## Get started

1. Open the [Windows builds](https://github.com/NINJA-1029/OpenDive/actions/workflows/windows.yml), select the successful run for the branch you want and download **OpenDive-Windows-x64** under Artifacts. GitHub may require sign-in.
2. Extract the ZIP and run **OpenDive.exe** as a standard user. This build is unsigned. Check its origin and checksum before running. No installation, development tools or model account are needed.
3. Type **Open Notepad** in Preview and press Enter. Close the preview with **×**. To launch it, change the mode to **Drive**, press Enter and select **Run step**.
4. In a disposable document, click inside the editing area. Return to OpenDive, refresh **Target**, pick the Notepad window, and try **Type Hello, world!**. Check the text before approving. Windows may ask you to switch to the target within seven seconds.
5. Press **Esc** or click **Stop** to cancel. Stopping cannot undo input already sent. Closing the window exits by default. If you enable tray mode, choose **Quit OpenDive** in the tray to exit.

The interface opens in a Microsoft Edge or Chrome app window. A current default browser is the fallback. The Go process serves bundled assets on a random local port. It checks the origin, host and a random session token. With the default settings, closing the page signals shutdown after a short reload grace period. If the browser crashes, capture stops about 90 seconds after the last successful status check, even if the island is visible. A minimized console can keep running as long as it checks in. If a status check fails, the console shows that microphone and sharing status are unknown. After three consecutive failures it requests a stop and retries until the service confirms capture has ended. The island stop button and Esc work independently of the page. A fully suspended browser may trigger the 90-second safeguard.

## Continuous assistant

Choose **Start listening** once. The console minimizes into a translucent, always-on-top island on Windows. Wait for **Listening**, then speak normally. Most local commands work directly. Say “OpenDive” before typing or asking a model a question. Click the island to reopen the console. The square ends the session. If spoken questions are enabled, the island shows the provider below the listening state. You can disable automatic minimization in **Settings**. Drag the island between displays. Middle-click or press **Ctrl+Alt+D** to dock it at the top of the current display. **Ctrl+Alt+O** restores the console while the island is visible. Windows may reserve a shortcut for another app. The island respects Windows animation settings.

In Settings, enable **Stay in the tray when I close the console** to keep continuous voice and its selected model active after closing the window. Live sharing ends on close. The tray menu shows microphone and sharing status. Choose **Pause all capture** to stop, or **Listen offline** to start without a model. Locking Windows stops capture. Resume explicitly after unlocking. Launch at sign-in is a separate opt-in and always starts with the microphone off. Disable it before moving or removing the executable.

| Say | Result |
| --- | --- |
| “Open Calculator”, “Open Notepad”, “Open Paint”, “Open Clock” | Launch a built-in application |
| “OpenDive, type hello there” | Enter text in a focused Notepad edit control |
| “Scroll down two”, “page up” | Navigate the active supported browser or Notepad |
| “Next tab”, “new tab”, “zoom in”, “reset zoom” | Control the active Chrome, Edge, Brave or Firefox window |
| “Pause music”, “resume music” | Pause or play the active Windows media session. If its state or controls are unavailable, playback stays unchanged. |
| “Volume down”, “next track”, “toggle playback” | Send a Windows volume or media key |
| “What time is it?”, “What day is it?” | Get a local spoken answer |
| “Stop talking” or “hold on” | Pause speech and keep recent question context for a follow-up |
| “Cancel”, “forget that” or “never mind” | Interrupt the turn and clear follow-up context |
| “Stop listening” or “go to sleep” | End the voice session |

“Pause” alone interrupts OpenDive. Say “pause music” or “resume music” for a media player. These requests use Windows media session controls. A player that only offers a toggle needs the explicit “toggle playback” command. OpenDive does not request track names.

Say or type **help** for local commands. Try “go to top” in a browser or “end of line” in Notepad. Say “page down then zoom in” to chain two or three allowed commands. Keep focus steady. Launch an app only as the last step. Dictate text separately.

A short pause groups local command fragments. Keep the cue and your question in one utterance. A new phrase replaces a pending cued request. Starting another phrase cancels pending work. During playback, the first recognized words that differ from the reply interrupt it. Say “OpenDive” and ask a follow-up within 45 seconds to use recent conversational context. Pausing does not restart the timer. Say “OpenDive, actually describe the sea” to correct a question. Use a headset if the microphone picks up the speakers. Recognition can miss words, including stop commands. Press **Esc** for an immediate local stop. Input already sent cannot be undone.

**Voice runs supported commands automatically, even when Console mode says Preview.** Anyone nearby can trigger them. Voice does not take screenshots, read the clipboard or grant execution to model responses. Typing, navigation and scrolling check the foreground window and focused control from speech onset. A missing speech-start event or a detected change of window, process or edit field cancels targeted input. Keep focus steady until the command completes. App launches and media commands work independently of the focused app. Stop voice to use reviewed Console actions, Live sharing or MCP clients.

### Voice setup and corrections

Open **Settings → Voice & floating island → Refresh devices**. Choose a microphone, recognition language and reply voice, then select **Apply devices now**. Choices last for this run. A named microphone must have a unique Windows device name. If it disappears, reconnect it or explicitly select another input. The input check shows a one-second peak. Playback uses a fixed local phrase. Neither test sends audio to a provider. Recognition language affects dictation. Commands remain in English.

- Choose spoken, short or captions-only replies. Say “quiet” to mute playback, “speak replies” to resume, “repeat” for the current segment or “continue” for the next one. The console shows the whole answer. The island shows status only. Replies expire after 45 seconds.
- Focus a Notepad text field and say “OpenDive start draft”. Wait for **Drafting**. Speak phrases separately. Try “comma”, “period”, “new paragraph”, “scratch that”, “replace last phrase with Monday” or “literal scratch that”. Say “insert draft” to insert once or “discard” to clear it. Changing focus cancels drafting. If interrupted during insertion, check the document for partial text.
- Local commands still work during a model outage. Say “retry” only when offered for a current question. A different request or Stop clears that option. Retrying a question sends text only.

### Spoken questions and privacy

- For conversation, open **Settings** and configure a provider, including a local OpenAI-compatible model if preferred. For any provider, enable **Use this provider for spoken questions**. **Test connection** sends only a synthetic question to the chosen provider. Fees may apply. API keys, instructions and model consent stay in memory. Changing the provider, key, model ID or local endpoint clears voice consent. Only action speed and automatic minimization are saved as general preferences. **Reset preferences** clears them and disconnects the model. Tray and sign-in preferences are separate. A local server may forward requests. Choose a model that can return JSON.
- Speech recognition and synthesis use Windows desktop speech. The assistant sends no microphone audio to a model. With a model enabled for voice, questions beginning with “OpenDive” and recent addressed context can go to that provider as text. Check the destination on the island before speaking. Say “forget that” to clear recent context. The cue does not identify the speaker. Nearby speech may be picked up in the same utterance. Fees may apply.
- A local filter checks new speech and recent context for common credential, financial and personal data patterns. Blocked turns clear conversation context. OpenDive never switches providers to retry a voice question. The filter can miss sensitive details, especially across languages and speech fragments. It can also block harmless requests, including a year spoken alone. Avoid confidential conversations while listening. End the session before handling private information.
- Windows needs a microphone, a desktop speech language pack and Windows PowerShell with System.Speech. Check desktop microphone permissions if recognition fails. A managed computer may block PowerShell or compilation of the speech callbacks.

## Console modes

Use the selector under the text box. The window picker opens for modes that may need a target and when a model is configured. In offline Preview, use the window icon to choose a target. Window titles load only on demand. Click the OpenDive logo to return home. Session Activity hides literal Type commands. Other prompts and results can remain visible until cleared.


| Mode | Behavior |
| --- | --- |
| Preview | Shows the proposed step without sending input. Offline previews can run without a target. |
| Guide | Points to a location or describes a step for you to perform. Keep the target visible beside OpenDive. |
| Drive | Uses the foreground mouse and keyboard for one approved step. Leave the mouse and keyboard idle during typing or dragging. |
| Background | Sends messages directly to compatible Windows controls. Focus a text field before switching away. Some apps ignore messages. Use Drive for dragging and modified shortcuts. |

## Offline command examples

| Action | Commands |
| --- | --- |
| Launch | `open notepad`, `open calculator`, `open paint`, `open file explorer` |
| Text | `type Hello, world!`, `type வணக்கம்` |
| Keys | `press enter`, `press ctrl+shift+t`, `press control s` |
| Navigation | `new tab`, `next tab`, `previous tab`, `close tab`, `go back`, `go forward`, `refresh` |
| Editing | `find`, `select all`, `copy`, `paste`, `cut`, `undo`, `redo`, `save` |
| View | `scroll down`, `scroll up 5`, `page down`, `zoom in`, `zoom out`, `reset zoom` |
| Pointer | `click 500 500`, `double click 350 420`, `right click 600 300`, `move 100 100` |
| Drag | `drag 200 200 to 700 800` |

Use one command at a time. Coordinates range from 0 to 1000 across the entire window, including the frame. The center is 500 500. Scroll accepts 1 through 12 notches. Typing supports one line up to 1,000 Unicode characters. Check the effect of shortcuts in the target app.

## Dictation and Live

Each selected-window capture runs in one disposable process with a five-second timeout. Cancellation terminates the helper. A new request waits up to 500 ms for the slot and then has its own five-second budget, plus Windows process teardown. If recovery is still in progress, retry the selected window. OpenDive never substitutes desktop pixels. On Windows, run `go test -v -run TestRepeatedCaptureRecovery` to log recovery time, parent handles and private bytes for each cycle.

In **Live**, start a selected window stream at 1–5 FPS. A detected title change stops capture and clears the frame. Refresh and select the window again to resume. Pages and tabs with the same title can still change content. Keep private material out of a shared window. Watch with AI can share changed frames automatically up to 60 times per run. Enabling MCP lets trusted clients read the shared window and request actions through `OpenDive.exe mcp`. Pairing temporarily writes a token in the user cache under `OpenDive/session.json`. Disconnect to revoke it. Wake-word dictation in Live requires “OpenDive” before each command.

Click the microphone icon or press **Ctrl+Alt+Space** for one utterance. Wait for the listening state, speak, then review the transcript before submitting. Use **Settings** at the top right for spoken replies. Dictation and playback use the installed Windows desktop speech components through Windows PowerShell. They need an installed speech pack and appropriate audio devices. If the shortcut is taken, use the microphone button. Check desktop microphone permissions if listening fails.

## Screen questions and multistep tasks

1. Choose a provider in **Settings**. Enter an available vision model ID for OpenAI, Anthropic, Google Gemini or OpenRouter and its API key. For a local server choose **Local** and provide an OpenAI-compatible HTTP loopback base such as `http://127.0.0.1:11434/v1` or `http://127.0.0.1:1234/v1`. Load a model that accepts images and emits JSON.
2. Select a visible window and ask a question such as “Which tab contains the font settings?” Recognized offline commands always take the local path.
3. Check the image and destination before sharing. **Actual size** lets you inspect details. Sending shares the displayed JPEG, your request and prior actions in that task. The selected service may charge for requests. Audio stays on the device.
4. For a proposed pointer action, inspect the target ring. Verify the exact text, keys or destination before approving any action. Drive and Background take a new local capture before model actions to detect large changes. They offer a new image for review after each step, for up to eight actions. Reviews expire after three minutes.

## Limits and privacy

- Settings, API keys and activity are kept in session memory. The optional Codex CLI vision integration uses a temporary image file. OpenDive writes no task log. Do not share your local session URL. The browser and your chosen provider have their own storage policies.
- Screenshots have no automatic redaction. Keep sensitive information out of view. Never ask the assistant to enter passwords or approve payments. Standard password edits are checked before typing. Custom fields and small visual changes may evade detection.
- A live stream captures one selected window. Console vision captures on demand. Minimized, elevated, protected or GPU-rendered apps may be unavailable or produce incomplete images. Refresh and reselect after resizing. A posted message does not prove the target accepted it.
- Model accuracy varies. Review Console actions and shared images carefully. OpenDive provides no general shell.

## Merge checks

The required `verify` check waits for every job in the Windows desktop workflow. A failure, skipped job or cancellation prevents a green result. The workflow runs on pull requests, pushes to main, manual dispatch and weekly. The weekly run increases concurrent stream and cancellation stress tests from 5 to 300 repetitions.

- Both Windows runners run native tests and verify executable identity, package checksums and the packaged MCP process. These are server runners. Real audio devices still need a separate Windows test.
- Linux runs the full suite with the race detector, shuffled tests, focused voice, privacy and provider checks, and CPU and allocation benchmarks. Timing and allocation trends appear in the job summary. Duplicate frame polling must allocate nothing.
- Chromium exercises the local console, consent settings, outages and recovery. Audio and provider responses are simulated. The browser dependencies in `tools/requirements.txt` are pinned for CPython 3.15 on Linux x64.
- CodeQL scans Go, JavaScript, Python and workflows. The gate rejects high and critical security findings and error-level results. Gitleaks scans reachable history with redacted output. The single historical exception identifies a synthetic MCP token fixture. New occurrences are still scanned.
- Dependency review checks pull requests for high or critical vulnerabilities. Govulncheck checks reachable Windows Go code. Dependabot checks Go modules, Actions and browser dependencies weekly after its configuration reaches main.

Run `go test -race ./...` and `go test -run '^$' -bench . -benchmem .` on a development host. Use `go test -v ./...` to distinguish individual cases from their parent suites. For the browser check on Linux x64, use a fresh Python environment and run the following commands from the repository root.

```sh
python -m pip install --require-hashes --only-binary=:all: -r tools/requirements.txt
python -m playwright install --only-shell chromium
go build -o /tmp/opendive .
python tools/browser_test.py /tmp/opendive
```

## Build and verify

The application uses the Go standard library. The release script uses the Python standard library for Win32 resources and packaging. Windows CI uses Go 1.27.5 and Python 3.15.3. The workflow pins each GitHub Action to a release commit and lists its version beside the pin.

```powershell
go vet ./...
go test -count=1 ./...
python tools/package.py
Get-FileHash .\dist\OpenDive.exe -Algorithm SHA256
```

The package is written to `dist/OpenDive-Windows-x64.zip` with the executable, this guide, the Go runtime license and SHA-256 hashes. The script can cross-compile from Linux. Running `go run .` on a non-Windows host prints a local development URL for testing the interface and preview logic. Desktop operations require Windows.

See [the implementation plan](PLAN.md). To check overlap with an external source ZIP, run `python tools/similarity.py path/to/archive.zip`. The script case-folds source text, splits it into words and punctuation, and counts each project token covered by any matching sequence of at least 12 tokens once. The comparison includes comments, ignores whitespace, and keeps file boundaries. Use `--width 8` for a shorter matching threshold. It reports both app-only and all-source coverage. It measures literal overlap, not semantic similarity.


## Windows audio verification

Use synthetic prompts in a private room. Record the OpenDive version and commit, Windows build, speech language, input and output models, driver versions, volume, noise conditions and trial number. Keep names, device IDs, recordings and transcripts out of published reports.

### Interruption and timing

From a Windows source checkout with Go installed, run the opt-in test below. It opens the default microphone and speakers and uses fixed local replies. Desktop actions and external model calls are disabled. Normal builds and CI never start this test.

```powershell
go test -count=1 -tags audiohardware -run '^TestAudioHardware$' -v
```

1. Wait for the ready signal and say “OpenDive, describe the sky.”
2. After at least two seconds of audible playback, interrupt with “OpenDive, actually describe the sea.” Stay silent until the test finishes. Expect the sky reply to stop and only one sea reply to play.
3. Repeat with a headset and with the laptop microphone and speakers. Run each combination in quiet conditions, with steady background noise and with a soft voice. Include a silent listening interval to check for self-triggering.
4. Record software timings separately from audible latency. For audible measurements, use a synchronized local two-channel trace with your voice and speaker or headset output on separate channels. Measure from the first sound of the correction to the last sound of the interrupted reply, then from the last sound of the correction to the first sound of the new reply. Report milliseconds for each trial. Mark missing or overlapping boundaries as inconclusive. Discard the trace after measuring.

### Recovery in the packaged app

Use offline mode and the local “What time is it?” command. Test each condition separately.

| Condition | Expected result |
| --- | --- |
| Deny desktop microphone access, then start listening | A clear failure appears. Restore permission and start again. |
| Unplug the active input or output during a reply | Confirm playback and capture status. Stop, reconnect and restart if Windows does not switch cleanly. |
| Sleep during a reply, then resume after 90 seconds | The expired session ends. Reopen if necessary. No queued command should run. |
| Restart after a failed recognition session | A fresh question works without an old reply, stale action or duplicate speaker. |
| Stop from the island while speaking | Playback ends and Windows releases microphone access. |

For each failure, record the case, setup, ordered steps, expected and actual result, frequency and whether restarting restored operation. Report these under [issue #8](https://github.com/NINJA-1029/OpenDive/issues/8). Leave untested combinations marked pending.
