import Foundation
import CoreGraphics

// Prints the CGWindowID of the largest on-screen window owned by the PID given as the argument.
guard CommandLine.arguments.count == 2, let pid = Int32(CommandLine.arguments[1]) else { exit(2) }
let list = (CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]]) ?? []
var best: (area: Double, id: Int)? = nil
for window in list {
    guard let owner = window[kCGWindowOwnerPID as String] as? NSNumber, owner.int32Value == pid,
          let number = window[kCGWindowNumber as String] as? NSNumber,
          let bounds = window[kCGWindowBounds as String] as? [String: Double] else { continue }
    let area = (bounds["Width"] ?? 0) * (bounds["Height"] ?? 0)
    if best == nil || area > best!.area { best = (area, number.intValue) }
}
guard let found = best, found.area > 0 else { exit(1) }
print(found.id)
