@_spi(ForToolsIntegrationOnly) import Testing
import Foundation

// usage: swt-runner <path to the test bundle's Mach-O>
guard CommandLine.arguments.count > 1, dlopen(CommandLine.arguments[1], RTLD_NOW) != nil else {
    print("dlopen failed: \(String(cString: dlerror()))")
    exit(2)
}
exit(await __swiftPMEntryPoint())
