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
