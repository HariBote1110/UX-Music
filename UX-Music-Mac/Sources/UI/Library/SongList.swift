import SwiftUI

/// The song list shared by 曲 and the album / playlist pages, built like the web UI's
/// `#music-list` (views.css, element-factory.ts, list-renderer.ts): a header row, then 56px rows
/// with no separators, in a bounded scroll window. A click plays from that row (the visible order is
/// the queue); ⌘-click selects. Right-click on the header chooses the visible columns.
struct SongList: View {
    let songs: [Song]
    /// `QueuePlaySongIDs` context: "" / "album" / "playlist".
    var kind = ""
    var key = ""
    var scrollKey: String?
    /// A For You card: playback starts from its recommendation at the version the card showed.
    var recommendation: PlaybackCollection?

    @Environment(AppModel.self) private var model
    @AppStorage("songColumnsHidden") private var hiddenColumns = ""

    /// The album or playlist this list shows, so playback starts from the collection and Go applies its shuffle preference.
    private var collection: CollectionRef? {
        guard let kind = CollectionRef.Kind(rawValue: kind), !key.isEmpty else { return nil }
        return CollectionRef(kind: kind, key: key)
    }
    private var scrollPage: String { scrollKey ?? ScrollAnchorStore.page(kind: kind, key: key) }

    private var visibleColumns: [SongColumn] {
        let hidden = Set(hiddenColumns.split(separator: ",").map(String.init))
        return SongColumn.allCases.filter { $0.isLocked || !hidden.contains($0.rawValue) }
    }

    var body: some View {
        let index = model.library.index
        let albumKeys = songs.map { index.albumKey(forSongID: $0.id) }
        let positions = AlbumRun.positions(forAlbumKeys: albumKeys)
        let ids = songs.map(\.id)
        let currentID = model.player.currentItem?.id
        let counts = model.library.playCounts
        let downloads = model.sync.downloads
        GeometryReader { proxy in
            let placed = SongColumnLayout.resolve(availableWidth: proxy.size.width, visible: visibleColumns)
            VStack(spacing: 0) {
                SongListHeader(placed: placed, hiddenColumns: $hiddenColumns)
                WindowedScrollView(itemIDs: ids, page: scrollPage, rowHeight: Theme.Metrics.songRowHeight) { offset in
                    let song = songs[offset]
                    SongRow(song: song, number: offset + 1, placed: placed, position: positions[offset],
                            isPlaying: song.id == currentID, playCount: PlayCounts.value(for: song, in: counts),
                            isDownloading: downloads.isDownloading(song.id),
                            isSelected: model.selectedSongIDs.contains(song.id)) {
                        play(at: offset, ids: ids)
                    } toggleSelection: {
                        toggleSelection(song)
                    }
                    .contextMenu { contextMenu(for: song, at: offset, ids: ids) }
                }
            }
        }
        .accessibilityLabel("曲の一覧")
    }

    /// A plain click plays from the row (`handleSongItemClick`); ⌘-click toggles the selection (see
    /// `SongRow`). Ctrl-click is the secondary click on macOS and only opens the context menu.
    private func play(at offset: Int, ids: [String]) {
        if let recommendation {
            model.player.play(songIDs: ids, startIndex: offset, recommendation: recommendation)
        } else {
            model.player.play(songIDs: ids, startIndex: offset, collection: collection)
        }
    }

    /// `list-renderer.ts` row menu: 再生 / プレイリストに追加 ▸ / ライブラリから削除, plus
    /// デバイスへ転送 while an MTP device is connected. The actions apply to
    /// the whole selection when the row is part of it.
    @ViewBuilder
    private func contextMenu(for song: Song, at offset: Int, ids: [String]) -> some View {
        let targets = SongActionTargets.songs(clicked: song, selection: model.selectedSongIDs, in: songs)
        let playlists = model.library.index.playlists
        Button("再生") { play(at: offset, ids: ids) }
        if !playlists.isEmpty {
            Menu("プレイリストに追加") {
                ForEach(playlists) { playlist in
                    Button(playlist.name) { model.addSongs(targets, to: playlist) }
                }
            }
        }
        let editable = MetadataEditTargets.editable(targets)
        if !editable.isEmpty {
            Button("情報を編集...") { model.openMetadataEditor(songs: editable) }
        }
        if model.mtp.isConnected {
            Button("デバイスへ転送") { model.transferToDevice(targets) }
        }
        Divider()
        Button(SongActionTargets.deleteMenuTitle(count: targets.count), role: .destructive) { model.confirmDelete(targets) }
    }

    private func toggleSelection(_ song: Song) {
        if model.selectedSongIDs.contains(song.id) { model.selectedSongIDs.remove(song.id) } else { model.selectedSongIDs.insert(song.id) }
    }
}

/// `#music-list-header`: 40px, muted labels, a faint divider at each column edge.
private struct SongListHeader: View {
    let placed: [SongColumnLayout.Placed]
    @Binding var hiddenColumns: String

    var body: some View {
        HStack(spacing: SongColumnLayout.gap) {
            ForEach(placed, id: \.column) { item in
                Text(item.column.label)
                    .font(.system(size: item.column == .hires ? 14.4 : 16))
                    .foregroundStyle(item.column == .hires ? Theme.hiResGold : Theme.textMuted)
                    .lineLimit(1)
                    .frame(width: item.width, height: 40, alignment: centred(item.column) ? .center : .leading)
                    .clipped()
                    .overlay(alignment: .trailing) {
                        if item.column != placed.last?.column {
                            Theme.bgLight.frame(width: 1).padding(.vertical, 6).offset(x: SongColumnLayout.gap / 2)
                        }
                    }
            }
        }
        .padding(.horizontal, SongColumnLayout.horizontalPadding)
        .frame(height: 40)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.bgDark)
        .overlay(alignment: .bottom) { Theme.bgLight.frame(height: 1) }
        .contextMenu {
            ForEach(SongColumn.allCases.filter { !$0.isLocked }) { column in
                Toggle(column.label, isOn: Binding(
                    get: { !hiddenSet.contains(column.rawValue) },
                    set: { isOn in
                        var set = hiddenSet
                        if isOn { set.remove(column.rawValue) } else { set.insert(column.rawValue) }
                        hiddenColumns = SongColumn.allCases.map(\.rawValue).filter(set.contains).joined(separator: ",")
                    }))
            }
        }
    }

    private var hiddenSet: Set<String> { Set(hiddenColumns.split(separator: ",").map(String.init)) }
    private func centred(_ column: SongColumn) -> Bool { column == .index || column == .hires }
}

/// One `.song-item`.
private struct SongRow: View {
    let song: Song
    let number: Int
    let placed: [SongColumnLayout.Placed]
    let position: AlbumRun.Position
    let isPlaying: Bool
    let playCount: Int
    /// A remote song whose download Go has started: its 「DL可能」 badge reads 「取得中」.
    let isDownloading: Bool
    let isSelected: Bool
    let activate: () -> Void
    let toggleSelection: () -> Void
    @State private var isHovered = false

    var body: some View {
        HStack(spacing: SongColumnLayout.gap) {
            ForEach(placed, id: \.column) { item in
                // A fixed-size placeholder always takes the column width, even when the cell is empty (e.g. HR on non-hi-res rows).
                Color.clear
                    .frame(width: item.width, height: Theme.Metrics.songRowHeight)
                    .overlay(alignment: alignment(item.column)) { cell(item.column) }
            }
        }
        .padding(.horizontal, SongColumnLayout.horizontalPadding)
        .frame(height: Theme.Metrics.songRowHeight)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 4).fill(background))
        .overlay(alignment: .leading) {
            if isSelected { Theme.selectedRowEdge.frame(width: 2) }
        }
        .contentShape(Rectangle())
        .onHover { isHovered = $0 }
        .onTapGesture { click() }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([song.title, song.artist, song.album].compactMap { $0 }.joined(separator: "、"))
        .accessibilityValue(isPlaying ? "再生中" : "")
        .accessibilityAddTraits(.isButton)
        .accessibilityAction(named: "再生", activate)
        // Selection is a ⌘-click for pointer users; assistive technologies cannot send one, so the
        // same toggle is offered as a named action.
        .accessibilityAction(named: isSelected ? "選択を解除" : "選択", toggleSelection)
    }

    /// One tap gesture for every modifier (a separate ⌘ gesture stopped the plain one from firing).
    private func click() {
        switch RowClick.action(for: ClickModifiers.current) {
        case .play: activate()
        case .toggleSelection: toggleSelection()
        case .ignore: break
        }
    }

    private var background: Color {
        if isSelected { return isHovered ? Theme.selectedRowHoverBackground : Theme.selectedRowBackground }
        if isPlaying { return Theme.currentRowBackground }
        return isHovered ? Theme.bgLight : .clear
    }

    private func alignment(_ column: SongColumn) -> Alignment {
        column == .index || column == .hires || column == .artwork ? .center : .leading
    }

    @ViewBuilder
    private func cell(_ column: SongColumn) -> some View {
        switch column {
        case .index:
            ZStack {
                Text("\(number)").font(.system(size: 16)).foregroundStyle(Theme.textMuted).opacity(isPlaying ? 0 : 1)
                if isPlaying { PlayingIndicator() }
            }
        case .artwork:
            AlbumRunArtwork(song: song, position: position)
        case .title:
            HStack(spacing: 8) {
                text(song.title ?? "不明なタイトル")
                if let badge = RemoteSongPresentation.badgeText(for: song, isDownloading: isDownloading) {
                    RemoteSongBadge(text: badge)
                }
            }
        case .artist:
            text(song.artist ?? "")
        case .album:
            text(song.album ?? "")
        case .hires:
            if HiResRule.isHiRes(song) { HiResBadge() }
        case .duration:
            Text(TimeFormat.string(song.duration ?? 0))
                .font(.system(size: 16)).foregroundStyle(Theme.textPrimary).fontWeight(isPlaying ? .bold : .regular)
                .padding(.leading, 10)
        case .playCount:
            Text("\(playCount)")
                .font(.system(size: 16)).foregroundStyle(Theme.textPrimary).fontWeight(isPlaying ? .bold : .regular)
                .padding(.leading, 10)
        }
    }

    private func text(_ value: String) -> some View {
        Text(value)
            .font(.system(size: 16, weight: isPlaying ? .bold : .regular))
            .foregroundStyle(Theme.textPrimary)
            .lineLimit(1)
            .truncationMode(.tail)
    }
}

/// `.song-artwork-col`: the 40px thumbnail on the first row of an album run; on the following rows
/// a vertical bracket line (`--text-muted`), ending in a short tick on the last one.
private struct AlbumRunArtwork: View {
    let song: Song
    let position: AlbumRun.Position

    var body: some View {
        ZStack {
            if position.showsArtwork {
                ArtworkView(artworkId: RemoteSongPresentation.artworkID(for: song), pointSize: 40, shape: .rounded(4))
                    .frame(width: 40, height: 40)
            } else {
                GeometryReader { proxy in
                    let x = proxy.size.width / 2
                    let height = proxy.size.height
                    Path { path in
                        path.move(to: CGPoint(x: x, y: 0))
                        path.addLine(to: CGPoint(x: x, y: position == .last ? height / 2 : height))
                        if position == .last {
                            path.move(to: CGPoint(x: x, y: height / 2))
                            path.addLine(to: CGPoint(x: proxy.size.width, y: height / 2))
                        }
                    }
                    .stroke(Theme.textMuted, lineWidth: 1)
                }
            }
        }
    }
}

/// The 「DL可能」 mark after a remote song's title (`sync-availability-badge`).
private struct RemoteSongBadge: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.system(size: 10, weight: .semibold))
            .foregroundStyle(Theme.textSecondary)
            .lineLimit(1)
            .padding(.horizontal, 6).padding(.vertical, 2)
            .background(Capsule().fill(Theme.bgLight))
            .fixedSize()
            .accessibilityLabel(text)
    }
}

/// `.hires-icon`: a 24x14 gold outlined "HR".
private struct HiResBadge: View {
    var body: some View {
        Text("HR")
            .font(.system(size: 9, weight: .bold))
            .foregroundStyle(Theme.hiResGold)
            .frame(width: 24, height: 14)
            .overlay(RoundedRectangle(cornerRadius: 2).strokeBorder(Theme.hiResGold.opacity(0.8), lineWidth: 1))
    }
}

/// `.playing-indicator`: six small bars with artwork colours that follow the music (active mode) or
/// loop decoratively (static mode); see `VisualiserBars`.
private struct PlayingIndicator: View {
    @Environment(AppModel.self) private var model
    @AppStorage("visualiserEcoMode") private var eco = true
    @State private var colours = VisualiserColours.resolve(artwork: nil)

    var body: some View {
        VisualiserBars(isPlaying: model.player.isPlaying,
                       mode: VisualiserPolicy.Mode(setting: model.settings.values.visualiserMode),
                       eco: eco, colours: colours)
            .frame(width: VisualiserBars.size.width, height: VisualiserBars.size.height)
            .accessibilityLabel("再生中")
            .task(id: model.player.currentItem?.artworkId) {
                colours = .resolve(artwork: nil)
                guard let id = model.player.currentItem?.artworkId, !id.isEmpty,
                      let image = await ArtworkStore.shared.image(for: id, bucket: .medium),
                      !Task.isCancelled else { return }
                colours = .resolve(artwork: ArtworkPaletteImage.dominantPair(of: image))
            }
    }
}
