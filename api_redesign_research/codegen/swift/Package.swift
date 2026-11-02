// swift-tools-version:6.0
import PackageDescription

// Phase 0 research spike (disposable). Versions are pinned exactly on purpose.
let package = Package(
    name: "UXMAPI",
    platforms: [.macOS(.v14), .iOS(.v17), .watchOS(.v10), .tvOS(.v17)],
    products: [
        .library(name: "UXMAPITypes", targets: ["UXMAPITypes"]),
        .library(name: "UXMAPIClient", targets: ["UXMAPIClient"]),
        .library(name: "UXMAPITypesTriState", targets: ["UXMAPITypesTriState"]),
    ],
    dependencies: [
        .package(url: "https://github.com/apple/swift-openapi-generator", exact: "1.14.1"),
        .package(url: "https://github.com/apple/swift-openapi-runtime", exact: "1.13.1"),
        .package(url: "https://github.com/apple/swift-openapi-urlsession", exact: "1.3.2"),
    ],
    targets: [
        // DTO-only target: generates `types` and nothing else.
        .target(
            name: "UXMAPITypes",
            dependencies: [.product(name: "OpenAPIRuntime", package: "swift-openapi-runtime")],
            plugins: [.plugin(name: "OpenAPIGenerator", package: "swift-openapi-generator")]
        ),
        // Variant: same schema, but TrackMetadataPatchNullable is replaced by a hand-written tri-state
        // type through the generator's `typeOverrides`.
        .target(
            name: "UXMAPITypesTriState",
            dependencies: [.product(name: "OpenAPIRuntime", package: "swift-openapi-runtime")],
            plugins: [.plugin(name: "OpenAPIGenerator", package: "swift-openapi-generator")]
        ),
        // Client target: generates `client` only and imports the types from UXMAPITypes.
        .target(
            name: "UXMAPIClient",
            dependencies: [
                "UXMAPITypes",
                .product(name: "OpenAPIRuntime", package: "swift-openapi-runtime"),
                .product(name: "OpenAPIURLSession", package: "swift-openapi-urlsession"),
            ],
            plugins: [.plugin(name: "OpenAPIGenerator", package: "swift-openapi-generator")]
        ),
        .testTarget(
            name: "UXMAPITests",
            dependencies: [
                "UXMAPITypes",
                "UXMAPIClient",
                "UXMAPITypesTriState",
                .product(name: "OpenAPIRuntime", package: "swift-openapi-runtime"),
            ],
            resources: [.process("Fixtures")]
        ),
    ]
)
