package ui

import (
	"image"
	"math"
	"testing"

	"gioui.org/f32"
)

func TestApplyLightboxZoom_KeepsPivotStationary(t *testing.T) {
	vpCenter := f32.Pt(400, 300)
	pivot := f32.Pt(520, 220)
	oldScale := float32(1.0)
	oldPan := f32.Point{}

	newScale, newPan := applyLightboxZoom(oldScale, 2.0, 0.25, 8.0, pivot, vpCenter, oldPan)
	if newScale != 2.0 {
		t.Fatalf("expected scale 2.0, got %v", newScale)
	}
	// Image-space coordinate under pivot before zoom:
	imgBefore := f32.Pt((pivot.X-(vpCenter.X+oldPan.X))/oldScale, (pivot.Y-(vpCenter.Y+oldPan.Y))/oldScale)
	// Screen position of that same image-space coordinate after zoom:
	screenAfter := f32.Pt(vpCenter.X+newPan.X+imgBefore.X*newScale, vpCenter.Y+newPan.Y+imgBefore.Y*newScale)
	if math.Abs(float64(screenAfter.X-pivot.X)) > 0.01 || math.Abs(float64(screenAfter.Y-pivot.Y)) > 0.01 {
		t.Fatalf("pivot shifted from %v to %v", pivot, screenAfter)
	}
}

func TestClampLightboxPan_CentersSmallAndClampsLarge(t *testing.T) {
	// Fits inside viewport -> pan snaps back to (0,0).
	p := clampLightboxPan(f32.Pt(120, -90), 800, 600, 400, 300, 40)
	if p.X != 0 || p.Y != 0 {
		t.Fatalf("expected (0,0) when image fits viewport, got %v", p)
	}
	// Larger than viewport -> clamped to half-excess + edgePad.
	p = clampLightboxPan(f32.Pt(999, -999), 800, 600, 1200, 1000, 40)
	if p.X != 240 || p.Y != -240 {
		t.Fatalf("expected (240,-240), got %v", p)
	}
}

func TestLightboxFitScale(t *testing.T) {
	s := lightboxFitScale(image.Pt(1920, 1080), 640, 480, 1.0)
	if math.Abs(float64(s-float32(640)/1920)) > 0.001 {
		t.Fatalf("unexpected fit scale for large image: %v", s)
	}
	// Small image capped at max 2x upscale at 1.0 pxPerDp.
	sSmall := lightboxFitScale(image.Pt(100, 100), 640, 480, 1.0)
	if sSmall != 2.0 {
		t.Fatalf("expected 2.0 max upscale, got %v", sSmall)
	}
}
