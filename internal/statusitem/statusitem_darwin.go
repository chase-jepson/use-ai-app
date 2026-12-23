//go:build darwin

// Package statusitem installs an NSStatusItem (menu bar icon) whose click
// brings the app's window back. No dropdown menu — the icon is the control.
package statusitem

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
#import <objc/runtime.h>

extern void goStatusItemClicked(void);
extern void goDockReopen(void);

// Wails' AppDelegate does not implement applicationShouldHandleReopen:
// (the message a Dock-icon click sends), so a hidden window stays hidden.
// Add the method to the delegate class at runtime and route it to Go.
static BOOL uc_reopenIMP(id self, SEL _cmd, NSApplication *sender, BOOL hasVisibleWindows) {
	if (!hasVisibleWindows) {
		goDockReopen();
	}
	return YES;
}

static void uc_installDockReopenHandler(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		id<NSApplicationDelegate> delegate = [NSApp delegate];
		if (delegate == nil) {
			return;
		}
		Class cls = object_getClass(delegate);
		SEL sel = @selector(applicationShouldHandleReopen:hasVisibleWindows:);
		if (!class_respondsToSelector(cls, sel)) {
			class_addMethod(cls, sel, (IMP)uc_reopenIMP, "B@:@B");
			// NSApplication caches the delegate's respondsToSelector flags
			// at assignment time; re-assign so the new method is noticed.
			NSApp.delegate = nil;
			NSApp.delegate = delegate;
		}
	});
}

@interface UCStatusTarget : NSObject
- (void)clicked:(id)sender;
@end

@implementation UCStatusTarget
- (void)clicked:(id)sender {
	goStatusItemClicked();
}
@end

static NSStatusItem *ucItem = nil;
static UCStatusTarget *ucTarget = nil;

static void uc_installStatusItem(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		if (ucItem != nil) {
			return;
		}
		ucItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSSquareStatusItemLength];
		NSImage *img = [NSImage imageWithSystemSymbolName:@"gauge.with.needle"
		                         accessibilityDescription:@"UseAI"];
		if (img == nil) {
			img = [NSImage imageWithSystemSymbolName:@"gauge"
			                accessibilityDescription:@"UseAI"];
		}
		if (img != nil) {
			[img setTemplate:YES];
			ucItem.button.image = img;
		} else {
			ucItem.button.title = @"◐";
		}
		ucTarget = [[UCStatusTarget alloc] init];
		ucItem.button.target = ucTarget;
		ucItem.button.action = @selector(clicked:);
	});
}

static void uc_activateApp(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp activateIgnoringOtherApps:YES];
	});
}
*/
import "C"

// Install puts the icon in the menu bar, registers the click handler, and
// wires Dock-icon clicks to the same restore path. Safe to call once at
// startup; the item lives for the process lifetime.
func Install(handler func()) {
	clickHandler = handler
	C.uc_installStatusItem()
	C.uc_installDockReopenHandler()
}

// ActivateApp makes the app frontmost (used after showing the window).
func ActivateApp() {
	C.uc_activateApp()
}
