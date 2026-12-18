package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"time"
)

// Keep the same Windows media session alive while Go decides. Only playback
// status and two capabilities cross the pipe, never titles or artist names.
const mediaScript = `
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Runtime.WindowsRuntime
$asTask = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
    $_.Name -eq 'AsTask' -and $_.GetGenericArguments().Length -eq 1 -and
    $_.GetParameters().Length -eq 1 -and $_.GetParameters()[0].ParameterType.Name -like 'IAsyncOperation?1'
} | Select-Object -First 1
function AwaitResult($operation, [type]$type) {
    $task = $asTask.MakeGenericMethod($type).Invoke($null, @($operation))
    return $task.GetAwaiter().GetResult()
}
$managerType = [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager,Windows.Media.Control,ContentType=WindowsRuntime]
$manager = AwaitResult ($managerType::RequestAsync()) $managerType
$session = $manager.GetCurrentSession()
if ($null -eq $session) { [Console]::WriteLine('missing'); exit 0 }
$info = $session.GetPlaybackInfo()
[Console]::WriteLine(('{0}|{1}|{2}' -f $info.PlaybackStatus, $info.Controls.IsPlayEnabled, $info.Controls.IsPauseEnabled))
[Console]::Out.Flush()
$operation = [Console]::ReadLine()
if (!$operation) { exit 0 }
if ($operation -eq 'play') { $result = $session.TryPlayAsync() }
elseif ($operation -eq 'pause') { $result = $session.TryPauseAsync() }
else { exit 1 }
if (!(AwaitResult $result ([bool]))) { exit 1 }
exit 0
`

func runMedia(ctx context.Context, key, script string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd, err := desktopWorker(ctx, script)
	if err != nil {
		return err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return err
	}

	scanner := bufio.NewScanner(io.LimitReader(out, 128))
	var state string
	if scanner.Scan() {
		state = scanner.Text()
	}
	fields := strings.Split(state, "|")
	if len(fields) != 3 || (fields[1] != "True" && fields[1] != "False") || (fields[2] != "True" && fields[2] != "False") {
		fields = []string{"", "", ""}
	}
	operation, err := mediaDecision(key, fields[0], fields[1] == "True", fields[2] == "True")
	if err == nil && operation != "" && ctx.Err() == nil {
		if escapeDown() {
			err = interrupted
		} else {
			_, err = io.WriteString(in, operation+"\n")
		}
	}
	// EOF leaves an already satisfied or unsupported request untouched.
	in.Close()
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if waitErr != nil {
		return errors.New("media session rejected the request")
	}
	return nil
}
