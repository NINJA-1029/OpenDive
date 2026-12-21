# Lilly voice handoff

21 December 2026 · [PR #67](https://github.com/NINJA-1029/OpenDive/pull/67) · Tested revision `3349889`

## Working in the Session build

- The island and console use local English whisper.cpp for continuous listening. Live wake-word transcription and Ctrl+Alt+V also use Whisper. Ctrl+Alt+Space still uses Windows dictation.
- Say “Lilly, open Calculator” in one phrase. “Lily” and “OpenDive” also work. A name alone does not authorize a later utterance.
- With the wake phrase required, uncertain speech shows a caption instead of repeating a spoken prompt. The longer pause setting allows one second between words.
- Direct voice launches currently cover Calculator, Notepad, Paint and Clock. Browser navigation commands need an already focused browser. Chrome and ChatGPT launch commands are unsupported.

## Verification

All 14 jobs passed in [Windows desktop run 44](https://github.com/NINJA-1029/OpenDive/actions/runs/50785484445). Use the OpenDiveSession-Windows-x64 artifact for bundled Whisper. The archive and 19 packaged files were verified. The app launched and showed Whisper English and local Qwen ready at the permissions screen. Synthetic speech exercised transcription. End-to-end recognition with a live microphone remains unverified.

## Continue here

1. With a microphone and app control allowed, enable the wake requirement and start listening. Try “Lilly, what time is it?” and “Lilly, open Calculator”. Verify an uncued launch is ignored, unclear audio stays quiet and Esc stops listening.
2. Extend the launch list in `capabilities.go` and trace the open action from `commands.go` to its Windows executor. Start with installed Chrome and decide whether ChatGPT should open as an installed app or at https://chatgpt.com/.
3. Keep the existing permission checks. Test missing apps, ambiguous names, cancellation and untrusted arguments. Never pass raw speech to a shell.
