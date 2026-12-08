// swift-tools-version: 5.10
import PackageDescription

let package = Package(
    name: "DuomuCore",
    platforms: [
        .iOS(.v17),
        .macOS(.v14)
    ],
    products: [
        .library(
            name: "DuomuCore",
            targets: ["DuomuCore"]
        )
    ],
    targets: [
        .target(
            name: "DuomuCore",
            path: "Sources/DuomuCore"
        ),
        .testTarget(
            name: "DuomuCoreTests",
            dependencies: ["DuomuCore"],
            path: "Tests/DuomuCoreTests"
        )
    ]
)
