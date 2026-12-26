package ui

import "gioui.org/unit"

// responsiveSidebarWidth chooses a comfortable chat-list width without
// stealing the conversation pane on compact windows. The result is always
// expressed in dp because callers pass it to gtx.Dp. maxWidth is in physical
// pixels, so convert it exactly once using the current DPI scale.
// Keeping sizing policy out of widget rendering makes it easy to test and tune.
func responsiveSidebarWidth(maxWidth int, metric unit.Metric) int {
	preferredDP := sidebarW
	minDP := railW + 220
	maxDP := railW + 310
	if maxWidth <= 0 || metric.PxPerDp <= 0 {
		return preferredDP
	}

	availableDP := int(float64(maxWidth)/float64(metric.PxPerDp)) - 360 // reserve a readable chat pane
	if availableDP < minDP {
		availableDP = minDP
	}
	if availableDP < preferredDP {
		preferredDP = availableDP
	}
	if preferredDP > maxDP {
		preferredDP = maxDP
	}
	return preferredDP
}
