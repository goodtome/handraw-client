package desktop

const (
	defaultMainWidth  = 1280
	defaultMainHeight = 840
	defaultMinWidth   = 900
	defaultMinHeight  = 600
	workAreaMargin    = 48
	clampEdgeMargin   = 24
	minAllowedWidth   = 640
	minAllowedHeight  = 440
)

type windowRect struct {
	X      int
	Y      int
	Width  int
	Height int
}

type mainWindowLayout struct {
	X         int
	Y         int
	Width     int
	Height    int
	MinWidth  int
	MinHeight int
	Centered  bool
}

// computeMainWindowLayout sizes and positions the main window inside the
// monitor work area so high-DPI (e.g. 1920x1080@150% = 1280x720) and compact
// screens (e.g. 1366x768) never push the native title bar above the screen.
func computeMainWindowLayout(workArea windowRect) mainWindowLayout {
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return mainWindowLayout{
			Width:     defaultMainWidth,
			Height:    defaultMainHeight,
			MinWidth:  defaultMinWidth,
			MinHeight: defaultMinHeight,
			Centered:  true,
		}
	}

	maxW := workArea.Width - workAreaMargin
	if floorW := min(workArea.Width, minAllowedWidth); maxW < floorW {
		maxW = floorW
	}
	if maxW > workArea.Width {
		maxW = workArea.Width
	}

	maxH := workArea.Height - workAreaMargin
	if floorH := min(workArea.Height, minAllowedHeight); maxH < floorH {
		maxH = floorH
	}
	if maxH > workArea.Height {
		maxH = workArea.Height
	}

	minW := min(defaultMinWidth, max(min(workArea.Width, minAllowedWidth), workArea.Width-64))
	if minW > maxW {
		minW = maxW
	}
	minH := min(defaultMinHeight, max(min(workArea.Height, minAllowedHeight), workArea.Height-64))
	if minH > maxH {
		minH = maxH
	}

	width := min(defaultMainWidth, maxW)
	if width < minW {
		width = minW
	}
	height := min(defaultMainHeight, maxH)
	if height < minH {
		height = minH
	}

	x := workArea.X + max(0, (workArea.Width-width)/2)
	y := workArea.Y + max(0, (workArea.Height-height)/2)
	if x < workArea.X {
		x = workArea.X
	}
	if y < workArea.Y {
		y = workArea.Y
	}

	return mainWindowLayout{
		X:         x,
		Y:         y,
		Width:     width,
		Height:    height,
		MinWidth:  minW,
		MinHeight: minH,
		Centered:  false,
	}
}

// clampWindowRectToWorkArea ensures an existing non-maximized window stays
// inside workArea, always keeping the top title bar (Y >= workArea.Y) visible.
func clampWindowRectToWorkArea(bounds, workArea windowRect, minWidth, minHeight int) (windowRect, bool) {
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return bounds, false
	}

	out := bounds
	if out.Width > workArea.Width {
		targetW := max(minWidth, workArea.Width-clampEdgeMargin)
		if targetW > workArea.Width {
			targetW = workArea.Width
		}
		out.Width = targetW
	}
	if out.Height > workArea.Height {
		targetH := max(minHeight, workArea.Height-clampEdgeMargin)
		if targetH > workArea.Height {
			targetH = workArea.Height
		}
		out.Height = targetH
	}

	if out.X+out.Width > workArea.X+workArea.Width {
		out.X = workArea.X + workArea.Width - out.Width
	}
	if out.X < workArea.X {
		out.X = workArea.X
	}

	if out.Y+out.Height > workArea.Y+workArea.Height {
		out.Y = workArea.Y + workArea.Height - out.Height
	}
	// Clamp top edge last so the title bar is never pushed above the screen.
	if out.Y < workArea.Y {
		out.Y = workArea.Y
	}

	return out, out != bounds
}
