package ui

import (
	"testing"

	"gioui.org/unit"
)

func TestResponsiveSidebarWidth(t *testing.T) {
	tests := []struct {
		name  string
		width int // physical pixels
		scale float32
		want  int // dp
	}{
		{"unknown width uses preferred", 0, 1, sidebarW},
		{"standard 1280px at 1x", 1280, 1, 330},
		{"compact 960px at 1x", 960, 1, 330},
		{"compact width retains list", 700, 1, 330},
		{"very narrow width clamps list minimum", 620, 1, 268},
		{"high DPI keeps dp geometry", 2560, 2, 330},
		{"high DPI compact window", 1920, 2, 330},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := unit.Metric{PxPerDp: tt.scale, PxPerSp: tt.scale}
			if got := responsiveSidebarWidth(tt.width, m); got != tt.want {
				t.Errorf("responsiveSidebarWidth(%dpx @ %.1fx) = %ddp, want %ddp", tt.width, tt.scale, got, tt.want)
			}
			if got := responsiveSidebarWidth(tt.width, m); got < railW+220 || got > railW+310 {
				t.Errorf("sidebar width %ddp outside safe bounds", got)
			}
			if tt.width > 0 && float64(responsiveSidebarWidth(tt.width, m))*float64(m.PxPerDp) > float64(tt.width) {
				t.Errorf("sidebar consumes more than available window width")
			}
		})
	}
}
