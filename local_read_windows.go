package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
)

// A disposable process owns all UIA references. No Invoke, Value, text
// ranges, focus changes or unbounded descendant queries. Provider hangs
// are cancelled by terminating the worker, independently of the island.
const inspectScript = `
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes,WindowsBase
$req=[Console]::In.ReadToEnd()|ConvertFrom-Json
$root=[Windows.Automation.AutomationElement]::FromHandle([IntPtr][long]$req.Handle)
if($req.Kind -eq 'ready'){
 $focused=[Windows.Automation.AutomationElement]::FocusedElement
 if(!$root.Current.IsEnabled -or !$focused -or !$focused.Current.IsEnabled -or $focused.Current.IsOffscreen -or $focused.Current.IsPassword){exit 2}
}
if($req.Kind -eq 'region'){
 $node=[Windows.Automation.AutomationElement]::FocusedElement
 if(!$node -or $node.Current.IsPassword -or $node.Current.IsOffscreen -or $node.Current.ProcessId -ne $root.Current.ProcessId){exit 2}
 $r=$node.Current.BoundingRectangle
 if($r.IsEmpty -or $r.Width -lt 2 -or $r.Height -lt 2){exit 2}
 $x=[int][Math]::Ceiling($r.Left)
 $y=[int][Math]::Ceiling($r.Top)
 $w=[int][Math]::Floor($r.Right)-$x
 $h=[int][Math]::Floor($r.Bottom)-$y
 [Console]::Write((ConvertTo-Json -Compress -InputObject @{State='region';Bounds=@($x,$y,$w,$h)}))
 exit
}
$walker=[Windows.Automation.TreeWalker]::ControlViewWalker
$queue=New-Object System.Collections.Queue
$queue.Enqueue($root)
$left=256
$match=$null
$screen=$root.Current.BoundingRectangle
while($queue.Count -and $left -gt 0){
 $parent=$queue.Dequeue()
 $node=$walker.GetFirstChild($parent)
 while($node -and $left -gt 0){
  $left--
  $c=$node.Current
  if($c.IsPassword){exit 2}
  $r=$c.BoundingRectangle
  $role=$c.ControlType.ProgrammaticName
  if(!$c.IsOffscreen -and $r.Width -gt 0 -and $r.Height -gt 0 -and $screen.IntersectsWith($r) -and $role -ne 'ControlType.Edit'){
   if($req.Kind -eq 'ready' -and $role -eq 'ControlType.ProgressBar'){exit 2}
   $queue.Enqueue($node)
   $state=''
   if(($req.Kind -eq 'button' -and $role -eq 'ControlType.Button') -or ($req.Kind -in 'label','export' -and $role -in 'ControlType.Text','ControlType.StatusBar','ControlType.ProgressBar')){
    $name=($c.Name -replace '[^\p{L}\p{Nd}]+',' ').Trim()
    if($req.Kind -eq 'export'){
     if($name -match '^export (finished|complete|completed|succeeded|successful)$'){$state='complete'}
     elseif($name -match '^export (failed|cancelled|canceled|error)$'){$state='failed'}
     elseif($name -match '^(exporting|export in progress)( [0-9]{1,3})?$'){$state='working'}
    }elseif($name -eq $req.Label){
     $state='visible'
     if($req.Kind -eq 'button'){if($c.IsEnabled){$state='enabled'}else{$state='disabled'}}
    }
   }
   if($state){
    if($match){exit 2}
    $match=@{State=$state;Bounds=@([int]$r.X,[int]$r.Y,[int]$r.Width,[int]$r.Height);Method='UIA'}
   }
  }
  $node=$walker.GetNextSibling($node)
 }
}
if($left -eq 0){exit 2}
if($req.Kind -eq 'ready'){$match=@{State='ready'}}
if(!$match){$match=@{State=''}}
[Console]::Write((ConvertTo-Json -Compress -InputObject $match))
`

func init() {
	probeTarget = func(ctx context.Context, d desktopState) bool {
		if d.control.window == 0 || !d.control.matches(foregroundFocus()) {
			return false
		}
		src, e := readSourceNow(d.focus)
		if e != nil {
			return false
		}
		o, e := inspectControls(ctx, src, readQuery{Kind: "ready"})
		return e == nil && o.State == "ready"
	}
	readSourceNow = func(id string) (readSource, error) {
		h, _, _ := getFront.Call()
		t, err := inspectWindow(h)
		if err != nil || t.pid == uint32(os.Getpid()) || id != "" && id != t.ID || !trayUserDesktop() {
			return readSource{}, noReading
		}
		switch strings.ToLower(t.App) {
		case "cmd.exe", "powershell.exe", "pwsh.exe", "windowsterminal.exe", "conhost.exe", "regedit.exe", "credentialuibroker.exe", "consent.exe":
			return readSource{}, needAccess
		}
		return readSource{t.Window, h, int(t.area.left), int(t.area.top)}, nil
	}
	inspectControls = func(ctx context.Context, src readSource, q readQuery) (observation, error) {
		data, _ := json.Marshal(struct {
			Handle uintptr
			readQuery
		}{src.Handle, q})
		text, err := voiceProcessWith(ctx, inspectScript, string(data), speechOptions{})
		var o observation
		if err != nil || json.Unmarshal([]byte(text), &o) != nil {
			return observation{}, noReading
		}
		return o, nil
	}
}
