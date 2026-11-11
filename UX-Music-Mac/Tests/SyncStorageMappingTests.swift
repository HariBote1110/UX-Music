import Foundation
import Testing
@testable import UX_Music

/// The 保存 tab's two choices and the 同期 tab's encoding, mapped to the contract's cache policy and disc encoding.
struct SyncStorageMappingTests {
    @Test func evictionPoliciesMapToTheTwoCachePolicies() {
        #expect(UXSyncSettings.CachePolicy(evictionPolicy: "manual") == .mirror)
        #expect(UXSyncSettings.CachePolicy(evictionPolicy: "lru") == .selective)
        #expect(UXSyncSettings.CachePolicy(evictionPolicy: "leastPlayed") == .selective)
        #expect(UXSyncSettings.CachePolicy.mirror.evictionPolicy == "manual")
        #expect(UXSyncSettings.CachePolicy.selective.evictionPolicy == "lru")
    }

    @Test func profilesKeepTheTwoChoicesAndReadAnyOtherAsOriginal() {
        #expect(UXSyncSettings.PreferredFormat(profile: "mp3_320") == .mp3_320)
        #expect(UXSyncSettings.PreferredFormat(profile: "original") == .original)
        #expect(UXSyncSettings.PreferredFormat(profile: "aac_256") == .original)
        #expect(UXSyncSettings.PreferredFormat.mp3_320.profile == "mp3_320")
        #expect(UXSyncSettings.PreferredFormat.original.profile == "original")
    }

    @Test func theMinimumFreeSpaceIsSentAsDecimalBytes() {
        #expect(UXSyncSettings.minimumFreeBytes(gb: 5) == "5000000000")
        #expect(UXSyncSettings.minimumFreeBytes(gb: 2.26) == "2300000000") // rounded to a tenth first
        #expect(UXSyncSettings.minimumFreeBytes(gb: 0) == "0")
    }

    @Test func theMinimumFreeSpaceIsReadBackInGigabytes() {
        #expect(UXSyncSettings.minimumFreeSpaceGB(bytes: "1500000000") == 1.5)
        #expect(UXSyncSettings.minimumFreeSpaceGB(bytes: "5000000000") == 5)
        #expect(UXSyncSettings.minimumFreeSpaceGB(bytes: "junk") == 0)
    }

    @Test func theEncodingChoicesMapToDiscEncodings() {
        #expect(UXSyncSettings.EncodingMode.original.format == "flac")
        #expect(UXSyncSettings.EncodingMode.original.bitrateKbps == nil)
        #expect(UXSyncSettings.EncodingMode.mp3_320.format == "mp3")
        #expect(UXSyncSettings.EncodingMode.mp3_320.bitrateKbps == 320)
    }
}

/// The sync screen runs on the contract's operations; the legacy sync channels are no longer in the Mac's catalogue.
struct LegacySyncChannelGuardTests {
    @Test func noLegacySyncChannelIsLeft() {
        let names = CoreClient.methodNames.map(\.name)
        #expect(!names.contains("DiscoverSyncDevices"))
        #expect(!names.contains("ListSyncDevices"))
        #expect(!names.contains("StartSyncPairing"))
        #expect(!names.contains("ConfirmSyncPairing"))
        #expect(!names.contains("PullSyncLibraryAssets"))
        #expect(!names.contains("PushSyncLibraryAssetsWithOptions"))
    }
}
