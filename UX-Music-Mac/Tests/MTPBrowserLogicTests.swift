import Foundation
import Testing
@testable import UX_Music

private func entry(_ name: String, folder: Bool = false, path: String? = nil, size: Int64 = 0) -> MTPFileEntry {
    MTPFileEntry(name: name, path: path ?? "/\(name)", size: size, isFolder: folder, date: "")
}

struct MTPBrowserPathsTests {
    @Test func breadcrumbsStartAtTheDeviceAndAccumulateTheFolders() {
        let crumbs = MTPBrowserPaths.crumbs(path: "/Music/Artist/Album", deviceName: "NW-A306")
        #expect(crumbs.map(\.title) == ["NW-A306", "Music", "Artist", "Album"])
        #expect(crumbs.map(\.path) == ["/", "/Music", "/Music/Artist", "/Music/Artist/Album"])
        #expect(crumbs.map(\.isCurrent) == [false, false, false, true])
    }

    @Test func atTheRootTheDeviceIsTheCurrentCrumb() {
        let crumbs = MTPBrowserPaths.crumbs(path: "/", deviceName: "W")
        #expect(crumbs.count == 1)
        #expect(crumbs[0].isCurrent)
    }

    @Test func trailingAndDoubleSlashesAreIgnored() {
        #expect(MTPBrowserPaths.crumbs(path: "/Music//Artist/", deviceName: "W").map(\.path) == ["/", "/Music", "/Music/Artist"])
    }

    @Test func anEmptyDeviceNameReadsAsDevice() {
        #expect(MTPBrowserPaths.crumbs(path: "/", deviceName: "")[0].title == "デバイス")
    }

    @Test func aChildUsesGosPathOrBuildsOne() {
        #expect(MTPBrowserPaths.childPath(of: entry("a", path: "/Music/a"), in: "/Music") == "/Music/a")
        #expect(MTPBrowserPaths.childPath(of: entry("a", path: ""), in: "/Music") == "/Music/a")
        #expect(MTPBrowserPaths.childPath(of: entry("a", path: ""), in: "/Music/") == "/Music/a")
        #expect(MTPBrowserPaths.childPath(of: entry("a", path: ""), in: "/") == "/a")
    }

    @Test func foldersComeFirstThenByName() {
        let sorted = MTPBrowserPaths.sorted([entry("b.flac"), entry("Zeta", folder: true), entry("a.flac"), entry("Alpha", folder: true)])
        #expect(sorted.map(\.name) == ["Alpha", "Zeta", "a.flac", "b.flac"])
    }
}

struct MTPFileKindTests {
    @Test func symbolsFollowTheExtension() {
        #expect(MTPFileKind.symbolName(for: entry("x", folder: true)) == "folder")
        #expect(MTPFileKind.symbolName(for: entry("a.FLAC")) == "music.note")
        #expect(MTPFileKind.symbolName(for: entry("a.jpg")) == "photo")
        #expect(MTPFileKind.symbolName(for: entry("a.mp4")) == "film")
        #expect(MTPFileKind.symbolName(for: entry("a.pdf")) == "doc.text")
        #expect(MTPFileKind.symbolName(for: entry("a.zip")) == "archivebox")
        #expect(MTPFileKind.symbolName(for: entry("a.unknown")) == "doc")
        #expect(MTPFileKind.symbolName(for: entry("noextension")) == "doc")
    }

    @Test func typeLabels() {
        #expect(MTPFileKind.typeLabel(for: entry("x", folder: true)) == "フォルダ")
        #expect(MTPFileKind.typeLabel(for: entry("a.flac")) == "FLAC")
        #expect(MTPFileKind.typeLabel(for: entry("README")) == "ファイル")
    }

    @Test func sizesAreBlankForFolders() {
        #expect(MTPFileKind.sizeLabel(for: entry("x", folder: true, size: 99)) == "")
        #expect(MTPFileKind.sizeLabel(for: entry("a", size: 1536)) == "1.5 KB")
        #expect(MTPFileKind.sizeLabel(for: entry("a", size: 0)) == "0 Bytes")
    }
}

struct MTPBrowserHistoryTests {
    @Test func visitingTruncatesTheForwardHistory() {
        var history = MTPBrowserHistory(initial: "/")
        #expect(!history.canGoBack)
        #expect(!history.canGoForward)
        history.visit("/Music")
        history.visit("/Music/A")
        #expect(history.canGoBack)
        #expect(history.back() == "/Music")
        #expect(history.canGoForward)
        history.visit("/Other")
        #expect(!history.canGoForward)
        #expect(history.current == "/Other")
        #expect(history.back() == "/Music")
        #expect(history.back() == "/")
        #expect(history.back() == nil)
        #expect(history.forward() == "/Music")
    }

    @Test func goingForwardAtTheEndDoesNothing() {
        var history = MTPBrowserHistory(initial: "/")
        #expect(history.forward() == nil)
        #expect(history.current == "/")
    }
}

struct MTPSelectionTests {
    private let order = ["/a", "/b", "/c", "/d", "/e"]

    @Test func aPlainClickSelectsOnlyThatItem() {
        var selection = MTPSelection()
        selection.selectOnly("/a")
        selection.selectOnly("/c")
        #expect(selection.paths == ["/c"])
    }

    @Test func commandTogglesAnItem() {
        var selection = MTPSelection()
        selection.toggle("/a")
        selection.toggle("/c")
        #expect(selection.paths == ["/a", "/c"])
        selection.toggle("/a")
        #expect(selection.paths == ["/c"])
    }

    @Test func shiftExtendsFromTheLastSelectedItemInListOrder() {
        var selection = MTPSelection()
        selection.selectOnly("/b")
        selection.selectRange(to: "/d", in: order)
        #expect(selection.paths == ["/b", "/c", "/d"])
        var upward = MTPSelection()
        upward.selectOnly("/d")
        upward.selectRange(to: "/b", in: order)
        #expect(upward.paths == ["/b", "/c", "/d"])
    }

    @Test func shiftWithNothingSelectedSelectsJustTheClickedItem() {
        var selection = MTPSelection()
        selection.selectRange(to: "/c", in: order)
        #expect(selection.paths == ["/c"])
    }

    @Test func shiftOnAnUnknownPathChangesNothing() {
        var selection = MTPSelection()
        selection.selectOnly("/a")
        selection.selectRange(to: "/zzz", in: order)
        #expect(selection.paths == ["/a"])
    }

    @Test func clearEmptiesTheSelection() {
        var selection = MTPSelection()
        selection.selectOnly("/a")
        selection.clear()
        #expect(selection.isEmpty)
    }

    @Test func orderedPathsFollowTheList() {
        var selection = MTPSelection()
        selection.toggle("/d")
        selection.toggle("/a")
        #expect(selection.ordered(in: order) == ["/a", "/d"])
    }

    @Test func theModifiersDecideTheClick() {
        #expect(MTPSelection.ClickKind(command: false, shift: false) == .replace)
        #expect(MTPSelection.ClickKind(command: true, shift: false) == .toggle)
        #expect(MTPSelection.ClickKind(command: true, shift: true) == .toggle)
        #expect(MTPSelection.ClickKind(command: false, shift: true) == .range)
    }
}

struct MTPBrowserWordingTests {
    @Test func selectionLabels() {
        #expect(MTPBrowserWording.selectionLabel(count: 1) == "選択中のアイテム")
        #expect(MTPBrowserWording.selectionLabel(count: 3) == "3件選択中")
        #expect(MTPBrowserWording.downloadMenuTitle(count: 3) == "ダウンロード (3件選択中)")
        #expect(MTPBrowserWording.deleteMenuTitle(count: 1) == "削除 (選択中のアイテム)")
    }

    @Test func deleteConfirmation() {
        #expect(MTPBrowserWording.deleteMessage(count: 1) == "このアイテムを削除しますか？\n\nこの操作は取り消せません。")
        #expect(MTPBrowserWording.deleteMessage(count: 4) == "4件のアイテムを削除しますか？\n\nこの操作は取り消せません。")
    }
}

struct MTPTransferTrackerTests {
    private func progress(_ path: String, _ done: Int64, _ total: Int64) -> MTPTransferProgress {
        MTPTransferProgress(name: (path as NSString).lastPathComponent, fullPath: path, bytesTransferred: done, totalBytes: total)
    }

    @Test func beforeTheFirstProgressTheBarIsEmptyAndTheLabelSaysPreparing() {
        let tracker = MTPTransferTracker(direction: .upload, knownTotal: 4)
        #expect(tracker.fraction == 0)
        #expect(tracker.label == "転送を準備中...")
    }

    @Test func eachCompletedFileAdvancesTheKnownTotal() {
        var tracker = MTPTransferTracker(direction: .upload, knownTotal: 4)
        tracker.apply(progress("/a.flac", 50, 100))
        #expect(tracker.completedFiles == 0)
        #expect(tracker.fraction == 0.125)
        #expect(tracker.label == "転送中 (1/4): a.flac")
        tracker.apply(progress("/a.flac", 100, 100))
        #expect(tracker.completedFiles == 1)
        #expect(tracker.fraction == 0.25)
        tracker.apply(progress("/a.flac", 100, 100))
        #expect(tracker.completedFiles == 1) // a repeated final event is not a second file
        tracker.apply(progress("/b.flac", 100, 200))
        #expect(tracker.fraction == 0.25 + 0.125)
        #expect(tracker.label == "転送中 (2/4): b.flac")
    }

    @Test func movingToANewFileCompletesTheOneBefore() {
        var tracker = MTPTransferTracker(direction: .upload, knownTotal: 2)
        tracker.apply(progress("/empty.flac", 0, 0))
        tracker.apply(progress("/b.flac", 10, 100))
        #expect(tracker.completedFiles == 1)
    }

    @Test func theFractionNeverPassesOne() {
        var tracker = MTPTransferTracker(direction: .upload, knownTotal: 1)
        tracker.apply(progress("/a", 100, 100))
        tracker.apply(progress("/b", 100, 100))
        #expect(tracker.fraction == 1)
    }

    @Test func withoutAKnownTotalTheBarIsIndeterminate() {
        var tracker = MTPTransferTracker(direction: .download, knownTotal: nil)
        #expect(tracker.fraction == nil)
        #expect(tracker.label == "ダウンロードを準備中...")
        tracker.apply(progress("/Music/a.flac", 10, 100))
        #expect(tracker.fraction == nil)
        #expect(tracker.label == "ダウンロード中: a.flac (0件完了)")
        tracker.apply(progress("/Music/a.flac", 100, 100))
        #expect(tracker.label == "ダウンロード中: a.flac (1件完了)")
    }

    @Test func preprocessEventsDoNotMoveTheBar() {
        var tracker = MTPTransferTracker(direction: .upload, knownTotal: 4)
        tracker.noteSourceGroup(count: 2)
        #expect(tracker.fraction == 0)
        #expect(tracker.sourceGroups == 1)
    }
}
