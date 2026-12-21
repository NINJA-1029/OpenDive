# Windows background performance

Use the same device for each before/after pair. Repeat on a CPU-only machine and a GPU-equipped machine. Record both commit IDs, Windows build, CPU and logical processor count, RAM, GPU and driver, power mode, monitors, DPI, refresh rates, audio devices, browser, provider fixture and trial length. Keep these fixed. Use synthetic inputs and a local fake provider with fixed delays. Avoid live credentials or personal data.

## Collect a baseline

Start the packaged app in a clean session. Wait two minutes for startup to settle. From an ordinary PowerShell window in the checkout, identify the OpenDive process ID and substitute it for 1234. The sampler needs local CIM access and reads numeric process metrics and creation times. It records no window titles, paths, arguments, images or audio.

```powershell
# Smoke-test the sampler in this PowerShell process before running a trial.
.\tools\test_measure.ps1
Get-Process -Name OpenDive | Select-Object Id
.\tools\measure.ps1 -RootId 1234 -Seconds 300 -Interval 5 |
    Export-Csv -Path .\before-idle.csv -NoTypeInformation -NoClobber
.\tools\measure.ps1 -RootId 1234 -Seconds 28800 -Interval 30 |
    Export-Csv -Path .\before-hidden.csv -NoTypeInformation -NoClobber
```

Use fresh names per run. Run the eight-hour example with the console hidden and sleep disabled on AC power. Record whether listening or Live is active. Log any lock, suspend, restart or unrelated workload that could invalidate the comparison. Ctrl+C ends sampling. A root exit stops collection. A final sample or slow CIM call can extend the wall time slightly.

- Run three five-minute trials per state for idle, listening, speaking, minimized and Live. Repeat the same timed sequence of static documents, scrolling, video, downloads, small status changes, app switches and interruptions from #54. Compare each state separately.
- In a separate run repeat 50 cycles of start, pause, reconnect, display change and stop. Return to idle for a minute after each ten cycles. Compare settled handles, threads, descendants and memory against the initial baseline. Investigate sustained growth with allocation profiles and explicit counts of retained frames, subscriptions, model sessions and speech workers. A flat working set alone cannot establish cleanup.
- Report elapsed-time-weighted CPU, median and maximum private resident bytes, peak sampled working set and first/last settled counts. Report missing samples and trial spread. Evaluate idle CPU below 1% and private resident memory below 150,000,000 bytes as provisional targets.

CPU uses the change in user and kernel time divided by elapsed time and the sampler's logical processor count. Verify this count against the machine. The first sample has no CPU delta. Missing CPU counters on a continuing process also leave the field blank. Newly observed or exiting processes can cause undercounting. Sampling follows same-session descendants by parent and creation time. It can miss short-lived launchers, shared browser instances and external model services. Document these separately. Working sets can count shared pages more than once and peaks between samples can be missed. Private resident bytes are blank if any process lacks the counter in the second CIM snapshot. Discard ambiguous samples during rapid process churn. Keep the sampler outside the app tree and use identical sampling intervals to control overhead.

## Wakeups and interruption timing

Use separate short Windows Performance Recorder captures on an authorized test device. Traces can include sensitive system-wide metadata. Store them locally, share aggregate measurements only and delete traces after analysis. In an elevated terminal run `wpr -status` first. If another recording is active, defer. Otherwise run `wpr -start GeneralProfile`, exercise one state for 60 seconds and run `wpr -stop .\idle.etl` to a fresh file. In Windows Performance Analyzer filter CPU Usage (Precise) to the process tree and time range. Count waiting-to-ready transitions per second by thread, excluding preemptions, and inspect readying stacks. Label these thread wakeups. Use a power trace with CPU idle-state events to study device-wide idle exits where supported. Timer intervals, draw counts and context switches alone are proxies. Mark unavailable counters as unmeasured.

Follow the README Windows audio verification on both builds. Repeat at least 30 times per active state with the same synthetic correction, measuring stop commands and speech interruptions separately. Use synchronized input/output channels for onset-to-audible-stop and end-of-correction-to-next-reply timings. Report median, p95, maximum, misses and inconclusive trials. Compare p95 interruption latency against the provisional 200 ms goal. Keep software dispatch and playback timing separate from acoustic results.

```powershell
go test -run '^TestBackground' -bench '^BenchmarkBackground' -benchmem .
go test -race -count=5 -run '^TestBackground' .
```

Run these checks separately from device sampling. Publish measured results with the setup, workload, sample counts and limitations before making performance claims.
