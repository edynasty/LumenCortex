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
// bottom-left of the menu-bar display). Parked: a 16pt sliver of the window is on display `display`
// counted from the right (0 is the rightmost), at its right edge or else its left edge, whichever has
// no other display beyond it, and the pointer passes through the window. The sliver keeps WebKit
// rendering (a window wholly off every display counts as occluded); the rest of the window must be on
// no display, because the window server puts a window on the display holding most of it, and a display
// showing another app's full-screen Space hides it. Shown: the top-right of the menu-bar display's
// visible area, taking clicks. Writes the frame with a top-left origin (as the window server and the
// native input tool use) to out[0..3] and the number of displays to out[4]. Returns 0, 1 no window,
// 2 timed out, 3 no such display, 4 the display has displays beyond both edges (the window stays put).
static int lcxPlaceWindow(int shown, int display, double *out) {
	dispatch_semaphore_t done = dispatch_semaphore_create(0);
	__block int result = 1;
	__block NSRect placed = NSZeroRect;
	__block CGFloat top = 0;
	__block NSUInteger count = 0;
	dispatch_async(dispatch_get_main_queue(), ^{
		NSWindow *window = lcxMainWindow();
		NSArray<NSScreen *> *screens = [NSScreen screens];
		count = [screens count];
		if (window != nil && count > 0) {
			NSRect frame = [window frame];
			NSPoint corner;
			if (shown) {
				NSRect area = [screens[0] visibleFrame];
				corner = NSMakePoint(MAX(NSMinX(area), NSMaxX(area) - NSWidth(frame) - 16), NSMaxY(area) - 24);
			} else {
				NSArray<NSScreen *> *byRight = [screens sortedArrayUsingComparator:^NSComparisonResult(NSScreen *a, NSScreen *b) {
					CGFloat ra = NSMaxX([a frame]), rb = NSMaxX([b frame]);
					return ra > rb ? NSOrderedAscending : ra < rb ? NSOrderedDescending : NSOrderedSame;
				}];
				if (display < 0 || (NSUInteger)display >= count) {
					result = 3;
					dispatch_semaphore_signal(done);
					return;
				}
				NSScreen *target = byRight[display];
				CGFloat topY = NSMaxY([target visibleFrame]) - 24;
				CGFloat edges[2] = { NSMaxX([target frame]) - 16, NSMinX([target frame]) - NSWidth(frame) + 16 };
				BOOL found = NO;
				for (int i = 0; i < 2 && !found; i++) {
					NSRect candidate = NSMakeRect(edges[i], topY - NSHeight(frame), NSWidth(frame), NSHeight(frame));
					BOOL clear = YES;
					for (NSScreen *screen in screens) {
						if (screen != target && NSIntersectsRect(candidate, [screen frame])) clear = NO;
					}
					if (clear) {
						corner = NSMakePoint(edges[i], topY);
						found = YES;
					}
				}
				if (!found) {
					result = 4;
					dispatch_semaphore_signal(done);
					return;
				}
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
	out[4] = (double)count;
	return result;
}
*/
import "C"

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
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

// parkedOn is the display the window was last parked on, plus one; 0 while it is shown or before it is
// first placed. Wails' resize keeps the window's top-left corner, so a window parked by its right-hand
// sliver on a display's left edge is wholly off every display once it narrows. On 2026-11-26 such a
// window still rendered for the 2 s checked, but the runner's premise is a sliver on screen, so repark
// puts it back after every resize (ProbeWindow).
var parkedOn atomic.Int32

// ProbePlace parks the window out of the owner's way on display `display` counted from the right, or
// shows it for a step's real mouse input (lcxPlaceWindow). It returns the window's frame in global
// coordinates with a top-left origin and how many displays there are; for a display with displays
// beyond both edges, only the count and noEdge (the window was not moved).
func (a *App) ProbePlace(shown bool, display int) (map[string]float64, error) {
	var frame [5]C.double
	flag := C.int(0)
	if shown {
		flag = 1
	}
	switch C.lcxPlaceWindow(flag, C.int(display), &frame[0]) {
	case 0:
		if shown {
			parkedOn.Store(0)
		} else {
			parkedOn.Store(int32(display) + 1)
		}
		return map[string]float64{
			"x": float64(frame[0]), "y": float64(frame[1]), "width": float64(frame[2]), "height": float64(frame[3]),
			"displays": float64(frame[4]),
		}, nil
	case 4:
		return map[string]float64{"displays": float64(frame[4]), "noEdge": 1}, nil
	case 1:
		return nil, fmt.Errorf("place: no window")
	case 3:
		return nil, fmt.Errorf("place: no display %d", display)
	default:
		return nil, fmt.Errorf("place: timed out")
	}
}

// repark parks the window again on the display it was parked on, after a resize.
func repark() {
	display := parkedOn.Load() - 1
	if display < 0 {
		return
	}
	var frame [5]C.double
	C.lcxPlaceWindow(0, C.int(display), &frame[0])
}
