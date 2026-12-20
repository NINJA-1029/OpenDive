package main

import "testing"

func TestIslandDockAndStopAtMixedDPI(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		work                          [4]int32
		dpi, left, top, width, height int32
	}{
		{"primary 100%", [4]int32{0, 0, 1920, 1040}, 96, 837, 12, 246, 46},
		{"left 150%", [4]int32{-2560, -200, -1, 1160}, 144, -1465, -182, 369, 69},
		{"above 200% top taskbar", [4]int32{0, -2080, 3840, 0}, 192, 1674, -2056, 492, 92},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, y, w, h := islandBounds(tc.work, tc.dpi, 7000, 3000, true)
			if x != tc.left || y != tc.top || w != tc.width || h != tc.height {
				t.Fatalf("unexpected docked position (%d,%d), size %dx%d", x, y, w, h)
			}
			// The painted stop icon is centered at (220, 23) in logical units.
			if !islandStopHit(220*tc.dpi/96, 23*tc.dpi/96, w, h) ||
				!islandStopHit(w-h, h/2, w, h) || !islandStopHit(w-1, h/2, w, h) {
				t.Fatal("stop hit area failed to follow scale")
			}
			for _, pos := range [][2]int32{{w - h - 1, h / 2}, {w, h / 2}, {w - 1, -1}, {w - 1, h}, {-1, 0}} {
				if islandStopHit(pos[0], pos[1], w, h) {
					t.Errorf("stop accepted outside point %v", pos)
				}
			}
		})
	}
}

func TestIslandReclampsWhenWorkAreaChanges(t *testing.T) {
	x, y := int32(-600), int32(-300)
	for _, tc := range []struct {
		change            string
		work              [4]int32
		dpi, wantX, wantY int32
	}{
		{"drag on secondary", [4]int32{-1920, -400, 0, 640}, 96, -600, -300},
		{"secondary disconnected", [4]int32{0, 0, 1280, 720}, 144, 0, 0},
		{"taskbar left", [4]int32{72, 0, 1280, 720}, 144, 72, 0},
		{"taskbar top", [4]int32{0, 80, 1280, 720}, 192, 72, 80},
		{"resolution reduced", [4]int32{0, 0, 540, 150}, 192, 48, 58},
	} {
		var w, h int32
		x, y, w, h = islandBounds(tc.work, tc.dpi, x, y, false)
		if x != tc.wantX || y != tc.wantY || x+w > tc.work[2] || y+h > tc.work[3] {
			t.Fatalf("%s: bounds (%d,%d) %dx%d in %v", tc.change, x, y, w, h, tc.work)
		}
	}
}

func TestIslandConstrainedWorkArea(t *testing.T) {
	for _, work := range [][4]int32{{0, 0, 200, 500}, {-800, -60, 0, 0}} {
		x, y, w, h := islandBounds(work, 192, 4096, 4096, false)
		if x < work[0] || y < work[1] || x+w > work[2] || y+h > work[3] || w <= h || h <= 0 || !islandStopHit(w-h/2, h/2, w, h) {
			t.Errorf("inaccessible stop in %v, got (%d,%d) %dx%d", work, x, y, w, h)
		}
	}
	if _, _, w, h := islandBounds([4]int32{0, 0, 0, 768}, 96, 0, 0, true); w != 0 || h != 0 {
		t.Fatal("empty work area should not produce a drawable island")
	}
	if _, _, w, h := islandBounds([4]int32{0, 0, 1024, 768}, 0, 0, 0, true); w != 246 || h != 46 {
		t.Fatal("unavailable DPI must use 100% scale")
	}
}
