// Read-only: prints every accessibility element of a running app's first window whose frame top lies in
// [yMin, yMax] (window coordinates), with its DOM class list (AXDOMClassList) for web content.
// Usage: fullattr <pid> <yMin> <yMax>. Electron apps expose their web tree only after
// AXManualAccessibility is set (axdump --enable-electron); axoff restores it.
import Cocoa
import ApplicationServices
let a = CommandLine.arguments
let pid = pid_t(a[1])!; let yMin = Double(a[2])!; let yMax = Double(a[3])!
let app = AXUIElementCreateApplication(pid)
func attr(_ e: AXUIElement, _ n: String) -> AnyObject? { var v: AnyObject?; return AXUIElementCopyAttributeValue(e, n as CFString, &v) == .success ? v : nil }
func s(_ e: AXUIElement, _ n: String) -> String { (attr(e, n) as? String) ?? "" }
func frame(_ e: AXUIElement) -> CGRect { var p = CGPoint.zero, z = CGSize.zero
  if let pv = attr(e, kAXPositionAttribute) { AXValueGetValue(pv as! AXValue, .cgPoint, &p) }
  if let sv = attr(e, kAXSizeAttribute) { AXValueGetValue(sv as! AXValue, .cgSize, &z) }
  return CGRect(origin: p, size: z) }
let win = (attr(app, kAXWindowsAttribute) as! [AXUIElement]).first!
let o = frame(win).origin
var n = 0
func walk(_ e: AXUIElement, _ d: Int) {
  n += 1; if n > 30000 { return }
  let f = frame(e); let y = f.minY - o.y
  let role = s(e, kAXRoleAttribute)
  if y >= yMin && y <= yMax && f.height > 0 && f.height < 5000 && role != "AXStaticText" {
    let cls = (attr(e, "AXDOMClassList") as? [String])?.joined(separator: " ") ?? ""
    let lab = [s(e, kAXTitleAttribute), s(e, kAXDescriptionAttribute)].filter { !$0.isEmpty }.joined(separator: "|")
    let kb = s(e, "AXKeyShortcutsValue")
    print(String(format: "%@ [%.0f,%.0f %.0fx%.0f] %@ %@ {%@}", role, f.minX - o.x, y, f.width, f.height, String(lab.prefix(40)), kb, cls))
  }
  for k in (attr(e, kAXChildrenAttribute) as? [AXUIElement]) ?? [] { walk(k, d + 1) }
}
walk(win, 0)
