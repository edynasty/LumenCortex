// Read-only accessibility dump of a running app's windows: role, subrole, label, frame.
// Usage: swift axdump.swift <pid> [maxDepth] [--enable-electron]
// Labels are truncated; output stays local (/tmp), it may contain the user's own session titles.
import Cocoa
import ApplicationServices

let args = CommandLine.arguments
guard args.count >= 2, let pid = pid_t(args[1]) else { print("usage: axdump <pid> [depth]"); exit(2) }
let maxDepth = args.count >= 3 ? Int(args[2]) ?? 40 : 40
let app = AXUIElementCreateApplication(pid)
if args.contains("--enable-electron") {
  // Electron's documented switch for assistive technology: builds the web content AX tree.
  let r = AXUIElementSetAttributeValue(app, "AXManualAccessibility" as CFString, kCFBooleanTrue)
  print("AXManualAccessibility set: \(r.rawValue)")
  Thread.sleep(forTimeInterval: 1.5)
}

func attr(_ e: AXUIElement, _ name: String) -> AnyObject? {
  var v: AnyObject?
  return AXUIElementCopyAttributeValue(e, name as CFString, &v) == .success ? v : nil
}
func str(_ e: AXUIElement, _ name: String) -> String? {
  guard let v = attr(e, name) else { return nil }
  if let s = v as? String { return s }
  return nil
}
func frame(_ e: AXUIElement) -> CGRect? {
  var p = CGPoint.zero, s = CGSize.zero
  guard let pv = attr(e, kAXPositionAttribute), let sv = attr(e, kAXSizeAttribute) else { return nil }
  AXValueGetValue(pv as! AXValue, .cgPoint, &p)
  AXValueGetValue(sv as! AXValue, .cgSize, &s)
  return CGRect(origin: p, size: s)
}
var count = 0
func dump(_ e: AXUIElement, _ depth: Int, _ origin: CGPoint) {
  count += 1
  if count > 4000 || depth > maxDepth { return }
  let role = str(e, kAXRoleAttribute) ?? "?"
  let sub = str(e, kAXSubroleAttribute).map { "/\($0)" } ?? ""
  var label = [str(e, kAXTitleAttribute), str(e, kAXDescriptionAttribute), str(e, kAXValueAttribute), str(e, "AXDOMClassList")]
    .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " | ")
  if let classes = attr(e, "AXDOMClassList") as? [String] { label += " .\(classes.joined(separator: "."))" }
  if label.count > 90 { label = String(label.prefix(90)) + "…" }
  var f = ""
  if let r = frame(e) { f = String(format: "[%.0f,%.0f %.0fx%.0f]", r.minX - origin.x, r.minY - origin.y, r.width, r.height) }
  print(String(repeating: "  ", count: depth) + "\(role)\(sub) \(f) \(label)")
  if let kids = attr(e, kAXChildrenAttribute) as? [AXUIElement] {
    for k in kids { dump(k, depth + 1, origin) }
  }
}
guard let windows = attr(app, kAXWindowsAttribute) as? [AXUIElement] else { print("no windows (AX denied or none)"); exit(1) }
print("windows: \(windows.count)")
for w in windows {
  let r = frame(w) ?? .zero
  print("WINDOW \(str(w, kAXTitleAttribute) ?? "") frame=\(r)")
  dump(w, 0, r.origin)
}
