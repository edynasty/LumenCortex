//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa -framework QuartzCore
#include <stdlib.h>
#include "island_darwin.h"
*/
import "C"

import (
	"sync"
	"unsafe"
)

// islandReport takes the native side's events. There is one island in a process, and C calls back without
// a context, so it is a variable; nil while the island is off, when a late event has nobody to go to.
var islandReport struct {
	sync.Mutex
	to func(islandEvent)
}

type nativeIsland struct{}

func openIslandPanel(report func(islandEvent)) islandPanel {
	islandReport.Lock()
	islandReport.to = report
	islandReport.Unlock()
	C.lcxIslandStart()
	return nativeIsland{}
}

func (nativeIsland) show(view []byte) {
	raw := C.CString(string(view))
	defer C.free(unsafe.Pointer(raw))
	C.lcxIslandShow(raw)
}

func (nativeIsland) look() { C.lcxIslandLook() }

func (nativeIsland) close() {
	islandReport.Lock()
	islandReport.to = nil
	islandReport.Unlock()
	C.lcxIslandStop()
}

//export lcxIslandEvent
func lcxIslandEvent(raw *C.char) {
	islandReport.Lock()
	to := islandReport.to
	islandReport.Unlock()
	if to == nil {
		return
	}
	if event, ok := decodeIslandEvent([]byte(C.GoString(raw))); ok {
		to(event)
	}
}
