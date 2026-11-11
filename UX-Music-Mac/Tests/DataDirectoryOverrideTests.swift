import Foundation
import Testing
@testable import UX_Music

/// `DataDirectoryOverride`: a build's data directory name becomes the start config's `userDataPath`.
struct DataDirectoryOverrideTests {
    private let applicationSupport = URL(fileURLWithPath: "/Users/t/Library/Application Support", isDirectory: true)

    private func userDataPath(in json: String?) -> String? {
        guard let json,
              let object = try? JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Any]
        else { return nil }
        return object["userDataPath"] as? String
    }

    @Test func validNameBecomesAbsolutePathUnderApplicationSupport() {
        let json = DataDirectoryOverride.startConfigJSON(name: "ux-music-next", applicationSupport: applicationSupport)
        let path = userDataPath(in: json)
        #expect(path == "/Users/t/Library/Application Support/ux-music-next")
        #expect(path?.hasPrefix("/") == true)
        #expect(path?.hasSuffix("/ux-music-next") == true)
    }

    @Test func lettersDigitsDashUnderscoreAndDotAreAccepted() {
        #expect(DataDirectoryOverride.isValidName("ux_music.next-2"))
        #expect(DataDirectoryOverride.startConfigJSON(name: "ux_music.next-2", applicationSupport: applicationSupport) != nil)
    }

    @Test func emptyMissingOrUnexpandedNamesGiveNoOverride() {
        #expect(DataDirectoryOverride.startConfigJSON(name: nil, applicationSupport: applicationSupport) == nil)
        #expect(DataDirectoryOverride.startConfigJSON(name: "", applicationSupport: applicationSupport) == nil)
        #expect(DataDirectoryOverride.startConfigJSON(name: "$(UXM_DATA_DIRECTORY_NAME)", applicationSupport: applicationSupport) == nil)
    }

    @Test func dotNamesAndPathSeparatorsAreRejected() {
        for name in [".", "..", "../x", "a/b", "a\\b", "with space", "日本語"] {
            #expect(!DataDirectoryOverride.isValidName(name), "\(name) must be rejected")
            #expect(DataDirectoryOverride.startConfigJSON(name: name, applicationSupport: applicationSupport) == nil)
        }
    }
}
