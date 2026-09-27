import AppKit
import Foundation
import Observation
import SwiftUI

enum SidebarSection: String, CaseIterable, Identifiable {
    case songs, albums, forYou, playlists, artists

    var id: String { rawValue }
    var title: String {
        switch self {
        case .songs: "曲"
        case .albums: "アルバム"
        case .forYou: "For You"
        case .playlists: "プレイリスト"
        case .artists: "アーティスト"
        }
    }
    var systemImage: String {
        switch self {
        case .songs: "music.note"
        case .albums: "square.stack"
        case .forYou: "sparkles"
        case .playlists: "music.note.list"
        case .artists: "music.mic"
        }
    }
    var shortcut: Character {
        switch self {
        case .songs: "1"
        case .albums: "2"
        case .forYou: "3"
        case .playlists: "4"
        case .artists: "5"
        }
    }
}

enum Route: Hashable {
    case section(SidebarSection)
    case album(key: String)
    case artist(name: String)
    case playlist(name: String)

    /// The sidebar item highlighted while this route is shown.
    var sidebarSection: SidebarSection {
        switch self {
        case .section(let section): section
        case .album: .albums
        case .artist: .artists
        case .playlist: .playlists
        }
    }
}

enum RightPaneTab: String, CaseIterable, Identifiable {
    case lyrics, queue, equaliser
    var id: String { rawValue }
    var title: String {
        switch self {
        case .lyrics: "歌詞"
        case .queue: "再生キュー"
        case .equaliser: "EQ"
        }
    }
}

@MainActor
@Observable
final class AppModel {
    let library = LibraryStore()
    let player = PlayerStore()

    private(set) var route: Route = .section(.songs)
    private var backStack: [Route] = []
    var searchText = ""
    var rightPaneTab: RightPaneTab = .lyrics
    var sidebarVisibility: NavigationSplitViewVisibility = .all
    /// The window's width, for sizing the toolbar's now-playing display.
    var windowWidth: CGFloat = 1280
    private(set) var startupError: String?

    @ObservationIgnored private var started = false

    var canGoBack: Bool { !backStack.isEmpty }

    func select(_ section: SidebarSection) {
        backStack.removeAll()
        route = .section(section)
    }

    func open(_ destination: Route) {
        backStack.append(route)
        route = destination
    }

    func goBack() {
        guard let previous = backStack.popLast() else { return }
        route = previous
    }

    /// Starts the Go core and mirrors its events until the calling task is cancelled.
    func start() async {
        guard !started else { return }
        started = true
        do {
            try UXCore.shared.start()
        } catch {
            startupError = error.localizedDescription
            library.markFailed(error.localizedDescription)
            return
        }
        let events = UXCore.shared.events.stream()
        player.loadInitialState()
        Task { await player.runClockPolling() }
        await library.reload()
        #if DEBUG
        DebugLaunch.apply(to: self)
        #endif
        for await event in events {
            await handle(event)
        }
    }

    private func handle(_ event: CoreEvent) async {
        if event.name == "queue-state-changed" {
            if let state = try? event.queueState() { player.apply(state) }
            return
        }
        await library.handle(event)
    }
}
