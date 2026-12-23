//go:build darwin

// Package loginitem manages the app's launch-at-login registration via
// SMAppService (macOS 13+). The system service status is the source of
// truth; nothing is stored in the app config.
package loginitem

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework ServiceManagement
#include <stdbool.h>
#import <Foundation/Foundation.h>
#import <ServiceManagement/ServiceManagement.h>

// -1: unavailable (dev build or macOS < 13). Otherwise SMAppServiceStatus:
// 0 notRegistered, 1 enabled, 2 requiresApproval, 3 notFound.
static int li_status(void) {
	if ([[NSBundle mainBundle] bundleIdentifier] == nil) {
		return -1;
	}
	if (@available(macOS 13.0, *)) {
		return (int)[SMAppService mainAppService].status;
	}
	return -1;
}

static bool li_setEnabled(bool enable) {
	if ([[NSBundle mainBundle] bundleIdentifier] == nil) {
		return false;
	}
	if (@available(macOS 13.0, *)) {
		NSError *err = nil;
		if (enable) {
			return [[SMAppService mainAppService] registerAndReturnError:&err];
		}
		return [[SMAppService mainAppService] unregisterAndReturnError:&err];
	}
	return false;
}
*/
import "C"

import "errors"

const statusEnabled = 1

// Enabled reports whether the app is currently registered to launch at login.
func Enabled() bool {
	return int(C.li_status()) == statusEnabled
}

// SetEnabled registers or unregisters the app as a login item.
func SetEnabled(enable bool) error {
	if enable == Enabled() {
		return nil
	}
	if !bool(C.li_setEnabled(C.bool(enable))) {
		return errors.New("could not update login item (unbundled dev build?)")
	}
	return nil
}
