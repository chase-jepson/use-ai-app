//go:build darwin

// Package macwin applies window behaviors Wails doesn't expose.
package macwin

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

// The floating widget should be visible on every Space and above
// fullscreen apps; Always-on-Top alone does not cross Spaces.
static void mw_joinAllSpaces(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		for (NSWindow *window in [NSApp windows]) {
			window.collectionBehavior |= NSWindowCollectionBehaviorCanJoinAllSpaces |
			                             NSWindowCollectionBehaviorFullScreenAuxiliary;
		}
	});
}
*/
import "C"

// JoinAllSpaces makes the app's windows visible on every Space, including
// over fullscreen apps. Call after the window exists (domReady).
func JoinAllSpaces() {
	C.mw_joinAllSpaces()
}
