# Windows PowerShell 5.1+. Pipe the output to Export-Csv. See performance.md.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateRange(1,2147483647)][int]$RootId,
    [ValidateRange(1,28800)][int]$Seconds = 60,
    [ValidateRange(1,60)][int]$Interval = 5
)
$ErrorActionPreference = 'Stop'
$root = Get-CimInstance -Query "SELECT SessionId,CreationDate FROM Win32_Process WHERE ProcessId = $RootId" -OperationTimeoutSec 10
if ($null -eq $root.CreationDate) { throw 'Cannot identify the selected process.' }
$query = "SELECT ProcessId,ParentProcessId,CreationDate,UserModeTime,KernelModeTime,HandleCount,ThreadCount,WorkingSetSize FROM Win32_Process WHERE SessionId = $($root.SessionId)"
$previous = @{}
$clock = [Diagnostics.Stopwatch]::new()
$last = 0
$peak = 0
while ($true) {
    $members = @{}
    $children = @{}
    $queue = [Collections.Generic.Queue[int]]::new()
    foreach ($item in (Get-CimInstance -Query $query -OperationTimeoutSec 10)) {
        if ($null -eq $item.CreationDate) { continue }
        $id = [int]$item.ProcessId
        $parent = [int]$item.ParentProcessId
        if (!$children.ContainsKey($parent)) { $children[$parent] = [Collections.ArrayList]::new() }
        [void]$children[$parent].Add($item)
        # Retain known descendants even if their launcher exited.
        if (($id -eq $RootId -and $item.CreationDate -eq $root.CreationDate) -or
            ($previous.ContainsKey($id) -and $item.CreationDate -eq $previous[$id].CreationDate)) {
            $members[$id] = $item
            $queue.Enqueue($id)
        }
    }
    # Measure from the first process snapshot, excluding cold CIM startup.
    if (!$clock.IsRunning) { $clock.Start() }
    $now = $clock.Elapsed.TotalSeconds
    if (!$members.ContainsKey($RootId)) { throw 'Selected process exited. Stopping collection.' }
    while ($queue.Count) {
        $parent = $queue.Dequeue()
        foreach ($child in $children[$parent]) {
            $id = [int]$child.ProcessId
            if (!$members.ContainsKey($id) -and $child.CreationDate -ge $members[$parent].CreationDate) {
                $members[$id] = $child
                $queue.Enqueue($id)
            }
        }
    }
    $privateBytes = @{}
    $perf = 'SELECT IDProcess,WorkingSetPrivate FROM Win32_PerfRawData_PerfProc_Process'
    foreach ($entry in (Get-CimInstance -Query $perf -OperationTimeoutSec 10)) {
        if ($null -ne $entry.WorkingSetPrivate) {
            $privateBytes[[int]$entry.IDProcess] = $entry.WorkingSetPrivate
        }
    }
    $missingCPU = 0
    $ticks = $handles = $threads = $resident = $unique = $missing = 0L
    foreach ($id in $members.Keys) {
        $item = $members[$id]
        $prior = $previous[$id]
        if ($null -ne $prior -and $item.CreationDate -eq $prior.CreationDate) {
            if ($null -in @($item.UserModeTime, $prior.UserModeTime, $item.KernelModeTime, $prior.KernelModeTime)) {
                $missingCPU++
            } else {
                $ticks += ($item.UserModeTime - $prior.UserModeTime) + ($item.KernelModeTime - $prior.KernelModeTime)
            }
        }
        $handles += $item.HandleCount
        $threads += $item.ThreadCount
        $resident += $item.WorkingSetSize
        if ($privateBytes.ContainsKey($id)) { $unique += $privateBytes[$id] } else { $missing++ }
    }
    if ($resident -gt $peak) { $peak = $resident }
    [pscustomobject]@{
        Seconds = [math]::Round($now,3)
        LogicalCPUs = [Environment]::ProcessorCount
        CpuPercent = if ($previous.Count -and !$missingCPU) { [math]::Round($ticks / 1e5 / ($now - $last) / [Environment]::ProcessorCount,3) }
        PrivateBytesResident = if (!$missing) { $unique }
        MissingPrivateCounters = $missing
        WorkingSetBytes = $resident
        PeakSampledWorkingSetBytes = $peak
        Processes = $members.Count
        Handles = $handles
        Threads = $threads
    }
    $previous = $members
    $last = $now
    if ($now -ge $Seconds) { break }
    $delay = [math]::Min($now + $Interval, $Seconds) - $clock.Elapsed.TotalSeconds
    if ($delay -gt 0) { Start-Sleep -Milliseconds ([int][math]::Ceiling($delay * 1000)) }
}
