// swift-tools-version:6.0
import PackageDescription

// Minimal Swift Testing host for simulators where `xcodebuild test` cannot be used (tvOS 26.5 platform missing).
// It dlopens a SwiftPM-built .xctest binary and runs Swift Testing's SwiftPM entry point.
// Build: see scripts/run-tvos-sim.sh
let platformFrameworks = "/Applications/Xcode.app/Contents/Developer/Platforms/AppleTVSimulator.platform/Developer/Library/Frameworks"
let package = Package(
    name: "swt-runner",
    platforms: [.tvOS(.v17)],
    targets: [
        .executableTarget(
            name: "swt-runner",
            swiftSettings: [.unsafeFlags(["-F", platformFrameworks])],
            linkerSettings: [.unsafeFlags(["-F", platformFrameworks, "-framework", "Testing"])]
        )
    ]
)
