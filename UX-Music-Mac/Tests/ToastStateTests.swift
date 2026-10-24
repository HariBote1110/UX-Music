import Testing
@testable import UX_Music

/// `notification.ts`: 1 つのトーストを入れ替え、既定 4 秒で消え、`false` なら消えない。
struct ToastStateTests {
    @Test func showsWithTheDefaultFourSecondDuration() {
        var state = ToastState()
        #expect(state.current == nil)
        _ = state.show("保存しました")
        #expect(state.current?.message == "保存しました")
        #expect(state.current?.duration == 4)
    }

    @Test func aNewToastReplacesTheOldOneAndTheOldTimerIsIgnored() {
        var state = ToastState()
        let first = state.show("one")
        let second = state.show("two", duration: 2.5)
        #expect(state.current?.message == "two")
        #expect(state.current?.duration == 2.5)
        state.expire(first)
        #expect(state.current?.message == "two")
        state.expire(second)
        #expect(state.current == nil)
    }

    @Test func persistentToastsHaveNoDuration() {
        var state = ToastState()
        _ = state.show("起動に失敗しました", duration: nil)
        #expect(state.current?.duration == nil)
    }

    @Test func dismissClearsWhateverIsShown() {
        var state = ToastState()
        _ = state.show("x")
        state.dismiss()
        #expect(state.current == nil)
    }
}

/// 取り込み完了のトーストは 「Finder で表示」 のような操作を 1 つ持てる。
@MainActor
struct ToastActionTests {
    private final class Counter { var runs = 0 }

    @Test func aToastCanCarryOneAction() {
        var state = ToastState()
        let counter = Counter()
        _ = state.show("8 曲を取り込みました", duration: 12, action: ToastAction(title: "Finder で表示") { counter.runs += 1 })
        #expect(state.current?.action?.title == "Finder で表示")
        state.current?.action?.handler()
        #expect(counter.runs == 1)
    }

    @Test func aNewToastWithoutAnActionDropsTheOldOne() {
        var state = ToastState()
        _ = state.show("one", action: ToastAction(title: "A") {})
        _ = state.show("two")
        #expect(state.current?.action == nil)
    }

    @Test func plainToastsStillCompareByIdentity() {
        var state = ToastState()
        _ = state.show("same")
        let first = state.current
        _ = state.show("same")
        #expect(state.current != first)
    }
}
