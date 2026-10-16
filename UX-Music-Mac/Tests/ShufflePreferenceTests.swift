import Testing
@testable import UX_Music

/// `collection-shuffle-control.ts` / `collection-shuffle.ts`.
struct ShufflePreferenceTests {
    @Test func goValuesRoundTrip() {
        #expect(ShufflePreference(goValue: "on") == .on)
        #expect(ShufflePreference(goValue: "off") == .off)
        #expect(ShufflePreference(goValue: "") == .unset)
        #expect(ShufflePreference(goValue: nil) == .unset)
        #expect(ShufflePreference(goValue: "maybe") == .unset)
        #expect(ShufflePreference.unset.goValue == "")
        #expect(ShufflePreference.on.goValue == "on")
        #expect(ShufflePreference.off.goValue == "off")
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

    @Test func storeKeysMatchGo() {
        #expect(CollectionRef(kind: .album, key: "abbey road").storeKey == "album:abbey road")
        #expect(CollectionRef(kind: .playlist, key: "夜").storeKey == "playlist:夜")
        #expect(CollectionRef(kind: .album, key: "x").kindName == "album")
        #expect(CollectionRef(kind: .playlist, key: "x").kindName == "playlist")
    }

    @Test func parsingKeepsOnlyKnownKeysAndValues() {
        let table = ShufflePreferences(raw: ["album:a": "on", "playlist:p": "off", "album:b": "weird", "song:z": "on"])
        #expect(table.preference(for: CollectionRef(kind: .album, key: "a")) == .on)
        #expect(table.preference(for: CollectionRef(kind: .playlist, key: "p")) == .off)
        #expect(table.preference(for: CollectionRef(kind: .album, key: "b")) == .unset)
        #expect(table.preference(for: CollectionRef(kind: .album, key: "none")) == .unset)
    }

    @Test func updatingASingleEntry() {
        var table = ShufflePreferences(raw: ["album:a": "on"])
        table.set(.off, for: CollectionRef(kind: .album, key: "a"))
        #expect(table.preference(for: CollectionRef(kind: .album, key: "a")) == .off)
        table.set(.unset, for: CollectionRef(kind: .album, key: "a"))
        #expect(table.preference(for: CollectionRef(kind: .album, key: "a")) == .unset)
    }
}
