// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "LaSync",
    platforms: [.macOS(.v14)],
    targets: [
        .executableTarget(name: "LaSync", path: "Sources/LaSync")
    ],
    swiftLanguageModes: [.v5]
)
