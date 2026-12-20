package main

// Work areas and pointer positions are signed virtual-desktop pixels.
// Keep the painted stop button and its hit area on the same scale.
func islandBounds(work [4]int32, dpi int32, x, y int32, centered bool) (left, top, width, height int32) {
	if dpi <= 0 {
		dpi = 96
	}
	availableX, availableY := work[2]-work[0], work[3]-work[1]
	if availableX <= 0 || availableY <= 0 {
		return 0, 0, 0, 0
	}
	width, height = 246*dpi/96, 46*dpi/96
	if width > availableX || height > availableY {
		height = min(availableY, availableX*46/246)
		width = height * 246 / 46
	}
	if centered {
		x, y = work[0]+(availableX-width)/2, work[1]+12*dpi/96
	}
	return max(work[0], min(x, work[2]-width)), max(work[1], min(y, work[3]-height)), width, height
}

func islandStopHit(x, y, width, height int32) bool {
	return x >= width-height && x < width && y >= 0 && y < height
}
