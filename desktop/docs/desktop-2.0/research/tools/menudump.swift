import Cocoa
import ApplicationServices
// Read-only: lists a running app's menu bar items with their key equivalents. Opens nothing.
let pid = pid_t(CommandLine.arguments[1])!
let filter = CommandLine.arguments.count > 2 ? CommandLine.arguments[2].lowercased() : ""
let app = AXUIElementCreateApplication(pid)
func attr(_ e: AXUIElement, _ n: String) -> AnyObject? { var v: AnyObject?; return AXUIElementCopyAttributeValue(e, n as CFString, &v) == .success ? v : nil }
func kids(_ e: AXUIElement) -> [AXUIElement] { (attr(e, kAXChildrenAttribute) as? [AXUIElement]) ?? [] }
func mods(_ m: Int) -> String { var s = ""; if m & 2 != 0 { s += "⌃" }; if m & 1 != 0 { s += "⇧" }; if m & 4 == 0 { /* option bit is 2? */ }; return s }
guard let bar = attr(app, kAXMenuBarAttribute) else { print("no menu bar"); exit(1) }
for top in kids(bar as! AXUIElement) {
  let title = (attr(top, kAXTitleAttribute) as? String) ?? ""
  for menu in kids(top) {
    for item in kids(menu) {
      let t = (attr(item, kAXTitleAttribute) as? String) ?? ""
      let ch = (attr(item, "AXMenuItemCmdChar") as? String) ?? ""
      let m = (attr(item, "AXMenuItemCmdModifiers") as? Int) ?? 0
      if t.isEmpty { continue }
      // AXMenuItemCmdModifiers: bit0 shift, bit1 option, bit2 control, bit3 no-command
      var k = ""
      if m & 4 != 0 { k += "⌃" }; if m & 2 != 0 { k += "⌥" }; if m & 1 != 0 { k += "⇧" }; if m & 8 == 0 && !ch.isEmpty { k += "⌘" }
      let line = "\(title) > \(t)\(ch.isEmpty ? "" : "  [\(k)\(ch)]")"
      if filter.isEmpty || line.lowercased().contains(filter) { print(line) }
    }
  }
}
