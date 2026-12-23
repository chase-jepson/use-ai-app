// Package notify sends macOS notifications and sounds via system tools.
package notify

import (
	"os/exec"
	"strings"
)

const (
	warningSound  = "/System/Library/Sounds/Glass.aiff"
	criticalSound = "/System/Library/Sounds/Sosumi.aiff"
)

// Send shows a notification center banner and plays a sound. The banner is
// posted natively (attributed to the app); osascript is only the fallback
// for unbundled dev builds, where it shows up as Script Editor.
func Send(title, message string, critical bool) {
	sound := warningSound
	if critical {
		sound = criticalSound
	}
	_ = exec.Command("/usr/bin/afplay", sound).Start()

	if postNative(title, message) {
		return
	}
	script := `display notification "` + escape(message) + `" with title "` + escape(title) + `"`
	_ = exec.Command("/usr/bin/osascript", "-e", script).Run()
}

// escape neutralizes AppleScript string metacharacters.
func escape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}
