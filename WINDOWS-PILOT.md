# Windows launch record

**Decision — Hold.** Copy this record for each candidate. A pending or blocked test is never a pass. Keep implementation and failure evidence in the linked issues. Track the decision in [#33](https://github.com/NINJA-1029/OpenDive/issues/33).

| Evidence | Candidate |
| --- | --- |
| Commit permalink and matching tag | Pending |
| Windows verify run URL and download URL | Pending |
| Published SHA-256 and independently computed archive SHA-256 | Pending |
| OS build, device class, recognizer language and display scales | Pending |
| Tester, date, pilot results link and decision owner | Pending |

## Gates

- [ ] P0 — Follow #45 in its listed order, including the bar (#34, #35). Prove a complete cross-app task. Check shared request ceilings (#26).
- [ ] P0 — Require Windows verify on protected main (#2). Verify mic status and consent (#3, #4), input targeting (#5), capture changes and masking (#16, #17).
- [ ] P1 — Check first use and daily operation (#18, #22, #32, #6, #23, #8, #9, #10, #28).
- [ ] P1 — Check commands and integrations (#11, #7, #19, #20, #21, #25, #27).
- [ ] P1 — Check CI, diagnostics, terms, publishing and resource usage (#13, #29, #31, #15, #14).
- [ ] For every deferred P1 record issue, risk, mitigation, decision owner and review date. Track #12, #24 and #30 independently.
- [ ] Publish tested capabilities, limitations, support window, approved terms and a verified private reporting channel with the [release guide](README.md#portable-updates-and-rollback).

## Pilot

Use a clean standard Windows account, disposable files, synthetic prompts and test receivers. Record pass, fail or blocked per row and device. Link each failure to its issue. Never attach recordings, real text, credentials, window contents or unreviewed diagnostics.

| Exercise | Required observation | Result / issue |
| --- | --- | --- |
| First launch without provider | New user previews, starts, completes a local task and stops without coaching. | Pending #18 |
| Close console to tray, use two displays | Follow #45 from browser to Notepad with one permission flow and no routine reapprovals. | Pending #45 |
| Turn off external access and revoke grants | Local commands work. Receivers count zero subsequent sends. Compare local frame and provider counts separately per #54. | Pending #26, #27 |
| Headset and speakers, short noise, long pauses, correction during speech | Noise causes no action. One corrected answer survives and no action repeats. Stop releases audio. | Pending #8, #32 |
| Type, dictate and interrupt with console closed | Enter sends once. A draft and transcript never both run. Focus returns to the intended app. | Pending #34 |
| Switch editors mid-phrase and while typing | No input reaches the second editor. Switching back cannot revive a stale turn. | Pending #5 |
| Pin, drag, hide, unpin | Try Alt+Tab, Win+D, virtual desktops, maximized and borderless windows. Check focus and background clicks. Move between 100% and 150% displays, then unplug one. Redock within the remaining work area. | Pending #10, #35 |
| Change documents, mask and revoke | Only permitted masked pixels arrive. Changes and revocation halt delivery. | Pending #16, #17 |
| Disconnect microphone, stall capture, interrupt provider | Stop works in each case. Resume safely without replay. | Pending #8, #21, #25 |
| Keyboard and Narrator, contrast theme, 200% zoom | Complete the task, hear accurate states and stop from the bar. | Pending #28, #34 |
| Download on a clean account | Follow only the published guide. Compare Get-FileHash -Algorithm SHA256 against the published digest, verify extracted files and launch the matching version. | Pending #15 |

Block release on any unresolved P0 or missing release evidence. Record the final decision, its owner and date in #33.

## Local context and two-app pilot (#41–#45)

On an interactive Windows test desktop with English OCR support, run the opt-in fixture from PowerShell.

```powershell
$env:OPENDIVE_NATIVE_READ = "1"
go test -v -count=1 -run '^TestNativeReadPilot$' .
Remove-Item Env:OPENDIVE_NATIVE_READ
```

The fixture checks enabled and disabled buttons, a masked message, an unmasked OCR result and a password edit. Repeat the README local checks with a browser, a custom-drawn surface, a nonresponding test app and a machine missing the requested language. Record time to cancel, source changes and the provider request count. Verify no private text reaches Activity.

Use the README spoken desktop pilot on a low-end PC. Record display positions and scaling, readiness time, the number of Edge launches and notes before and after swapping, and behavior on Stop. Keep the temporary note only as long as needed. Do not use personal tabs or documents.
