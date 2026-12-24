# OpenDive for Windows

[![Windows build](https://github.com/NINJA-1029/OpenDive/actions/workflows/windows.yml/badge.svg)](https://github.com/NINJA-1029/OpenDive/actions/workflows/windows.yml)

OpenDive 0.3.3 preview is a portable desktop assistant for Windows 10 and 11 on x64. Start a voice conversation or use the console to review a desktop task. Common voice commands work offline and run automatically. A vision model can answer questions about a window or propose the next step in a longer task.

## OpenDive Session for Windows x64

Quit your previous OpenDive from the system tray, extract the whole ZIP and run **OpenDiveSession.exe**. Choose **Allow & remember** once to restore local permissions on normal and tray launches. Uncheck **Remember access** for a single session. OpenDive refuses elevated desktop and HTTP server launches. The pipe-only MCP relay forwards requests to a separately authorized desktop process. Mic, app control, local Qwen, window capture and sharing selected frames with Qwen are all selected. Choose **Customize** for individual switches or **Not now** to skip. Low power starts off. The Windows reduced motion preference is respected.

Permission alone starts neither recording nor capture. Click the mic to listen. Local voice commands can run immediately. A connected headset mic takes priority, then the Windows default recording input. If several headset mics are available, the Windows preferred headset wins, otherwise the first headset reported by Windows is used. Output-only headphones cannot provide a microphone. Drivers that report no headset information may require setting the Windows default. Changing inputs discards the unfinished phrase. With Qwen vision and app control enabled, choose **Desktop · primary** or opt into **Voice + all displays** to follow the active display and choose **Run on desktop** or press Enter. The task can act immediately across visible apps without individual approvals. Local commands use the focused app. For visual tasks local Ollama gets one masked display and recent actions, up to 12 steps or 85 seconds. Esc or the stop button cancels the task. Elevated target windows and protected desktops are excluded. Terminals are excluded by default; see the experimental CLI opt-in below. Visual steps are discarded and replanned after a focus or screen change, up to three retries; persistent changes stop before input. Direct commands still stop on a changed target.  **Ask Qwen** sends text only. Select a specific window to use reviewed steps instead. Screen capture masks recognized text, the edges and your custom region.

**Esc** and the stop square stop current activity without expiring the session. Use settings → **Revoke access** to clear current and remembered permissions. Quitting, locking Windows or a protected-window privacy check can clear active access. Saved choices remain in the user configuration folder under OpenDive/island-access.json until revoked. The advanced console uses its separate timed grants, which replace session access if applied. A minimized tray app is still running.
### Experimental terminal opt-in

Terminal access is off by default. For the local desktop loop, set `OPENDIVE_ENABLE_CLI=1` in the OpenDive process environment before launch. For example, in PowerShell set `$env:OPENDIVE_ENABLE_CLI = "1"` and launch the built executable from that same shell after quitting any running instance. The planner is instructed to use a terminal only for explicitly requested CLI work.

This is not a sandbox. Commands can read or change files and use the network without per-command review. The elevated-window check remains, but a terminal can host an elevated child that the check does not detect. Esc or Stop cancels the OpenDive task, not necessarily commands or child processes already started. Use only on a test device where these limitations are acceptable.

### Automatic Ollama setup

Quit the old OpenDive from its tray menu. Extract the entire ZIP and open **OpenDiveSession.exe**. Keep the whisper folder alongside it. The first normal launch checks the local Ollama server and starts an installed copy if necessary. When missing, OpenDive downloads the [official per-user Windows installer](https://github.com/ollama/ollama/releases/tag/v0.40.25), verifies the pinned size and SHA-256 before running it, then asks Ollama to pull qwen3-vl:2b-instruct. Allow about 4 GB of downloads on a fresh PC and extra room for unpacking. Windows may show a publisher prompt. No PowerShell setup is required.

Click the progress label for details and Pause setup or Retry setup. If you pause during installation, the installer finishes before setup pauses. Retrying the installer restarts its download. Ollama handles partially downloaded model layers. Once setup succeeds, later launches check locally and avoid silently reinstalling anything you removed. The regular Ollama installation and downloaded models remain on your PC when you quit. The tray-only startup and diagnostics modes do not start downloads.

Installation does not itself grant access. Follow the Voice instructions below for commands, skipping the manual Ollama installation.

Build with the same cache as Voice and `python tools/package.py --auto`. The automatic downloads are enabled only for this edition.

## OpenDive Voice for Windows x64

Quit the previous OpenDive from its tray icon. Extract the entire Voice ZIP into a new folder, keeping the whisper directory next to OpenDiveVoice.exe. Start OpenDiveVoice.exe. The island settings should show **Whisper · English**. If the CLI fails to load, install the [Microsoft Visual C++ x64 runtime](https://aka.ms/vs/17/release/vc_redist.x64.exe).

1. In island settings choose Allow & remember. The microphone is selected automatically. Click the mic, speak a short English phrase, then pause for about 0.65 seconds. Wait for transcription before speaking again. Each phrase runs through the bundled CPU model locally. Speech over 12 seconds is discarded. Stop using the square button or Escape.
2. App control allows immediate execution of recognized desktop commands like “Open calculator”. Use it only when you want that behavior. The dashboard uses its existing recognition settings.
3. For optional local answers install [Ollama for Windows](https://ollama.com/download/windows), run `ollama pull qwen3-vl:2b-instruct` in PowerShell and leave Ollama running. Use Check model and allow Local Qwen. Use Ask Qwen for text or say “OpenDive, explain gravity” with the mic active. The island sends questions to 127.0.0.1 port 11434. Microphone audio stays out of model requests.
4. For images also grant Window capture and Share frames. Select the target window and use Qwen vision. The island skips frame review for the built-in local Qwen destination. Island session grants have no countdown. Keep all permissions you need checked.

To reproduce this variant, put [whisper-bin-x64.zip](https://github.com/ggml-org/whisper.cpp/releases/download/b5907/whisper-bin-x64.zip) and [ggml-base.en-q5_1.bin](https://huggingface.co/ggerganov/whisper.cpp/resolve/5359861c739e955e79d9a303bcbc70fb988958b1/ggml-base.en-q5_1.bin) under dist/voice-cache. Run `python tools/package.py --voice` with Go on PATH. It checks both SHA-256 hashes and packages the committed frontend bundle. Ollama and Qwen weights are installed separately.

## Get started with the Stitch island

1. Quit the older OpenDive from the tray. Extract the ZIP into a new folder. Start **OpenDiveStitch.exe** as a standard user. The standard release package uses **OpenDive.exe**. This Windows x64 preview is unsigned. Check its origin before running.
2. Look for the glowing blue orb and **Ask OpenDive** at the top center. The Microsoft Edge WebView2 Runtime is required for this design. If the runtime is missing or the page fails to initialize, the native fallback uses the earlier black bar with a cursor. The frontend bundle includes its fonts and icons. It works offline.
3. Click the capsule. Select the gear and enable only the local permissions you want. Saving permissions replaces existing grants and stops the previous session. With all permissions enabled, type **Open calculator** and choose **Run on desktop** to launch it immediately. Choose **Window capture** and a target window for window-specific tasks. Text file drops (.txt, .md, .csv or .json up to 5,500 bytes) fill the editable draft. Review the text before submitting.
4. Enable **Mic**, click the mic and say “what time is it”. With app control enabled, supported voice commands like “open calculator” run immediately. The animated waveform reflects Windows input levels. If silent, stop capture, check Windows desktop microphone permissions, and choose an input in settings. Use an English Windows desktop speech pack.
5. Press **Esc** or the square to stop. Wait for confirmation. Stopping cannot recall input already sent. Session grants remain available after Stop. Pause holds the next review. It cannot suspend an OS action already sent and the review still expires after three minutes. Undo for typed text prepares a Ctrl+Z command for review. Check the target and its most recent edit first.
6. Drag by the orb, use **Ctrl+Alt+D** to dock or **Ctrl+Alt+T** to summon the palette. Ghost mode shrinks to an orb. Cyan indicates mic activity, amber indicates window capture and red indicates AI monitoring. The eye next to a selected target starts local capture. Click the observation title to see details. AI monitoring requires separate model permissions in the advanced dashboard and explicit confirmation.
7. The tray offers **Advanced console** and **Quit OpenDive**. **Ctrl+Alt+O** also opens the dashboard. Configure the model and sharing there. Camera frames, browser demo wallpaper, prototype controls and sample jobs are not bundled into the island. Review history is in memory. Use again copies a visible request into a draft. Queued vision corrections apply at the next pending review, never automatically approve input, and expire with a finished task.

The browser test uses fixture events. Validate WebView2 startup, microphone selection, click targets, focus return, DPI changes and Stop on Windows before deployment. This preview supports one reviewed task at a time. The dashboard sections below also describe the native fallback.

## Windows access and screen privacy

Open **Access** or **Settings → Manage Windows access**. Pinning the bar needs no capture or input permission. Choose the smallest scope that fits your task, then select **Allow selected** and retry the task. Cancel leaves the previous grant unchanged. Removing a check and applying stops current work and replaces the grant. Revoke all removes it. Permissions expire after 30 minutes and clear on lock or process exit. A deliberate close to the tray can keep the session running.

- Choose **Use microphone** for speech and **Run commands** for automatic desktop actions. Nearby speech can trigger allowed actions. Observation alone never grants input.
- Choose **Entire desktop** or individual listed displays. Display snapshots compare local brightness samples only. Use **Take local snapshot** after applying access, or ask “OpenDive, what changed on my screen?” twice. Say “stop sharing” to drop screen access and keep voice. The first snapshot establishes a baseline. Later answers report an approximate change on the first substantially changed display. These samples stay in memory and are never offered to a model or MCP. They cannot describe text, identify apps or plan from the desktop. Recheck the selection after reconnecting a display.
- For single-window vision choose window access and select the specific window. Configure the model before allowing text and sanitized window images for that destination. Changing the provider requires fresh consent. Each MCP client still needs a separate grant. Review the actual image and destination before sending. Watch and MCP can deliver later frames automatically within their scopes.
- Add private executable names separated by commas. Detected password controls, private apps and unavailable desktop checks pause access. Close the sensitive surface, review the choices and explicitly allow again. Esc stops all work.

### Masking limits

Window capture covers the top and bottom tenths and the right fifth of the image. An optional extra rectangle uses percentages measured from the upper left, for example **10,20,55,80**. Local Windows OCR supplies word boxes for opaque masking before JPEG encoding, caching or temporary Codex files. Recognition failure suppresses the frame. Masking all detected words can make text-heavy tasks unusable. A compatible installed OCR language and Windows PowerShell are required. Display comparisons omit edge bands, the extra mask and tracked OpenDive surfaces.

Custom controls, brief dialogs, browser forms, small text, unsupported languages, images and moving notifications can escape detection. Coarse changes can also be missed. Keep secrets off shared surfaces and disconnect external clients before private work. Verify with synthetic material on the intended Windows build before relying on the preview.

## Continuous assistant

In the optional console, grant microphone access, then choose **Start listening**. The console minimizes to a floating bar unless you disable automatic minimization. Wait for **Listening**. Say “OpenDive” before typing or asking a model a question. In Settings you can require this phrase for automatic commands and allow a longer pause between words. Stop remains available. Uncertain speech gives a local retry cue at most once every five seconds while idle. Captions mode shows it silently.

- Focus a supported app and press **Ctrl+Alt+T** or click the command field. Enter submits once and returns focus. Switching apps discards the edit. Tab moves between the field and microphone. Editing interrupts the previous turn. Try `type hello` in Notepad. Local commands run immediately.
- While listening with a model enabled, **typed questions also go to the provider shown in the bar**. With the mic off, typed tasks use local commands only. The mic button stops listening or starts offline. Say “stop listening” or use **Esc** to stop. **Ctrl+Alt+O** opens the console.
- The overlay starts pinned. Press **Ctrl+Alt+P** to toggle pinning. Pinning keeps the bar available with capture off. **Ctrl+Alt+H** hides or reveals it without stopping capture. Drag the cursor icon between displays. **Ctrl+Alt+D** docks it on the pointer's display.
- Windows can reserve shortcuts, hide the bar with Show Desktop or keep it on another virtual desktop. Ordinary and borderless windows may permit pinning. Exclusive full-screen apps, protected or elevated surfaces, the lock screen and secure desktop can prevent display or input. OpenDive does not elevate or override those boundaries.

In Settings, enable **Stay in the tray when I close the console** to keep continuous voice and its selected model active after closing the window. Live sharing ends on close. The tray menu shows microphone and sharing status. Choose **Pause all capture** to stop, or use the mic on the bar to start offline. Locking Windows stops capture. Resume explicitly after unlocking. Launch at sign-in is a separate opt-in and always starts with the microphone off. Disable it before moving or removing the executable.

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

**Voice runs supported commands automatically, even when Console mode says Preview.** Anyone nearby can trigger them. Only explicit screen comparison requests sample selected displays. Voice does not read the clipboard or grant execution to model responses. Typing, navigation and scrolling check the foreground window and focused control from speech onset. A missing speech-start event or a detected change of window, process or edit field cancels targeted input. Keep focus steady until the command completes. App launches and media commands work independently of the focused app. Stop voice to use reviewed Console actions, Live sharing or MCP clients.

### Voice setup and corrections

Open **Settings → Voice & floating island → Refresh devices**. Choose a microphone, recognition language and reply voice, then select **Apply devices now**. Choices last for this run. A named microphone must have a unique Windows device name. If it disappears, reconnect it or explicitly select another input. The input check shows a one-second peak. Playback uses a fixed local phrase. Neither test sends audio to a provider. Recognition language affects dictation. Commands remain in English.

- Choose spoken, short or captions-only replies. Say “quiet” to mute playback, “speak replies” to resume, “repeat” for the current segment or “continue” for the next one. The console shows the whole answer. The bar shows a brief reply for nine seconds. Replies expire after 45 seconds.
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
| Drive | Uses the foreground mouse and keyboard for a step. Leave the mouse and keyboard idle during typing or dragging. |
| Background | Sends messages directly to compatible Windows controls. Focus a text field before switching away. Some apps ignore messages. Use Drive for dragging and modified shortcuts. |

In Drive or Background, direct local scroll, move, wait and opening Notepad, Calculator, Paint, Explorer, Settings, Clock, Task Manager, Desktop, Pictures, Documents or Downloads run without review after the usual access, mode and target checks. Model-proposed actions, typing, clicks, keys, drags, URLs and other launches still require review.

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

In **Live**, start a selected window stream at 1–5 FPS. A detected title change stops capture and clears the frame. Refresh and select the window again to resume. Pages and tabs with the same title can still change content. Keep private material out of a shared window. Watch with AI can share changed frames automatically up to 60 times per run. Create a separate grant for each trusted MCP client. New console grants stay in memory. The legacy single-client pairing API uses the temporary cache file `OpenDive/session.json`. Wake-word dictation in Live requires “OpenDive” before each command.

Click the microphone icon or press **Ctrl+Alt+Space** for one utterance. Wait for the listening state, speak, then review the transcript before submitting. Use **Settings** at the top right for spoken replies. Dictation and playback use the installed Windows desktop speech components through Windows PowerShell. They need an installed speech pack and appropriate audio devices. If the shortcut is taken, use the microphone button. Check desktop microphone permissions if listening fails.

## Screen questions and multistep tasks

1. Choose a provider in **Settings**. Enter an available vision model ID for OpenAI, Anthropic, Google Gemini or OpenRouter and its API key. For a local server choose **Local** and provide an OpenAI-compatible HTTP loopback base such as `http://127.0.0.1:11434/v1` or `http://127.0.0.1:1234/v1`. Load a model that accepts images and emits JSON.
2. Allow window viewing and model sharing in Access. Select a visible window and ask about a visible shape or layout. Recognized offline commands always take the local path.
3. Check the image and destination before sharing. **Actual size** lets you inspect details. Sending shares the displayed JPEG, your request and prior actions in that task. The selected service may charge for requests. Audio stays on the device.
4. For a proposed pointer action, inspect the target ring. Verify the exact text, keys or destination before approving any action. Drive and Background take a new local capture before model actions to detect large changes. They offer a new image for review after each step, for up to eight actions. Reviews expire after three minutes.

## Data handling and release terms

| Mode | What goes where | Temporary files and retention | Stop or clear |
| --- | --- | --- | --- |
| Offline voice, dictation and playback | Windows desktop speech handles audio locally. Commands can send input to the active app. | Working audio, drafts and context in memory. The target app can save inserted text. | Stop listening, discard drafts and remove unwanted text in the app. |
| Addressed voice and typed bar questions | With permission, text and recent context go to the selected provider or local model endpoint. | No OpenDive audio file. Provider logs follow its policy. | Say “forget that”, stop listening and turn off spoken questions. |
| Local transcription | If selected, the local transcription endpoint receives WAV audio. | In-memory request. The server may log, store or forward it. | Stop recording and clear logs at the server. |
| Console and vision | Local commands stay on-device. Model tasks send prompts and any included capture to the configured service. | Frames and activity in memory. The service controls remote retention. | Stop, clear activity and disconnect the model. |
| Live and Watch | Selected window frames reach the local console. AI Watch sends sampled frames and instructions to the provider. | Latest frame in memory. Provider policy applies to sends. | Disable Watch and end the stream. |
| MCP | Granted clients can obtain permitted frames or results and request actions. Model tasks can also send data to the model service. | Grants expire after 30 minutes. Legacy pairing uses %LOCALAPPDATA%/OpenDive/session.json and a pair-*.tmp during setup. Revocation removes the matching file. Clear stale files after quitting. Each client controls its copies. | Revoke the grant, end streaming and clear client configuration and logs. |
| Codex CLI vision | The CLI receives the prompt and image and can send them to its configured backend. | OpenDive removes its temporary OpenDive-vision-* directory on return. After a crash, check %TEMP% after quitting. CLI and service storage are separate. | Cancel, disconnect and review CLI history and account controls. |

Quit fully from the tray to clear session memory. Reset preferences separately and disable tray startup if enabled. Clear browser site data and clipboard history where needed. Revocation stops future sharing. Ask each recipient about deletion of earlier copies. Manual update checks contact GitHub. Inspect local diagnostic reports before copying them.

### Private reporting and support

This is a preview. A supported-version policy and private reporting channel await maintainer approval. Until one is published, withhold sensitive details. Public issues should contain only a sanitized symptom, build number and synthetic examples. Omit private data, reproduction secrets and exploit details.

### Project terms and third-party notices

Project licensing and redistribution terms await the owner's decision. Hold public distribution pending approval. Go-LICENSE.txt covers the bundled Go runtime and standard library only. Windows speech, browser, optional model services and Codex CLI are supplied separately under their respective terms.

## Limits and privacy

- Settings, API keys and activity are kept in session memory. The optional Codex CLI vision integration uses a temporary image file. OpenDive writes no task log. Do not share your local session URL. The browser and your chosen provider have their own storage policies.
- Automatic masking can miss sensitive content. Keep sensitive information out of view. Never ask the assistant to enter passwords or approve payments. Standard password edits are checked before typing. Custom fields and small visual changes may evade detection.
- A live stream captures one selected window. Console vision captures on demand. Minimized, elevated, protected or GPU-rendered apps may be unavailable or produce incomplete images. Refresh and reselect after resizing. A posted message does not prove the target accepted it.
- Model accuracy varies. Review Console actions and shared images carefully. OpenDive provides no general shell.

## Model request limits

Open **Settings → Model request limits** and apply the ceilings you want. Zero disables a ceiling. Voice, Console, Watch, MCP model tasks, retries and connection probes share the same counters, including requests to local model servers. A failed request or cancellation after reservation counts once. Local commands and local capture use no model requests. Counts estimate attempts at the OpenDive transport boundary. Provider pricing, caching, CLI behavior and quotas may differ.

The rolling minute and session begin again when the application restarts. Restarting Watch leaves them unchanged. The daily counter rolls over at local midnight. OpenDive saves the date, daily total and configured limits in the user configuration folder under `OpenDive/usage.json`. The provider breakdown stays in memory. At a limit, keep using local controls, wait for the indicated rollover or deliberately reset the applicable count in Settings. A reset has no effect on provider billing.

## MCP grants

1. Start a window stream. In **Live → MCP clients**, enter a label and choose image access, action requests or both. Each grant can read its own task results. Image access alone cannot request input. Without image permission, action requests are limited to local commands. Drive and Background input still require desktop approval.
2. Create a grant and copy the private value once. Configure the trusted client's server command as the full path to `OpenDive.exe`, with argument `mcp` and that client's environment variable `OPENDIVE_MCP_GRANT` set to the copied JSON. Keep the value out of logs and shared configuration. Clear the clipboard after setup.
3. Check the window, mode, activity and expiry in Live. Labels are user supplied. The credential identifies a grant, so processes sharing a credential share its permissions. Use a dedicated credential per client. Revoke one grant or all grants in Live. A stream change, shutdown or 30-minute expiry ends access. A client's Stop cancels its grant and pending work. Desktop Stop ends all sessions.

## Troubleshooting and bug reports

Open **Settings → Troubleshooting → Preview local report**. Inspect the entire preview before choosing **Copy this report**. Nothing is uploaded. If the console cannot open, run `OpenDive.exe --diagnostics` for a local component check. An OS build of zero means the build was unavailable. Component presence alone cannot confirm microphone permission, speaker output or recognition quality.

- For audio, reconnect the selected headset, refresh devices and try the input meter and playback test.
- For capture, restore the window and reselect it. Try an ordinary Notepad window to isolate application-specific problems.
- For a provider failure, check the local limits, model identifier and network before using Test connection. The probe consumes one attempt.

### Bug report template

- What did you expect and what happened?
- Which steps reproduce it with a disposable document and synthetic input?
- Does it happen offline? Does Stop work?
- Optional reviewed report and coarse timing

Leave out screenshots, private text, device names, paths, session links, tokens and credentials.

## Portable updates and rollback

In the repository, complete the [Windows pilot record](https://github.com/NINJA-1029/OpenDive/blob/main/WINDOWS-PILOT.md). Before publishing, review [data handling, reporting and project terms](#data-handling-and-release-terms). Confirm owner approvals, compare the packaged README with this guide and verify SHA256SUMS.txt.

**Settings → Portable updates** shows the installed version. Only the manual check contacts GitHub for release metadata. Stable is the default channel. Preview releases require explicit opt-in. This preview has no pinned publisher key. Release notes may be viewed, but package staging remains disabled until #15 establishes the trusted release source.

After a trusted build becomes available, select **Download and verify**. OpenDive checks the publisher signature over the version and complete archive digest, then extracts the four expected files into a separate version folder under the current portable folder. It never starts a downloaded executable automatically. If the folder is read-only, keep using the original or move the portable copy to a writable location after quitting.

Disable launch at sign-in before switching. Select **Stop all work and exit** and wait for the old process to close. Open the verified version manually. Both copies use the same per-user speed and island preferences. Keep the old folder. To roll back, stop all work, quit the new version and launch the previous executable. Re-enable sign-in only for the version you keep.

For release maintainers, review and pin the Ed25519 public key in `updates.go` before enabling staging. Publish `OpenDive-Windows-x64.zip` and a raw 64-byte detached `.sig` beside it. The signed UTF-8 message consists of three LF-terminated lines containing `OpenDive Windows x64`, the exact tag (`vX.Y.Z` or `vX.Y.Z-preview.N`) and the lowercase hexadecimal SHA-256 digest of the ZIP. Keep signing keys outside the project. Verify damaged downloads, interrupted staging, read-only folders and rollback on a clean Windows account before distribution.

## Console accessibility checks

The automated Chromium suite checks keyboard page order, Settings focus restoration, a forced-colors preview at 390 CSS pixels, review cancellation and return to the command box. A manual Windows Narrator pass remains pending.

For that pass, enable Narrator and a contrast theme, set browser zoom to 200%, and use Tab, Shift+Tab, Enter and Escape. Switch between Home, Live and Activity. Open and dismiss Settings from both Home and Live. Preview `click 250 750`, dismiss it, then review a synthetic pointer proposal. Confirm the action, window and location are spoken, identical polls stay quiet, and cancellation returns focus to Command. Record Windows build, browser version, observed announcements and any focus loss.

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

From `frontend`, run `npm ci` and `npm run build` with Node 24 to regenerate the checked-in JS and CSS. Go embeds the bundle. From the repository root run `python tools/island_test.py` with Playwright Chromium installed. Use `python tools/package.py --stitch` to build the separately named preview in `dist/stitch`. The standard build keeps the original filenames.

The Windows application uses the Go modules pinned in go.mod and the embedded frontend. The release script uses the Python standard library for Win32 resources and packaging. Windows CI uses Go 1.27.5 and Python 3.15.3. The workflow pins each GitHub Action to a release commit and lists its version beside the pin.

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

### Read a window locally

With window access, focus the intended app. Ask “OpenDive, is the Save button enabled?”, “OpenDive, find label Ready” or “OpenDive, check export status”. You can also submit those questions from the island. Keep the same window in front. These checks never invoke controls or call a model. They use a disposable Windows UI Automation worker with a 256-node limit and a 2.5-second timeout. An ambiguous, protected or failed traversal returns no reading.

Only a successful traversal with no match can fall back to local OCR for a label or export message. A custom privacy mask disables UIA name matching. The window worker applies the masks before recognition, scales the longest edge to at most 1440 pixels and checks the installed engine's MaxImageDimension. Windows PowerShell and Windows.Media.Ocr use an installed Windows user language pack. These Windows components are covered by the Windows license and are not redistributed. If unavailable in the portable process, the check fails locally. Windows OCR provides no numeric confidence here. Require a unique exact normalized line and valid bounds. Only the matching status and bounds leave the local capture worker. No raw text is saved to Activity or sent to a provider.

### Adaptive preview and export notifications

A live preview treats the selected FPS as a ceiling. Still windows back off to one sample every four seconds. Window events coalesce for 220 ms with an 800 ms bound. Sustained motion is capped at two samples per second after the initial burst. One-shot reads and action safety checks stay independent. Changing FPS never raises the provider budget.

Try “OpenDive, tell me when the export finishes” or type “watch export”. Leave the exporting app in front. For up to 40 seconds the local watcher checks for an explicit export success or failure twice, at least 400 ms apart, at the same bounds. It polls every three seconds if Windows sends no events. No image is sent to a provider for this command. A timeout is inconclusive. Generic AI monitoring still needs separate authorization and uses the existing provider budget.

### Spoken desktop tasks and the two-app pilot

Enable **Voice + all displays** in the island with mic, input, window, local Qwen and frame sharing. This is a new opt-in. Existing saved access stays on the primary display until you select it. The desktop planner follows the monitor with the largest area of the foreground app, including displays left of or above the primary. It checks focus, the display layout and the screen before acting. Each step uses one display. Ordinary questions do not enter this mode.

1. Start listening. Say “OpenDive, desktop task scroll down” with a supported window focused. Say “OpenDive, desktop task” followed by a goal to use local Qwen for a bounded visual task. Spoken turns have a 45-second deadline. Stop or press Escape to interrupt.
2. On Windows with Edge installed, say “OpenDive, desktop task run the browser and Notepad demo”. The pilot opens https://example.com/ in a new Edge window. It waits for the public Example Domain title, writes only that verified title to a new OpenDive-example-*.txt in the Windows temporary directory, then opens the file in Notepad and arranges both windows. It does not edit an existing document. If Notepad reuses an existing window the pilot can stop before moving it. The temporary note is left for inspection.
3. Within five minutes say “OpenDive, desktop task swap the demo windows”. The correction reuses the verified pair and never launches another browser or note. Switching tabs, resizing a window or replacing permissions can invalidate the pair.
4. Verify on a physical Windows desktop with a headset, two display scales, a private window and a locked session. Check that Stop prevents further input and that a changed or inaccessible target produces no unintended typing. This is a bounded pilot. Arbitrary task correction and reliable navigation of every desktop app are still open.
