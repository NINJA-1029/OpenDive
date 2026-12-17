# OpenDive for Windows

[![Windows build](https://github.com/NINJA-1029/OpenDive/actions/workflows/windows.yml/badge.svg)](https://github.com/NINJA-1029/OpenDive/actions/workflows/windows.yml)

OpenDive 0.1.0 is a portable desktop assistant for Windows 10 and 11 on x64. Speak or type a command, check its destination, and decide whether to run it. Common commands work offline. A vision model can answer questions about a window or propose the next step in a longer task.

## Get started

1. Open the [Windows builds](https://github.com/NINJA-1029/OpenDive/actions/workflows/windows.yml), select a successful **main** run and download **OpenDive-Windows-x64** under Artifacts. GitHub may require sign-in.
2. Extract the ZIP and run **OpenDive.exe** as a standard user. This build is unsigned. Check its origin and checksum before running. No installation, development tools or model account are needed.
3. Click **Open Notepad**, then **Preview**. To launch it, switch to **Drive**, choose **Review step** and select **Run step**.
4. In a disposable document, click inside the editing area. Return to OpenDive, refresh **Target**, pick the Notepad window, and try **Type Hello, world!**. Check the text before approving. Windows may ask you to switch to the target within seven seconds.
5. Press **Esc** or click **Stop** to cancel. Stopping cannot undo input already sent. Use the window close button to exit.

The interface opens in a Microsoft Edge or Chrome app window. A current default browser is the fallback. The Go process serves bundled assets on a random local port. It checks the origin, host and a random session token. Closing the page signals shutdown after a short reload grace period. If the browser crashes, shutdown follows about 100 seconds after the last connection.

## Modes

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

## Voice

Click **Dictate** or press **Ctrl+Alt+Space** for one utterance. Wait for the listening state, speak, then review the transcript before submitting. Use **Model & voice** at the top right for spoken replies. Dictation and playback use the installed Windows desktop speech components through Windows PowerShell. They need an installed speech pack and appropriate audio devices. If the shortcut is taken, use the microphone button. Check desktop microphone permissions if listening fails.

## Screen questions and multistep tasks

1. Choose the engine at the top right. Enter an available vision model ID for OpenAI, Anthropic, Google Gemini or OpenRouter and its API key. For a local server choose **Local** and provide an OpenAI-compatible HTTP loopback base such as `http://127.0.0.1:11434/v1` or `http://127.0.0.1:1234/v1`. Load a model that accepts images and emits JSON.
2. Select a visible window and ask a question such as “Which tab contains the font settings?” Recognized offline commands always take the local path.
3. Check the image and destination before sharing. **Actual size** lets you inspect details. Sending shares the displayed JPEG, your request and prior actions in that task. The selected service may charge for requests. Audio stays on the device.
4. For a proposed pointer action, inspect the target ring. Verify the exact text, keys or destination before approving any action. Drive and Background take a new local capture before model actions to detect large changes. They offer a new image for review after each step, for up to eight actions. Reviews expire after three minutes.

## Limits and privacy

- App settings, API keys, images and activity stay in session memory. OpenDive writes no task log. Do not share your local session URL. The browser and your chosen provider have their own storage policies.
- No automatic redaction. Keep sensitive information out of view. Never ask the assistant to enter passwords or approve payments. Standard password edits are checked before typing. Custom fields and small visual changes may evade detection.
- Only one selected window is captured on demand. Minimized, elevated, protected or GPU-rendered apps may be unavailable or produce incomplete images. Refresh and reselect after resizing. A posted message does not prove the target accepted it.
- This version does not include continuous audio/video streaming, unattended execution, an MCP server, or a general shell. Responses and positioning depend on the selected model. Always review the proposed action.

## Build and verify

The application uses the Go standard library. The release script uses the Python standard library for Win32 resources and packaging. CI uses Go 1.27.5 and Python 3.12.

```powershell
go vet ./...
go test -count=1 ./...
python tools/package.py
Get-FileHash .\dist\OpenDive.exe -Algorithm SHA256
```

The package is written to `dist/OpenDive-Windows-x64.zip` with the executable, this guide, the Go runtime license and SHA-256 hashes. The script can cross-compile from Linux. Running `go run .` on a non-Windows host prints a local development URL for testing the interface and preview logic. Desktop operations require Windows.

See [the implementation plan](PLAN.md). To check overlap with an external source ZIP, run `python tools/similarity.py path/to/archive.zip`. The script case-folds source text, splits it into words and punctuation, and counts each project token covered by any matching sequence of at least 12 tokens once. The comparison includes comments, ignores whitespace, and keeps file boundaries. Use `--width 8` for a shorter matching threshold. It reports both app-only and all-source coverage. It measures literal overlap, not semantic similarity.
