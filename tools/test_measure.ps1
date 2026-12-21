# On Windows, exercise local CIM, CPU deltas and the CSV contract without a desktop app.
$ErrorActionPreference = 'Stop'
$rows = @(& "$PSScriptRoot\measure.ps1" -RootId $PID -Seconds 1 -Interval 1 |
    ConvertTo-Csv -NoTypeInformation | ConvertFrom-Csv)
if ($rows.Count -lt 2 -or $rows[0].CpuPercent -or !$rows[-1].CpuPercent) {
    throw 'Expected a baseline and at least one interval with CPU counters.'
}
$peak = 0L
foreach ($row in $rows) {
    if ([int]$row.Processes -lt 1 -or [int]$row.Handles -lt 1 -or
        [int]$row.Threads -lt 1 -or [long]$row.WorkingSetBytes -lt 1) {
        throw 'Missing process metrics.'
    }
    $peak = [math]::Max($peak, [long]$row.WorkingSetBytes)
    if ([long]$row.PeakSampledWorkingSetBytes -ne $peak) { throw 'Incorrect sampled peak.' }
    if (([int]$row.MissingPrivateCounters -eq 0) -ne [bool]$row.PrivateBytesResident) {
        throw 'Inconsistent private memory counters.'
    }
}
