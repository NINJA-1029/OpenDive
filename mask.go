package main

import (
	"image"
	"image/color"
	"image/draw"
	"regexp"
	"strings"
)

type maskKey struct{}

func validMask(m []int) bool {
	return len(m) == 0 || len(m) == 4 && m[0] >= 0 && m[1] >= 0 && m[0] < m[2] && m[1] < m[3] && m[2] <= 100 && m[3] <= 100
}

// All OCR words are covered, independent of language or recognition text.
// Pad each side to cover antialiasing and the JPEG block boundary.
func cover(img *image.RGBA, rect image.Rectangle) {
	draw.Draw(img, rect.Inset(-16).Intersect(img.Bounds()), image.NewUniform(color.RGBA{18, 22, 28, 255}), image.Point{}, draw.Src)
}
func maskRegions(img *image.RGBA, m []int, words [][4]int) error {
	if !validMask(m) {
		return needAccess
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w < 1 || h < 1 {
		return needAccess
	}
	cover(img, image.Rect(0, 0, w, h/10))
	cover(img, image.Rect(0, h*9/10, w, h))
	cover(img, image.Rect(w*4/5, 0, w, h))
	if len(m) > 0 {
		cover(img, image.Rect(m[0]*w/100, m[1]*h/100, (m[2]*w+99)/100, (m[3]*h+99)/100))
	}
	for _, box := range words {
		x, y, dx, dy := box[0], box[1], box[2], box[3]
		if x < 0 || y < 0 || dx <= 0 || dy <= 0 || dx > w-x || dy > h-y {
			return needAccess
		}
		cover(img, image.Rect(x, y, x+dx, y+dy))
	}
	return nil
}

// Keep provider instructions and action history out of a send if they
// contain likely credentials. OCR text itself never enters either field.
var protectedPrompt = regexp.MustCompile(`(?i)@|\b(password|passcode|pin|otp|token|secret|bearer|credential|api[ _-]?key|recovery code|account number)\b|[\p{Nd}]{4,}|[a-z0-9_-]{32,}`)

func unsafePrompt(q string, history []Action) bool {
	if protectedPrompt.MatchString(q) {
		return true
	}
	var b strings.Builder
	b.WriteString(q)
	for _, a := range history {
		if protectedPrompt.MatchString(a.Text) || protectedPrompt.MatchString(a.Key) {
			return true
		}
		b.WriteString(a.Text)
		b.WriteString(a.Key)
	}
	text := b.String()
	return protectedPrompt.MatchString(text) || privateTerms.MatchString(text)
}
