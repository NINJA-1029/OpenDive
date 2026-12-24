package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"strings"
	"time"
)

// Use the installed Windows OCR engine in the isolated capture worker.
// The subprocess sees raw pixels over stdin only. Its stdout contract
// contains rectangles, never recognized strings or diagnostic output.
const localBoxes = `
$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Runtime.WindowsRuntime
$null=[Windows.Media.Ocr.OcrEngine,Windows.Foundation,ContentType=WindowsRuntime]
$null=[Windows.Media.Ocr.OcrResult,Windows.Foundation,ContentType=WindowsRuntime]
$null=[Windows.Graphics.Imaging.SoftwareBitmap,Windows.Graphics.Imaging,ContentType=WindowsRuntime]
$engine=[Windows.Media.Ocr.OcrEngine]::TryCreateFromUserProfileLanguages()
if(!$engine){exit 1}
$reader=[IO.BinaryReader]::new([Console]::OpenStandardInput())
$w=$reader.ReadInt32()
$h=$reader.ReadInt32()
if($w -gt [Windows.Media.Ocr.OcrEngine]::MaxImageDimension -or $h -gt [Windows.Media.Ocr.OcrEngine]::MaxImageDimension){exit 1}
$bytes=$reader.ReadBytes($w*$h*4)
if($bytes.Length -ne $w*$h*4){exit 1}
$buffer=[System.Runtime.InteropServices.WindowsRuntime.WindowsRuntimeBufferExtensions]::AsBuffer($bytes)
$bmp=[Windows.Graphics.Imaging.SoftwareBitmap]::CreateCopyFromBuffer($buffer,[Windows.Graphics.Imaging.BitmapPixelFormat]::Bgra8,$w,$h,[Windows.Graphics.Imaging.BitmapAlphaMode]::Ignore)
$op=$engine.RecognizeAsync($bmp)
$method=[System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object { $_.Name -eq 'AsTask' -and $_.IsGenericMethod -and $_.GetGenericArguments().Count -eq 1 -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name.StartsWith('IAsyncOperation') } | Select-Object -First 1
$task=$method.MakeGenericMethod([Windows.Media.Ocr.OcrResult]).Invoke($null,@($op))
$result=$task.GetAwaiter().GetResult()
if(!$result){exit 1}
$boxes=[Collections.Generic.List[object]]::new()
foreach($line in $result.Lines){
 foreach($word in $line.Words){
  $r=$word.BoundingRect
  $boxes.Add(@([int]$r.X,[int]$r.Y,[int]$r.Width,[int]$r.Height))
 }
}
[Console]::Write((ConvertTo-Json -InputObject $boxes.ToArray() -Depth 3 -Compress))
`

func protectImage(ctx context.Context, img *image.RGBA, m []int) error {
	if err := maskRegions(img, m, nil); err != nil {
		return err
	}
	buf := ocrInput(img)
	ctx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	output, err := voiceProcessWith(ctx, localBoxes, string(buf), speechOptions{})
	var boxes [][4]int
	if err != nil || json.Unmarshal([]byte(output), &boxes) != nil || boxes == nil {
		return needAccess
	}
	return maskRegions(img, m, boxes)
}

func ocrInput(img *image.RGBA) []byte {
	buf := make([]byte, 8+len(img.Pix))
	binary.LittleEndian.PutUint32(buf, uint32(img.Bounds().Dx()))
	binary.LittleEndian.PutUint32(buf[4:], uint32(img.Bounds().Dy()))
	for i := 0; i < len(img.Pix); i += 4 {
		buf[i+8], buf[i+9], buf[i+10], buf[i+11] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], 255
	}
	return buf
}

// Raw lines exist only inside the isolated capture process. Return a
// constrained observation to the desktop, never an OCR transcript.
const lineOutput = `
$lines=[Collections.Generic.List[object]]::new()
foreach($line in $result.Lines){
 if(!$line.Words.Count){continue}
 if($lines.Count -ge 512){exit 1}
 $x=$w;$y=$h;$right=0;$bottom=0
 foreach($word in $line.Words){
  $r=$word.BoundingRect
  $x=[Math]::Min([double]$x,[double]$r.X)
  $y=[Math]::Min([double]$y,[double]$r.Y)
  $right=[Math]::Max([double]$right,($r.X+$r.Width))
  $bottom=[Math]::Max([double]$bottom,($r.Y+$r.Height))
 }
 if($line.Text.Length -le 256){
 $lines.Add(@{Text=$line.Text;Bounds=@([int]$x,[int]$y,[int]($right-$x),[int]($bottom-$y))})
 }
}
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
[Console]::Write((ConvertTo-Json -InputObject $lines.ToArray() -Depth 4 -Compress))
`

func readLocalLines(ctx context.Context, img *image.RGBA, q readQuery) (observation, error) {
	before, _, _ := strings.Cut(localBoxes, "$boxes=")
	child, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	raw, err := voiceProcessWith(child, before+lineOutput, string(ocrInput(img)), speechOptions{})
	var lines []localLine
	if err != nil || len(raw) > 512<<10 || json.Unmarshal([]byte(raw), &lines) != nil {
		return observation{}, noReading
	}
	return matchLines(q, lines, img.Bounds())
}
func init() {
	readPixels = func(ctx context.Context, src readSource, q readQuery, mask []int) (observation, error) {
		ctx = captureContext(ctx, src.Window)
		ctx = context.WithValue(ctx, maskKey{}, mask)
		data, err := capture(context.WithValue(ctx, localTextKey{}, q), src.ID)
		var o observation
		if err != nil || json.Unmarshal(data, &o) != nil || o.Method != "OCR" {
			return observation{}, noReading
		}
		return o, nil
	}
}
