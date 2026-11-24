//go:build uiprobe && darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>
#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

static WKWebView *lcxFindWebView(NSView *view) {
	if ([view isKindOfClass:[WKWebView class]]) return (WKWebView *)view;
	for (NSView *sub in [view subviews]) {
		WKWebView *found = lcxFindWebView(sub);
		if (found) return found;
	}
	return nil;
}

// Renders the app's web view to a PNG at path, at the screen's backing scale. It asks WebKit for
// the page's own rendering (takeSnapshot), so it needs no screen-recording permission; it shows the
// web content only, not AppKit's traffic lights. Returns 0 on success, 1 no web view, 2 WebKit
// refused, 3 encode or write failed, 4 timed out.
static int lcxSnapshotWebView(const char *cpath) {
	NSString *path = [[NSString alloc] initWithUTF8String:cpath];
	dispatch_semaphore_t done = dispatch_semaphore_create(0);
	__block int result = 4;
	dispatch_async(dispatch_get_main_queue(), ^{
		WKWebView *web = nil;
		for (NSWindow *window in [NSApp windows]) {
			web = lcxFindWebView([window contentView]);
			if (web) break;
		}
		if (!web) {
			result = 1;
			dispatch_semaphore_signal(done);
			return;
		}
		WKSnapshotConfiguration *config = [[WKSnapshotConfiguration alloc] init];
		[web takeSnapshotWithConfiguration:config completionHandler:^(NSImage *image, NSError *error) {
			if (error != nil || image == nil) {
				result = 2;
			} else {
				CGImageRef cg = [image CGImageForProposedRect:NULL context:nil hints:nil];
				NSBitmapImageRep *rep = cg ? [[NSBitmapImageRep alloc] initWithCGImage:cg] : nil;
				NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
				result = (png != nil && [png writeToFile:path atomically:YES]) ? 0 : 3;
				[rep release];
			}
			dispatch_semaphore_signal(done);
		}];
		[config release];
	});
	// The blocks retain path and done; on a timeout the handler may still run later, so they stay alive.
	if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(10 * NSEC_PER_SEC))) != 0) return 4;
	[path release];
	dispatch_release(done);
	return result;
}

// Gives activation back after real input made the app active: the window server activates the app
// that was active before, as when a person clicks back into their own window.
static void lcxDeactivate(void) {
	dispatch_async(dispatch_get_main_queue(), ^{ [NSApp deactivate]; });
}
*/
import "C"

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"
)

// ProbeSnapshot writes the web view's own rendering to path as a PNG. The path must be a .png file
// inside the probe run directory (the parent of LCX_UI_PROBE_DIR), so a page script cannot write
// anywhere else.
func (a *App) ProbeSnapshot(path string) error {
	if probeDir == "" {
		return fmt.Errorf("probe is not running")
	}
	root := filepath.Dir(filepath.Clean(probeDir))
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) || !strings.HasPrefix(clean, root+string(filepath.Separator)) || filepath.Ext(clean) != ".png" {
		return fmt.Errorf("snapshot path must be a .png inside %s", root)
	}
	cpath := C.CString(clean)
	defer C.free(unsafe.Pointer(cpath))
	switch code := C.lcxSnapshotWebView(cpath); code {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("snapshot: no web view")
	case 2:
		return fmt.Errorf("snapshot: WebKit returned no image")
	case 3:
		return fmt.Errorf("snapshot: could not encode or write the PNG")
	default:
		return fmt.Errorf("snapshot: timed out")
	}
}

// ProbeDeactivate hands activation back to the previously active app after a step's real input.
func (a *App) ProbeDeactivate() {
	C.lcxDeactivate()
}
