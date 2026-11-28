import AppKit
import CoreGraphics
import Foundation

// Real input for the UI probe: events posted through the window server, the path a person's mouse and
// keyboard take, so AppKit (window dragging, activation, menu key equivalents) is part of what a step
// verifies. Needs the Accessibility permission (CGPreflightPostEventAccess). Each command prints one
// JSON object. Screen coordinates are global with a top-left origin (CGWindowList's space); mouse
// commands take points relative to the app window's top-left corner, which for this app (full-size
// content view) are the page's client coordinates, and resolve them against the window as it is then.
//
//   native-input screen                            the main screen's visible frame (menu bar and Dock excluded)
//   native-input bounds <pid>                      the app's largest on-screen window
//   native-input click <pid> <x> <y>               press and release at window point (x, y)
//   native-input drag <pid> <x> <y> <dx> <dy>      press at window point (x, y), move by (dx, dy), release
//   native-input key <pid> <key> [cmd,shift,ctrl,alt]   key press delivered to the app's process only
//
// Mouse commands refuse to run unless a press at the point would reach the app's own window, so it can
// never land in another app, and they put the cursor back afterwards. A press activates the app as a
// person's click would; the runner hands activation back after the step (ProbeDeactivate).

func emit(_ object: [String: Any]) -> Never {
    let data = try! JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
    print(String(data: data, encoding: .utf8)!)
    exit(object["ok"] as? Bool == true ? 0 : 1)
}

func onScreenWindows() -> [[String: Any]] {
    (CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]]) ?? []
}

func ownerPid(_ window: [String: Any]) -> Int32 {
    (window[kCGWindowOwnerPID as String] as? NSNumber)?.int32Value ?? -1
}

func bounds(_ window: [String: Any]) -> CGRect? {
    guard let dict = window[kCGWindowBounds as String] else { return nil }
    return CGRect(dictionaryRepresentation: dict as! CFDictionary)
}

func describe(_ rect: CGRect) -> [String: Double] {
    ["x": rect.minX, "y": rect.minY, "width": rect.width, "height": rect.height]
}

func appWindow(_ pid: Int32) -> CGRect? {
    onScreenWindows().filter { ownerPid($0) == pid }.compactMap(bounds).max { $0.width * $0.height < $1.width * $1.height }
}

func isActive(_ pid: Int32) -> Bool {
    NSWorkspace.shared.frontmostApplication?.processIdentifier == pid
}

// AppKit frames have a bottom-left origin on the primary display; window-server space is top-left.
func topLeft(_ frame: CGRect) -> CGRect {
    let primary = NSScreen.screens.first?.frame.height ?? frame.maxY
    return CGRect(x: frame.minX, y: primary - frame.maxY, width: frame.width, height: frame.height)
}

// Who would receive a press at the point. The Accessibility hit test asks the window server; where it
// has no answer (the title row: AppKit's titlebar view does not implement it), the frontmost window
// containing the point decides, skipping the Dock's windows (by owner: its click-through full-screen
// overlay sits at layer 20, among ordinary layers) and the menu bar layers (24 and up).
func receiver(at point: CGPoint) -> (pid: Int32, name: String)? {
    var element: AXUIElement?
    var pid: pid_t = 0
    if AXUIElementCopyElementAtPosition(AXUIElementCreateSystemWide(), Float(point.x), Float(point.y), &element) == .success,
       let hit = element, AXUIElementGetPid(hit, &pid) == .success {
        return (pid, NSRunningApplication(processIdentifier: pid)?.localizedName ?? "pid \(pid)")
    }
    let dock = NSRunningApplication.runningApplications(withBundleIdentifier: "com.apple.dock").first?.processIdentifier
    for window in onScreenWindows() {
        let layer = (window[kCGWindowLayer as String] as? NSNumber)?.intValue ?? 0
        let alpha = (window[kCGWindowAlpha as String] as? NSNumber)?.doubleValue ?? 1
        guard alpha > 0, layer < 24, ownerPid(window) != dock, let rect = bounds(window), rect.contains(point) else { continue }
        return (ownerPid(window), (window[kCGWindowOwnerName as String] as? String) ?? "unknown")
    }
    return nil
}

// The point must be on a display and a press there must reach the app; otherwise nothing is posted.
func requireTarget(_ point: CGPoint, _ pid: Int32) {
    guard NSScreen.screens.contains(where: { topLeft($0.frame).contains(point) }) else {
        emit(["ok": false, "error": "the point \(point) is on no display"])
    }
    guard let owner = receiver(at: point), owner.pid == pid else {
        emit(["ok": false, "error": "the point is not on the app's window", "coveredBy": receiver(at: point)?.name ?? "nothing"])
    }
}

func post(_ type: CGEventType, at point: CGPoint, source: CGEventSource?, button: CGMouseButton = .left) {
    guard let event = CGEvent(mouseEventSource: source, mouseType: type, mouseCursorPosition: point, mouseButton: button) else { return }
    if type != .mouseMoved {
        event.setIntegerValueField(.mouseEventClickState, value: 1)
    }
    event.post(tap: .cghidEventTap)
}

func restoreCursor(_ cursor: CGPoint) {
    CGWarpMouseCursorPosition(cursor)
    CGAssociateMouseAndMouseCursorPosition(1)
}

let args = Array(CommandLine.arguments.dropFirst())
guard let command = args.first else { emit(["ok": false, "error": "usage: native-input bounds|click|rightclick|drag|key ..."]) }

guard args.count >= 2, let pid = Int32(args[1]) else { emit(["ok": false, "error": "usage: native-input \(command) <pid> ..."]) }
guard CGPreflightPostEventAccess() else {
    emit(["ok": false, "error": "no permission to post events (System Settings > Privacy & Security > Accessibility)"])
}

switch command {
case "bounds":
    guard let rect = appWindow(pid) else { emit(["ok": false, "error": "no on-screen window for pid \(pid)"]) }
    emit(["ok": true, "window": describe(rect), "active": isActive(pid)])

// A press of the left button, or of the right one (a secondary click: WebKit's contextmenu event).
case "click", "rightclick":
    guard args.count == 4, let x = Double(args[2]), let y = Double(args[3]) else {
        emit(["ok": false, "error": "usage: native-input \(command) <pid> <x> <y>"])
    }
    guard let window = appWindow(pid) else { emit(["ok": false, "error": "no on-screen window for pid \(pid)"]) }
    let point = CGPoint(x: window.minX + x, y: window.minY + y)
    requireTarget(point, pid)
    let cursor = CGEvent(source: nil)?.location ?? point
    let activeBefore = isActive(pid)
    let source = CGEventSource(stateID: .hidSystemState)
    let right = command == "rightclick"
    post(.mouseMoved, at: point, source: source)
    usleep(60_000)
    post(right ? .rightMouseDown : .leftMouseDown, at: point, source: source, button: right ? .right : .left)
    usleep(60_000)
    post(right ? .rightMouseUp : .leftMouseUp, at: point, source: source, button: right ? .right : .left)
    usleep(300_000)
    restoreCursor(cursor)
    emit(["ok": true, "at": ["x": point.x, "y": point.y], "activeBefore": activeBefore, "activeAfter": isActive(pid)])

case "drag":
    guard args.count == 6, let x = Double(args[2]), let y = Double(args[3]), let dx = Double(args[4]), let dy = Double(args[5]) else {
        emit(["ok": false, "error": "usage: native-input drag <pid> <x> <y> <dx> <dy>"])
    }
    guard let before = appWindow(pid) else { emit(["ok": false, "error": "no on-screen window for pid \(pid)"]) }
    let start = CGPoint(x: before.minX + x, y: before.minY + y)
    let end = CGPoint(x: start.x + dx, y: start.y + dy)
    requireTarget(start, pid)
    guard NSScreen.screens.contains(where: { topLeft($0.frame).contains(end) }) else {
        emit(["ok": false, "error": "the end point \(end) is on no display"])
    }
    let cursor = CGEvent(source: nil)?.location ?? start
    let activeBefore = isActive(pid)
    let source = CGEventSource(stateID: .hidSystemState)
    post(.mouseMoved, at: start, source: source)
    usleep(80_000)
    post(.leftMouseDown, at: start, source: source)
    // The page sees the press and Wails asks AppKit to start the window drag; give that round trip time.
    usleep(180_000)
    let steps = 24
    for step in 1...steps {
        let t = Double(step) / Double(steps)
        post(.leftMouseDragged, at: CGPoint(x: start.x + dx * t, y: start.y + dy * t), source: source)
        usleep(16_000)
    }
    usleep(120_000)
    post(.leftMouseUp, at: end, source: source)
    usleep(400_000)
    let after = appWindow(pid) ?? before
    let activeAfter = isActive(pid)
    restoreCursor(cursor)
    emit(["ok": true, "at": ["x": start.x, "y": start.y], "activeBefore": activeBefore, "activeAfter": activeAfter,
          "before": describe(before), "after": describe(after), "moved": ["dx": after.minX - before.minX, "dy": after.minY - before.minY]])

case "key":
    let codes: [String: CGKeyCode] = [
        "a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11, "q": 12, "w": 13, "e": 14,
        "r": 15, "y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "9": 25, "7": 26, "8": 28, "0": 29,
        "o": 31, "u": 32, "i": 34, "p": 35, "return": 36, "l": 37, "j": 38, "k": 40, "comma": 43, "n": 45, "m": 46,
        "leftbracket": 33, "rightbracket": 30,
        "tab": 48, "space": 49, "backtick": 50, "escape": 53, "left": 123, "right": 124, "down": 125, "up": 126,
        "f5": 96, "f6": 97, "f9": 101, "f10": 109, "f11": 103,
    ]
    guard args.count >= 3, let code = codes[args[2].lowercased()] else {
        emit(["ok": false, "error": "usage: native-input key <pid> <key> [cmd,shift,ctrl,alt]"])
    }
    var flags: CGEventFlags = []
    for name in (args.count > 3 ? args[3] : "").split(separator: ",") {
        switch name {
        case "cmd": flags.insert(.maskCommand)
        case "shift": flags.insert(.maskShift)
        case "ctrl": flags.insert(.maskControl)
        case "alt": flags.insert(.maskAlternate)
        // A function key from a keyboard carries the fn flag, as AppKit expects of it.
        case "fn": flags.insert(.maskSecondaryFn)
        default: emit(["ok": false, "error": "unknown modifier \(name)"])
        }
    }
    let source = CGEventSource(stateID: .privateState)
    for down in [true, false] {
        guard let event = CGEvent(keyboardEventSource: source, virtualKey: code, keyDown: down) else {
            emit(["ok": false, "error": "could not create the key event"])
        }
        event.flags = flags
        event.postToPid(pid)
        usleep(30_000)
    }
    emit(["ok": true, "key": args[2], "flags": args.count > 3 ? args[3] : "", "active": isActive(pid)])

default:
    emit(["ok": false, "error": "unknown command \(command)"])
}
