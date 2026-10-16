import Testing
@testable import UX_Music

struct RightPaneToggleTests {
    @Test func titleSaysWhatTheCommandWillDo() {
        #expect(RightPaneToggle.title(isCollapsed: false) == "右ペインを隠す")
        #expect(RightPaneToggle.title(isCollapsed: true) == "右ペインを表示")
    }

    @Test func enabledOnlyWhileThePaneCanBeSeen() {
        #expect(RightPaneToggle.isEnabled(isSettingsOpen: false, isFullscreenOpen: false))
        #expect(!RightPaneToggle.isEnabled(isSettingsOpen: true, isFullscreenOpen: false))
        #expect(!RightPaneToggle.isEnabled(isSettingsOpen: false, isFullscreenOpen: true))
        #expect(!RightPaneToggle.isEnabled(isSettingsOpen: true, isFullscreenOpen: true))
    }
}
