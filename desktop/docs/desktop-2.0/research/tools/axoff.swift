import Cocoa
import ApplicationServices
let pid = pid_t(CommandLine.arguments[1])!
let r = AXUIElementSetAttributeValue(AXUIElementCreateApplication(pid), "AXManualAccessibility" as CFString, kCFBooleanFalse)
print("AXManualAccessibility=false: \(r.rawValue)")
