import Testing
@testable import UX_Music

/// `collection-shuffle.ts` / `collection-shuffle-control.ts`. Preferences are the contract's, keyed by collection id.
struct ShufflePreferenceTests {
    @Test func contractValuesRoundTrip() {
        #expect(ShufflePreference(contractValue: "on") == .on)
        #expect(ShufflePreference(contractValue: "off") == .off)
        #expect(ShufflePreference(contractValue: "inherit") == .unset)
        #expect(ShufflePreference(contractValue: nil) == .unset)
        #expect(ShufflePreference(contractValue: "maybe") == .unset)
        #expect(ShufflePreference.unset.contractValue == "inherit")
        #expect(ShufflePreference.on.contractValue == "on")
        #expect(ShufflePreference.off.contractValue == "off")
    }

    @Test func labelsAndTooltips() {
        #expect(ShufflePreference.unset.label == "未設定（通常の設定に従う）")
        #expect(ShufflePreference.on.label == "シャッフル")
        #expect(ShufflePreference.off.label == "順番通り")
        #expect(ShufflePreference.on.tooltip == "既定のシャッフル: シャッフル")
        #expect(ShufflePreference.off.accessibilityLabel == "既定のシャッフル設定（現在: 順番通り）")
        #expect(ShufflePreference.menuOrder == [.unset, .on, .off])
    }

    @Test func iconsFollowThePreference() {
        #expect(ShufflePreference.unset.icon == .neutral)
        #expect(ShufflePreference.on.icon == .shuffle)
        #expect(ShufflePreference.off.icon == .ordered)
    }

    @Test func lookupIsByCollectionIdAndAbsentMeansUnset() {
        let table = ShufflePreferences(["alb1": .on, "pl1": .off, "pl2": .unset])
        #expect(table.preference(for: CollectionRef(kind: .album, key: "alb1")) == .on)
        #expect(table.preference(for: CollectionRef(kind: .playlist, key: "pl1")) == .off)
        #expect(table.preference(for: CollectionRef(kind: .playlist, key: "pl2")) == .unset)
        #expect(table.preference(for: CollectionRef(kind: .album, key: "none")) == .unset)
    }

    @Test func updatingASingleEntry() {
        var table = ShufflePreferences(["alb1": .on])
        table.set(.off, for: CollectionRef(kind: .album, key: "alb1"))
        #expect(table.preference(for: CollectionRef(kind: .album, key: "alb1")) == .off)
        table.set(.unset, for: CollectionRef(kind: .album, key: "alb1"))
        #expect(table.preference(for: CollectionRef(kind: .album, key: "alb1")) == .unset)
    }
}
