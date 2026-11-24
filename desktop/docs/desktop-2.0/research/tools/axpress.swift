// Press one accessibility element of a running app, matched by role and exact label within a y-range of
// the window. Usage: axpress <pid> <role> <label> [maxY]
// Prints what it pressed; presses nothing when no unique match exists.
import Cocoa
import ApplicationServices

let a = CommandLine.arguments
guard a.count >= 4, let pid = pid_t(a[1]) else { print("usage"); exit(2) }
let role = a[2], label = a[3]
let maxY = a.count >= 5 ? Double(a[4]) ?? 1e9 : 1e9
let app = AXUIElementCreateApplication(pid)
func attr(_ e: AXUIElement, _ n: String) -> AnyObject? { var v: AnyObject?; return AXUIElementCopyAttributeValue(e, n as CFString, &v) == .success ? v : nil }
func s(_ e: AXUIElement, _ n: String) -> String { (attr(e, n) as? String) ?? "" }
func frame(_ e: AXUIElement) -> CGRect {
  var p = CGPoint.zero, z = CGSize.zero
  if let pv = attr(e, kAXPositionAttribute) { AXValueGetValue(pv as! AXValue, .cgPoint, &p) }
  if let sv = attr(e, kAXSizeAttribute) { AXValueGetValue(sv as! AXValue, .cgSize, &z) }
  return CGRect(origin: p, size: z)
}
guard let win = (attr(app, kAXWindowsAttribute) as? [AXUIElement])?.first else { print("no window"); exit(1) }
let origin = frame(win).origin
var matches: [AXUIElement] = []
var seen = 0
func walk(_ e: AXUIElement) {
  seen += 1; if seen > 20000 { return }
  if s(e, kAXRoleAttribute) == role && (s(e, kAXTitleAttribute) == label || s(e, kAXDescriptionAttribute) == label) {
    if frame(e).minY - origin.y <= maxY { matches.append(e) }
  }
  for k in (attr(e, kAXChildrenAttribute) as? [AXUIElement]) ?? [] { walk(k) }
}
walk(win)
guard matches.count == 1 else { print("matches: \(matches.count); nothing pressed"); exit(1) }
let f = frame(matches[0])
let r = AXUIElementPerformAction(matches[0], kAXPressAction as CFString)
print("pressed \(role) '\(label)' at \(f.minX - origin.x),\(f.minY - origin.y) \(f.width)x\(f.height): \(r.rawValue)")
