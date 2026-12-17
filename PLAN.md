# OpenDive for Windows | Engineering plan

## Goal
A portable Windows companion for spoken or typed tasks in one chosen application. The first interaction works offline. A person can see the proposed input, choose whether it runs, and interrupt it. Build a new Go application with an embedded desktop web interface, original artwork, and a fresh repository history.

## Delivery sequence

1. **Desktop shell.** Compile a single x64 executable. Serve bundled HTML, CSS, icons and JavaScript on a random loopback port using a per-launch capability. Prefer an Edge app window. Allow a browser fallback. Exit after the UI disconnects.
2. **Interaction.** List visible windows by title and process. Show the selected target and mode alongside an editable command box. Include local examples, speech input, optional spoken output, an activity view and an emergency stop. Keep all dynamic text untrusted.
3. **Command engine.** Parse a constrained local vocabulary first. For other requests provide an optional vision planner with cloud and loopback adapters. Share one selected window only after explicit review. Validate responses against a small action schema. Re-observe between decisions and bound the number of rounds.
4. **Windows integration.** Use per-monitor DPI awareness, process and window identity checks, window-only capture, foreground input with cancellation, and separate background messages for compatible controls. Guide points without clicking. Preview never dispatches. Require a one-use approval for each live step. Reject unsupported input and stale targets.
5. **Performance and privacy.** Skip capture for local commands, downsample on demand, avoid idle frame polling, bound model traffic, keep provider secrets in process memory and omit persistent task logs. No arbitrary command execution from model output.
6. **Verification.** Exercise parsing, validation, cancellation, approval, provider payloads and loopback access. Run browser interaction checks and Windows tests, build a portable archive, and compare normalized token sequences with the external reference. Target under 15% matched implementation tokens. Record the method and any unverified hardware behavior.

## Acceptance checks
- Start without an account, preview a sample, and stop or clear a session.
- In a disposable editor, approve Unicode typing, shortcuts and a pointer operation. Switch windows during input and ensure dispatch stops.
- Check Guide and Background with a second window. Check scaled and secondary displays, disabled microphone and unreachable providers.
- Verify the resulting file identity, startup instructions and release checksum. Only ship original project code and assets.
