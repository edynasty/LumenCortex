//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

// 0: not applied yet; 1: applied before the window was on screen; 2: applied while it was visible.
static int lcxCompactTitlebarState = 0;

// Wails names its unified toolbar "wails.toolbar" (TitleBarHiddenInset). Giving that window the
// compact toolbar style centres the traffic lights at y = 20, the middle of the 40 pt title row.
// Toolbar styles exist from macOS 11; Wails builds for 10.13, where the window keeps its taller
// toolbar rather than failing on a selector that does not exist (review R3 observation 1).
static void lcxApplyCompactTitlebar(void) {
	if (@available(macOS 11.0, *)) {
		for (NSWindow *window in [NSApp windows]) {
			if (![[[window toolbar] identifier] isEqualToString:@"wails.toolbar"]) continue;
			if ([window toolbarStyle] == NSWindowToolbarStyleUnifiedCompact) continue;
			BOOL visible = [window isVisible];
			[window setToolbarStyle:NSWindowToolbarStyleUnifiedCompact];
			if (lcxCompactTitlebarState == 0) lcxCompactTitlebarState = visible ? 2 : 1;
		}
	}
}

// Wails creates the window before NSApplication starts and shows it from its delegate's
// applicationWillFinishLaunching. This observer is registered at load time, before that delegate,
// so it normally runs first and the window never appears with the taller geometry.
__attribute__((constructor)) static void lcxObserveLaunch(void) {
	@autoreleasepool {
		[[NSNotificationCenter defaultCenter] addObserverForName:NSApplicationWillFinishLaunchingNotification
		                                                  object:nil
		                                                   queue:nil
		                                              usingBlock:^(NSNotification *note) { lcxApplyCompactTitlebar(); }];
	}
}

static void lcxApplyCompactTitlebarOnMain(void) {
	dispatch_async(dispatch_get_main_queue(), ^{ lcxApplyCompactTitlebar(); });
}

static int lcxCompactTitlebarStateValue(void) { return lcxCompactTitlebarState; }
*/
import "C"

// ensureCompactTitlebar is the fallback for the launch observer: notification order is not
// guaranteed, so startup applies the style again on the main thread. Applying it twice is a no-op.
func ensureCompactTitlebar() {
	C.lcxApplyCompactTitlebarOnMain()
}

// compactTitlebarState reports when the compact style was applied: 0 not yet, 1 before the window
// was on screen, 2 while it was visible (the traffic lights would have moved in front of the user).
func compactTitlebarState() int {
	return int(C.lcxCompactTitlebarStateValue())
}
