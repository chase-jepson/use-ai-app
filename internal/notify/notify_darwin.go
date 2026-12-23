//go:build darwin

package notify

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework UserNotifications
#include <stdlib.h>
#include <stdbool.h>
#import <Foundation/Foundation.h>
#import <UserNotifications/UserNotifications.h>

// UNUserNotificationCenter throws if the process is not a real .app bundle
// (go test, wails dev), so every entry point checks first.
static bool un_isBundled(void) {
	return [[NSBundle mainBundle] bundleIdentifier] != nil;
}

static void un_requestAuth(void) {
	if (!un_isBundled()) {
		return;
	}
	UNUserNotificationCenter *center = [UNUserNotificationCenter currentNotificationCenter];
	[center requestAuthorizationWithOptions:(UNAuthorizationOptionAlert | UNAuthorizationOptionSound)
	                      completionHandler:^(BOOL granted, NSError * _Nullable error){}];
}

static void un_post(const char *title, const char *body) {
	if (!un_isBundled()) {
		return;
	}
	@autoreleasepool {
		UNMutableNotificationContent *content = [[UNMutableNotificationContent alloc] init];
		content.title = [NSString stringWithUTF8String:title];
		content.body = [NSString stringWithUTF8String:body];
		UNNotificationRequest *request =
		    [UNNotificationRequest requestWithIdentifier:[[NSUUID UUID] UUIDString]
		                                         content:content
		                                         trigger:nil];
		[[UNUserNotificationCenter currentNotificationCenter]
		    addNotificationRequest:request
		     withCompletionHandler:^(NSError * _Nullable error){}];
	}
}
*/
import "C"

import "unsafe"

// Init requests notification authorization. Call once at app startup; the
// first run shows macOS's "UseAI wants to send notifications" prompt.
func Init() {
	C.un_requestAuth()
}

// postNative delivers a notification attributed to the app bundle itself.
// Returns false when not running as a bundled .app (dev builds) so the
// caller can fall back to osascript.
func postNative(title, body string) bool {
	if !bool(C.un_isBundled()) {
		return false
	}
	ct := C.CString(title)
	defer C.free(unsafe.Pointer(ct))
	cb := C.CString(body)
	defer C.free(unsafe.Pointer(cb))
	C.un_post(ct, cb)
	return true
}
