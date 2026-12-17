package main

import (
	"errors"
	"image"
	"math"
	"unicode/utf8"
)

type inkShape struct {
	kind                string
	start, end          image.Point
	leftWing, rightWing image.Point
	radius              int
	label               image.Rectangle
	text                string
	bounds              image.Rectangle
}

// Geometry is in screen pixels. The drawing surface is clipped to the target,
// including when the selected monitor has a negative desktop origin.
func layoutInk(view image.Rectangle, start, end image.Point, a Action) (inkShape, error) {
	bad := errors.New("annotation is outside the window or too small")
	g := inkShape{kind: a.Kind, start: start, end: end}
	if !start.In(view) {
		return g, bad
	}
	line := image.Rectangle{Min: start, Max: end}.Canon()
	switch a.Kind {
	case "point", "circle":
		g.radius = 23
		if a.Kind == "circle" {
			if a.Amount < 1 || a.Amount > 1000 {
				return g, bad
			}
			g.radius = max(3, (min(view.Dx(), view.Dy())*a.Amount+500)/1000)
		}
		g.bounds = image.Rectangle{Min: start, Max: start}.Inset(-g.radius - 8)
		if a.Kind == "point" && a.Text != "" {
			if utf8.RuneCountInString(a.Text) > 150 {
				return g, errors.New("shorten the point label to 150 characters")
			}
			w := min(440, max(78, 28+utf8.RuneCountInString(a.Text)*10), view.Dx()-8)
			if w < 36 || view.Dy() < 50 {
				return g, bad
			}
			x := max(view.Min.X+4, min(view.Max.X-4-w, start.X-w/2))
			y := start.Y - 74
			if y < view.Min.Y+4 {
				y = min(start.Y+34, view.Max.Y-42)
			}
			g.label = image.Rect(x, y, x+w, y+38)
			g.text = a.Text
			g.bounds = g.bounds.Union(g.label.Inset(-4))
		}
	case "highlight":
		if !end.In(view) || line.Empty() {
			return g, bad
		}
		g.bounds = line.Inset(-9)
	case "arrow":
		if !end.In(view) {
			return g, bad
		}
		dx, dy := float64(end.X-start.X), float64(end.Y-start.Y)
		length := math.Hypot(dx, dy)
		if length < 3 {
			return g, bad
		}
		factor := min(26, length*0.42) / length
		dx *= factor
		dy *= factor
		wing := func(side float64) image.Point {
			return end.Sub(image.Pt(int(math.Round(dx-side*dy)), int(math.Round(dy+side*dx))))
		}
		g.leftWing, g.rightWing = wing(0.55), wing(-0.55)
		g.bounds = line.Inset(-36)
	default:
		return g, errors.New("unsupported annotation")
	}
	g.bounds = g.bounds.Intersect(view)
	if g.bounds.Empty() || g.bounds.Dx()*g.bounds.Dy() > 24000000 {
		return g, bad
	}
	return g, nil
}
