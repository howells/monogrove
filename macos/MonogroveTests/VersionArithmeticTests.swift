import XCTest
@testable import Monogrove

final class VersionArithmeticTests: XCTestCase {
    func testPrereleaseSortsBeforeItsRelease() throws {
        let beta = try XCTUnwrap(LooseVersion("1.2.3-beta.1"))
        let release = try XCTUnwrap(LooseVersion("1.2.3"))
        XCTAssertLessThan(beta, release)
        XCTAssertFalse(release < beta)
        XCTAssertLessThan(try XCTUnwrap(LooseVersion("1.2.2")), beta)
    }

    func testBuildMetadataIsNotAPrerelease() throws {
        let built = try XCTUnwrap(LooseVersion("1.2.3+build.5"))
        XCTAssertFalse(built.isPrerelease)
        XCTAssertEqual(built.parts, [1, 2, 3])
    }

    func testJumpRequiresAnUpgrade() {
        XCTAssertNil(VersionJump(from: "1.2.3", to: "1.2.3"))
        XCTAssertNil(VersionJump(from: "2.0.0", to: "1.9.0"))
        XCTAssertEqual(VersionJump(from: "1.2.3-beta.1", to: "1.2.3")?.title, "Patch")
        XCTAssertEqual(VersionJump(from: "1.2.3", to: "2.0.0")?.title, "Major")
    }

    func testPathStepNamesKeepScopes() {
        XCTAssertEqual(DependencyPathStep.name("parent@1.0.0"), "parent")
        XCTAssertEqual(DependencyPathStep.name("@auth/core@0.34.2"), "@auth/core")
        XCTAssertEqual(DependencyPathStep.name("@scope/bare"), "@scope/bare")
        XCTAssertEqual(DependencyPathStep.name("workspace:packages/ui"), "packages/ui")
    }
}
