// swift-tools-version:6.0
import PackageDescription

// Phase 0 research spike (disposable): pinned URLSession transport for the LAN server.
let package = Package(
    name: "UXMPinnedTransport",
    platforms: [.macOS(.v14), .iOS(.v17), .watchOS(.v10), .tvOS(.v17)],
    products: [.library(name: "UXMPinnedTransport", targets: ["UXMPinnedTransport"])],
    targets: [
        .target(name: "UXMPinnedTransport"),
        .testTarget(name: "UXMPinnedTransportTests", dependencies: ["UXMPinnedTransport"]),
    ]
)
