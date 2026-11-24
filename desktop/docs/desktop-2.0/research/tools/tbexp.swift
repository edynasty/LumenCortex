import Cocoa
// Measures where AppKit puts the traffic lights for the title-bar configurations Wails can produce,
// plus the compact toolbar style, on this macOS version.
let app = NSApplication.shared
app.setActivationPolicy(.accessory)
func make(_ name: String, toolbar: Bool, style: NSWindow.ToolbarStyle?) {
  let w = NSWindow(contentRect: NSRect(x: 40, y: 40, width: 600, height: 300),
                   styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
  w.titlebarAppearsTransparent = true
  w.titleVisibility = .hidden
  if toolbar {
    let tb = NSToolbar(identifier: "exp.\(name)")
    tb.showsBaselineSeparator = false
    w.toolbar = tb
  }
  if let style { w.toolbarStyle = style }
  w.orderFront(nil)
  w.layoutIfNeeded()
  let close = w.standardWindowButton(.closeButton)!
  let zoom = w.standardWindowButton(.zoomButton)!
  // Convert to window coordinates measured from the top-left.
  let h = w.frame.height
  let c = close.convert(close.bounds, to: nil)
  let z = zoom.convert(zoom.bounds, to: nil)
  let titlebarH = h - w.contentLayoutRect.height
  print(String(format: "%-28@ titlebar=%.0f close=[x %.0f, top %.0f, %.0fx%.0f] centreY=%.1f zoomRight=%.0f", name as NSString,
               titlebarH, c.minX, h - c.maxY, c.width, c.height, h - c.midY, z.maxX))
  w.close()
}
make("hidden (no toolbar)", toolbar: false, style: nil)
make("hidden-inset (toolbar)", toolbar: true, style: nil)
make("toolbar unified", toolbar: true, style: .unified)
make("toolbar unifiedCompact", toolbar: true, style: .unifiedCompact)
make("toolbar expanded", toolbar: true, style: .expanded)
