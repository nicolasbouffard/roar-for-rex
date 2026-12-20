// swift-tools-version:5.10
import PackageDescription

let package = Package(
    name: "RexMicBridge",
    platforms: [
        .macOS(.v14),
    ],
    targets: [
        .executableTarget(
            name: "RexMicBridge",
            path: "Sources/RexMicBridge"
        ),
    ]
)
