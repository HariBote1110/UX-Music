import PackageDescription

let package = Package(
    name: "UXMAPI",
    platforms: [.macOS(.v14), .iOS(.v17), .watchOS(.v10), .tvOS(.v17)],
    products: [
        .library(name: "UXMAPITypes", targets: ["UXMAPITypes"]),
        .library(name: "UXMAPIClient", targets: ["UXMAPIClient"]),
    ],
    dependencies: [
        .package(url: "https://github.com/apple/swift-openapi-generator", exact: "1.14.1"),
        .package(url: "https://github.com/apple/swift-openapi-runtime", exact: "1.13.1"),
        .package(url: "https://github.com/apple/swift-openapi-urlsession", exact: "1.3.2"),
    ],
    targets: [
        .target(name: "UXMAPITypes", dependencies: [
            .product(name: "OpenAPIRuntime", package: "swift-openapi-runtime"),
        ], plugins: [.plugin(name: "OpenAPIGenerator", package: "swift-openapi-generator")]),
        .target(name: "UXMAPIClient", dependencies: [
            "UXMAPITypes",
            .product(name: "OpenAPIRuntime", package: "swift-openapi-runtime"),
            .product(name: "OpenAPIURLSession", package: "swift-openapi-urlsession"),
        ], plugins: [.plugin(name: "OpenAPIGenerator", package: "swift-openapi-generator")]),
        .testTarget(name: "UXMAPITests", dependencies: [
            "UXMAPITypes", "UXMAPIClient",
            .product(name: "OpenAPIRuntime", package: "swift-openapi-runtime"),
        ], resources: [.process("Fixtures")]),
    ]
)
