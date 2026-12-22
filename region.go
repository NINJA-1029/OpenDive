package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"time"
)

type regionKey struct{}
type region struct {
	state desktopState
	area  image.Rectangle
}
type regionReview struct {
	grant        *grantSet
	epoch        uint64
	goal, ticket string
	expires      time.Time
	target       region
	frame        []byte
}

var selectRegion = errors.New("Focus a smaller visible control and preview it again.")

// UIA and display coordinates are physical desktop pixels. Round inward at
// fractional scale so adjacent content is never added to the selection.
func (r region) crop(img *image.RGBA) (*image.RGBA, error) {
	d := r.state.display
	if d.W <= 1 || d.H <= 1 || r.area.Empty() || !r.area.In(image.Rect(d.X, d.Y, d.X+d.W, d.Y+d.H)) || r.area.Dx()*r.area.Dy() > d.W*d.H/2 {
		return nil, selectRegion
	}
	b := r.area.Sub(image.Pt(d.X, d.Y))
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	box := image.Rectangle{Min: image.Pt((b.Min.X*w+d.W-1)/d.W, (b.Min.Y*h+d.H-1)/d.H), Max: image.Pt(b.Max.X*w/d.W, b.Max.Y*h/d.H)}
	if box.Dx() < 2 || box.Dy() < 2 {
		return nil, selectRegion
	}
	return img.SubImage(box).(*image.RGBA), nil
}
func (r region) point(now region, x, y int) (image.Point, error) {
	if r != now || x < 0 || y < 0 || x > 1000 || y > 1000 || r.area.Empty() {
		return image.Point{}, staleDesktop
	}
	return r.area.Min.Add(image.Pt((x*(r.area.Dx()-1)+500)/1000, (y*(r.area.Dy()-1)+500)/1000)), nil
}
func focusedRegion(ctx context.Context, g *grantSet) (region, error) {
	d, e := desktopStateFor(g)
	if e != nil {
		return region{}, selectRegion
	}
	src, e := readSourceNow(d.focus)
	if e != nil {
		return region{}, selectRegion
	}
	o, e := inspectControls(ctx, src, readQuery{Kind: "region"})
	b := o.Bounds
	if e != nil || o.State != "region" || b[2] < 2 || b[3] < 2 {
		return region{}, selectRegion
	}
	box := image.Rect(b[0], b[1], b[0]+b[2], b[1]+b[3])
	if !box.In(image.Rect(src.X, src.Y, src.X+src.Width, src.Y+src.Height)) {
		return region{}, selectRegion
	}
	return region{d, box}, nil
}
func (s *service) regionQuestion(ctx context.Context, m islandMessage) (any, error) {
	g := s.access.read()
	valid := func() bool {
		return ctx.Err() == nil && !s.locked.Load() && s.stopEpoch.Load() == m.Epoch && s.access.read() == g && g.session && g.Window && s.access.sends(localQwen(), true) && s.safeScreen()
	}
	if !valid() || unsafePrompt(m.Goal, nil) {
		return nil, needAccess
	}
	pending := s.region.Swap(nil)
	if m.Ticket != "" && (pending == nil || pending.ticket != m.Ticket || pending.epoch != m.Epoch || pending.grant != g || pending.goal != m.Goal || time.Now().After(pending.expires)) {
		return nil, selectRegion
	}
	r, e := focusedRegion(ctx, g)
	if e != nil || !valid() {
		return nil, selectRegion
	}
	frame, e := primaryImage(context.WithValue(context.WithValue(ctx, displayContext{}, r.state.display), regionKey{}, r), s, g)
	if !valid() {
		return nil, needAccess
	}
	if e != nil || len(frame) == 0 {
		return nil, selectRegion
	}
	now, e := focusedRegion(ctx, g)
	if e != nil || now != r || !valid() {
		return nil, selectRegion
	}
	if m.Ticket == "" {
		token := secret()
		s.region.Store(&regionReview{g, m.Epoch, m.Goal, token, time.Now().Add(time.Minute), r, frame})
		return reply{Phase: "crop", Ticket: token, Label: "Focused control", Detail: "Review before sending to Qwen3-VL via local Ollama", Image: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(frame)}, nil
	}
	if pending.target != r || !bytes.Equal(frame, pending.frame) {
		return nil, selectRegion
	}
	answer, e := s.screenAnswer(ctx, m, frame, g)
	if e != nil {
		return nil, e
	}
	return reply{Phase: "done", Label: answer, Detail: "Qwen3-VL · local answer"}, nil
}
func encodeRegion(img *image.RGBA) ([]byte, error) {
	var out bytes.Buffer
	err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 87})
	return out.Bytes(), err
}
