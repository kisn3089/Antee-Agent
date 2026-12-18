// swift-tools-version: 6.0
// AgentKit: 앱 공용 Swift 패키지(프로토콜 모델 등). Sources/AgentKit/Protocol/*.gen.swift는 proto/gen.sh가 생성한다.
import PackageDescription

let package = Package(
    name: "AgentKit",
    platforms: [.iOS(.v17), .macOS(.v14), .watchOS(.v10)],
    products: [.library(name: "AgentKit", targets: ["AgentKit"])],
    targets: [
        .target(name: "AgentKit"),
        .testTarget(name: "AgentKitTests", dependencies: ["AgentKit"]),
    ]
)
