//go:build windows && !nogui

package desktop

import "testing"

func TestRepairMainWindowStyleBits(t *testing.T) {
	// Standard WS_OVERLAPPEDWINDOW needs no changes.
	const wsOverlappedWindow uintptr = 0x00CF0000
	if got, changed := repairMainWindowStyleBits(wsOverlappedWindow); changed || got != wsOverlappedWindow {
		t.Fatalf("expected standard overlapped window unchanged, got 0x%x (changed=%v)", got, changed)
	}

	// Missing caption/buttons/thickframe + stray WS_POPUP gets repaired.
	const strippedPopup uintptr = winWSPopup | 0x10000000 // WS_POPUP | WS_VISIBLE
	got, changed := repairMainWindowStyleBits(strippedPopup)
	if !changed {
		t.Fatalf("expected stripped style to require repair")
	}
	if got&winWSPopup != 0 {
		t.Fatalf("expected WS_POPUP cleared, got 0x%x", got)
	}
	if got&winRequiredMainFrameStyle != winRequiredMainFrameStyle {
		t.Fatalf("expected all required frame bits set, got 0x%x", got)
	}
}
