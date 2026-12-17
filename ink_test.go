package main

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"
)

func TestInkGeometry(t *testing.T) {
	view := image.Rect(-1280, -100, 0, 620)
	start := image.Pt(-600, 230)
	for _, tc := range []Action{{Kind: "point", Text: "Label • வணக்கம்"}, {Kind: "arrow"}, {Kind: "highlight"}, {Kind: "circle", Amount: 150}} {
		for _, end := range []image.Point{view.Min, view.Max.Sub(image.Pt(1, 1)), image.Pt(-530, 200)} {
			g, err := layoutInk(view, start, end, tc)
			if err != nil || !g.bounds.In(view) || !g.start.In(g.bounds) {
				t.Fatal(tc.Kind, g, err)
			}
			switch tc.Kind {
			case "point":
				if g.label.Empty() || !g.label.In(g.bounds) {
					t.Fatal("label offscreen")
				}
			case "circle":
				if g.radius != 108 {
					t.Fatal("wrong normalized radius", g.radius)
				}
			case "arrow":
				if g.leftWing == g.rightWing || !end.In(g.bounds) {
					t.Fatal("arrowhead missing")
				}
			case "highlight":
				if !end.In(g.bounds) {
					t.Fatal("highlight missing endpoint")
				}
			}
		}
	}
	for _, pos := range []image.Point{view.Min, view.Max.Sub(image.Pt(1, 1))} {
		g, err := layoutInk(view, pos, pos, Action{Kind: "point", Text: strings.Repeat("a", 120)})
		if err != nil || !g.label.In(view) {
			t.Fatal("clipped point label", g, err)
		}
	}
}

func TestInkRejected(t *testing.T) {
	view := image.Rect(0, 0, 300, 300)
	p := image.Pt(50, 50)
	for _, a := range []Action{{Kind: "arrow"}, {Kind: "highlight"}, {Kind: "circle", Amount: -2}, {Kind: "point", Text: strings.Repeat("a", 151)}, {Kind: "type"}} {
		if _, err := layoutInk(view, p, p, a); err == nil {
			t.Fatal("accepted", a.Kind)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(annotate(ctx, "", Action{Kind: "arrow"}), context.Canceled) {
		t.Fatal("cancelled overlay reached desktop")
	}
}
