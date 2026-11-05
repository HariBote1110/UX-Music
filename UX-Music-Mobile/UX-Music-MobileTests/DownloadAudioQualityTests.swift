import XCTest
import UXMAPITypes
@testable import UX_Music_Mobile

final class DownloadAudioQualityTests: XCTestCase {
    // MARK: - Mapping to the contract's MediaProfile

    func testOriginalQualityDownloadsTheOriginalOnly() {
        for bitrate in DownloadAACBitrate.allCases {
            XCTAssertEqual(DownloadAudioQuality.original.profiles(aacBitrate: bitrate), [.original])
        }
    }

    func testAACQualityDownloadsTheChosenBitrateOnly() {
        XCTAssertEqual(DownloadAudioQuality.aac.profiles(aacBitrate: .kbps128), [.aac_128])
        XCTAssertEqual(DownloadAudioQuality.aac.profiles(aacBitrate: .kbps192), [.aac_192])
        XCTAssertEqual(DownloadAudioQuality.aac.profiles(aacBitrate: .kbps256), [.aac_256])
        XCTAssertEqual(DownloadAudioQuality.aac.profiles(aacBitrate: .kbps320), [.aac_320])
    }

    func testFullPlusAACDownloadsTheOriginalThenTheAACVariant() {
        XCTAssertEqual(DownloadAudioQuality.both.profiles(aacBitrate: .kbps192), [.original, .aac_192])
    }

    func testEveryBitrateHasAContractProfile() {
        XCTAssertEqual(DownloadAACBitrate.allCases.map(\.mediaProfile), [.aac_128, .aac_192, .aac_256, .aac_320])
    }

    func testThePlaybackProfileIsTheFirstDownloadedProfile() {
        // The profile the plan asks Go for must be the one whose bytes sit in the main file.
        XCTAssertEqual(DownloadAudioQuality.original.playbackProfile(aacBitrate: .kbps320), .original)
        XCTAssertEqual(DownloadAudioQuality.aac.playbackProfile(aacBitrate: .kbps320), .aac_320)
        XCTAssertEqual(DownloadAudioQuality.both.playbackProfile(aacBitrate: .kbps320), .original)
    }


    // MARK: - Raw value round-trip / restore

    func testRawValueRoundTrip() {
        for quality in DownloadAudioQuality.allCases {
            XCTAssertEqual(DownloadAudioQuality(rawValue: quality.rawValue), quality)
        }
    }

    func testRestoredFallsBackToOriginalForUnknownRawValue() {
        XCTAssertEqual(DownloadAudioQuality.restored(fromRawValue: "not-a-real-case"), .original)
    }

    func testRestoredFallsBackToOriginalForMissingRawValue() {
        XCTAssertEqual(DownloadAudioQuality.restored(fromRawValue: nil), .original)
    }

    func testRestoredRestoresKnownRawValue() {
        XCTAssertEqual(DownloadAudioQuality.restored(fromRawValue: "aac"), .aac)
        XCTAssertEqual(DownloadAudioQuality.restored(fromRawValue: "both"), .both)
    }

    /// Pins both catalog localisations for `displayName`'s keys directly (rather than only
    /// checking the device's current locale), so a regression in either language's translation
    /// in `Localizable.xcstrings` is caught regardless of which locale the test runs under.
    func testDisplayNamesAreLocalisedInBothLanguages() {
        XCTAssertEqual(localizedString("Full Quality", locale: "ja"), "フル音質")
        XCTAssertEqual(localizedString("AAC (Small)", locale: "ja"), "AAC (小容量)")
        XCTAssertEqual(localizedString("Full + AAC", locale: "ja"), "フル + AAC")

        XCTAssertEqual(localizedString("Full Quality", locale: "en"), "Full Quality")
        XCTAssertEqual(localizedString("AAC (Small)", locale: "en"), "AAC (Small)")
        XCTAssertEqual(localizedString("Full + AAC", locale: "en"), "Full + AAC")

        XCTAssertEqual(DownloadAudioQuality.original.displayName, localizedString("Full Quality"))
        XCTAssertEqual(DownloadAudioQuality.aac.displayName, localizedString("AAC (Small)"))
        XCTAssertEqual(DownloadAudioQuality.both.displayName, localizedString("Full + AAC"))
    }

    // MARK: - DownloadAACBitrate

    func testAACBitrateRawValueRoundTrip() {
        for bitrate in DownloadAACBitrate.allCases {
            XCTAssertEqual(DownloadAACBitrate(rawValue: bitrate.rawValue), bitrate)
        }
    }

    func testAACBitrateAllowedValuesAre128To320() {
        XCTAssertEqual(DownloadAACBitrate.allCases.map(\.rawValue).sorted(), [128, 192, 256, 320])
    }

    func testAACBitrateDefaultIs256() {
        XCTAssertEqual(DownloadAACBitrate.defaultValue, .kbps256)
        XCTAssertEqual(DownloadAACBitrate.defaultValue.rawValue, 256)
    }

    func testAACBitrateRestoredFallsBackToDefaultForInvalidRawValue() {
        XCTAssertEqual(DownloadAACBitrate.restored(fromRawValue: 0), .defaultValue)
        XCTAssertEqual(DownloadAACBitrate.restored(fromRawValue: -1), .defaultValue)
        XCTAssertEqual(DownloadAACBitrate.restored(fromRawValue: 64), .defaultValue)
        XCTAssertEqual(DownloadAACBitrate.restored(fromRawValue: 999), .defaultValue)
    }

    func testAACBitrateRestoredRestoresKnownRawValue() {
        XCTAssertEqual(DownloadAACBitrate.restored(fromRawValue: 128), .kbps128)
        XCTAssertEqual(DownloadAACBitrate.restored(fromRawValue: 192), .kbps192)
        XCTAssertEqual(DownloadAACBitrate.restored(fromRawValue: 256), .kbps256)
        XCTAssertEqual(DownloadAACBitrate.restored(fromRawValue: 320), .kbps320)
    }

    func testAACBitrateDisplayNamesAreLocalisedInBothLanguages() {
        XCTAssertEqual(localizedString("128 kbps", locale: "ja"), "128 kbps")
        XCTAssertEqual(localizedString("192 kbps", locale: "ja"), "192 kbps")
        XCTAssertEqual(localizedString("256 kbps", locale: "ja"), "256 kbps")
        XCTAssertEqual(localizedString("320 kbps", locale: "ja"), "320 kbps")

        XCTAssertEqual(DownloadAACBitrate.kbps128.displayName, localizedString("128 kbps"))
        XCTAssertEqual(DownloadAACBitrate.kbps320.displayName, localizedString("320 kbps"))
    }

    // MARK: - ProgressPublishThrottle (shared with Watch transfer KVO — see WatchTransferTests)

    func testShouldPublishFalseForSubStepAdvance() {
        XCTAssertFalse(ProgressPublishThrottle.shouldPublish(previous: 0.1, next: 0.105))
    }

    func testShouldPublishTrueAtOrAboveStepBoundary() {
        XCTAssertTrue(ProgressPublishThrottle.shouldPublish(previous: 0.1, next: 0.11))
    }

    // MARK: - BulkDownloadStatusReducer
    //
    // Pure status-transition logic for `AppModel.downloadAlbum`/`downloadPlaylistSongs`'s bulk
    // download banner (see `AppModel.bulkDownloadStatus`). Kept as a free function over
    // `BulkDownloadStatus` so the state machine is unit-testable without a real download/network.

    func testStartSetsTotalCountAndZeroesEverythingElse() {
        let status = BulkDownloadStatusReducer.start(total: 5)
        XCTAssertEqual(status.totalCount, 5)
        XCTAssertEqual(status.completedCount, 0)
        XCTAssertEqual(status.currentTitle, "")
        XCTAssertEqual(status.currentFraction, 0)
    }

    func testSongStartedSetsTitleAndResetsFraction() {
        let status = BulkDownloadStatusReducer.songStarted(
            BulkDownloadStatusReducer.progress(BulkDownloadStatusReducer.start(total: 3), fraction: 0.8),
            title: "Track Two"
        )
        XCTAssertEqual(status.currentTitle, "Track Two")
        XCTAssertEqual(status.currentFraction, 0)
        XCTAssertEqual(status.totalCount, 3)
        XCTAssertEqual(status.completedCount, 0)
    }

    func testProgressUpdatesOnlyFraction() {
        let started = BulkDownloadStatusReducer.songStarted(BulkDownloadStatusReducer.start(total: 2), title: "Track One")
        let status = BulkDownloadStatusReducer.progress(started, fraction: 0.42)
        XCTAssertEqual(status.currentFraction, 0.42)
        XCTAssertEqual(status.currentTitle, "Track One")
        XCTAssertEqual(status.totalCount, 2)
    }

    func testSongFinishedIncrementsCompletedAndResetsFraction() {
        let inProgress = BulkDownloadStatusReducer.progress(
            BulkDownloadStatusReducer.songStarted(BulkDownloadStatusReducer.start(total: 2), title: "Track One"),
            fraction: 1.0
        )
        let status = BulkDownloadStatusReducer.songFinished(inProgress)
        XCTAssertEqual(status.completedCount, 1)
        XCTAssertEqual(status.currentFraction, 0)
        XCTAssertEqual(status.totalCount, 2)
    }

    func testFinishReturnsNil() {
        let status = BulkDownloadStatusReducer.start(total: 1)
        XCTAssertNil(BulkDownloadStatusReducer.finish(status))
    }
}
