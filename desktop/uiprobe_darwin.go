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

static NSWindow *lcxMainWindow(void) {
	for (NSWindow *window in [NSApp windows]) {
		if (lcxFindWebView([window contentView])) return window;
	}
	return nil;
}

// Places the app's window by the global layout of every display, in AppKit coordinates (origin at the
// bottom-left of the menu-bar display). Parked: only the window's left 16pt is on a display, at the
// right edge of the rightmost one, and the pointer passes through the window; the sliver keeps WebKit
// rendering (a window wholly off every display counts as occluded). Shown: the top-right of the
// menu-bar display's visible area, taking clicks. Writes the frame with a top-left origin (as the
// window server and the native input tool use) to out[0..3]. Returns 0, 1 no window, 2 timed out.
static int lcxPlaceWindow(int shown, double *out) {
	dispatch_semaphore_t done = dispatch_semaphore_create(0);
	__block int result = 1;
	__block NSRect placed = NSZeroRect;
	__block CGFloat top = 0;
	dispatch_async(dispatch_get_main_queue(), ^{
		NSWindow *window = lcxMainWindow();
		NSArray<NSScreen *> *screens = [NSScreen screens];
		if (window != nil && [screens count] > 0) {
			NSRect frame = [window frame];
			NSPoint corner;
			if (shown) {
				NSRect area = [screens[0] visibleFrame];
				corner = NSMakePoint(MAX(NSMinX(area), NSMaxX(area) - NSWidth(frame) - 16), NSMaxY(area) - 24);
			} else {
				NSScreen *rightmost = screens[0];
				for (NSScreen *screen in screens) {
					if (NSMaxX([screen frame]) > NSMaxX([rightmost frame])) rightmost = screen;
				}
				corner = NSMakePoint(NSMaxX([rightmost frame]) - 16, NSMaxY([rightmost visibleFrame]) - 24);
			}
			[window setIgnoresMouseEvents:!shown];
			[window setFrameTopLeftPoint:corner];
			placed = [window frame];
			top = NSMaxY([screens[0] frame]);
			result = 0;
		}
		dispatch_semaphore_signal(done);
	});
	if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(5 * NSEC_PER_SEC))) != 0) return 2;
	dispatch_release(done);
	out[0] = NSMinX(placed);
	out[1] = top - NSMaxY(placed);
	out[2] = NSWidth(placed);
	out[3] = NSHeight(placed);
	return result;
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

// ProbePlace parks the window out of the owner's way, or shows it for a step's real mouse input
// (lcxPlaceWindow). It returns the window's frame in global coordinates with a top-left origin.
func (a *App) ProbePlace(shown bool) (map[string]float64, error) {
	var frame [4]C.double
	flag := C.int(0)
	if shown {
		flag = 1
	}
	switch C.lcxPlaceWindow(flag, &frame[0]) {
	case 0:
		return map[string]float64{"x": float64(frame[0]), "y": float64(frame[1]), "width": float64(frame[2]), "height": float64(frame[3])}, nil
	case 1:
		return nil, fmt.Errorf("place: no window")
	default:
		return nil, fmt.Errorf("place: timed out")
	}
}
