package autostart

import (
	"strings"
	"testing"
)

func TestLaunchAgentPlistContainsExecutablePath(t *testing.T) {
	xml := buildLaunchAgentPlist("com.sleepycatchat.app", "/Applications/Sleepy Cat Chat.app/Contents/MacOS/Sleepy Cat Chat")
	if !strings.Contains(xml, "com.sleepycatchat.app") || !strings.Contains(xml, "/Applications/Sleepy Cat Chat.app/Contents/MacOS/Sleepy Cat Chat") {
		t.Fatalf("unexpected plist XML: %s", xml)
	}
}
