// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Oper",
    platforms: [.macOS(.v14)],
    targets: [
        .executableTarget(name: "Oper", path: "Sources/Oper")
    ],
    swiftLanguageModes: [.v5]
)
