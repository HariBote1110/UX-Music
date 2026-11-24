package server

import (
	"encoding/json"
	"fmt"
	"sort"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/cdrip"
)

func (a *App) CDScan() ([]cdrip.Track, error) {
	return a.ripper.GetTrackList()
}

func (a *App) CDSearchTOC(tracks []cdrip.Track) ([]cdrip.ReleaseInfo, error) {
	return cdrip.SearchByTOC(tracks)
}

func (a *App) CDSearchText(query string) ([]cdrip.ReleaseInfo, error) {
	return cdrip.SearchByText(query)
}

func (a *App) CDApplyMetadata(args map[string]interface{}) (*cdrip.ReleaseInfo, error) {
	var tracks []cdrip.Track
	if err := decodeCDPayload(args["tracks"], &tracks); err != nil {
		return nil, fmt.Errorf("曲情報が不正です: %w", err)
	}

	releaseID, _ := args["releaseId"].(string)

	return cdrip.ApplyMetadata(tracks, releaseID)
}

func (a *App) CDSearchVocaDB(query string) ([]cdrip.ReleaseInfo, error) {
	return cdrip.SearchVocaDBByText(query)
}

func (a *App) CDApplyVocaDBMetadata(args map[string]interface{}) (*cdrip.ReleaseInfo, error) {
	var tracks []cdrip.Track
	if err := decodeCDPayload(args["tracks"], &tracks); err != nil {
		return nil, fmt.Errorf("曲情報が不正です: %w", err)
	}

	releaseID, _ := args["releaseId"].(string)

	return cdrip.ApplyVocaDBMetadata(tracks, releaseID)
}

func (a *App) CDStartRip(args map[string]interface{}) (interface{}, error) {
	var tracks []cdrip.Track
	var options cdrip.RipOptions
	invalid := fmt.Errorf("取り込む曲が指定されていません。")
	if err := decodeCDPayload(args["tracksToRip"], &tracks); err != nil || len(tracks) == 0 {
		return nil, invalid
	}
	for _, track := range tracks {
		if track.Number <= 0 {
			return nil, invalid
		}
	}
	if raw, ok := args["options"]; ok && raw != nil {
		if err := decodeCDPayload(raw, &options); err != nil {
			return nil, invalid
		}
	}
	ctx, finish, err := a.ripper.BeginRip()
	if err != nil {
		return nil, err
	}
	defer finish()

	// 設定から cdRipMode を取得してバーストモードを反映
	if options.Mode == "" {
		settings := loadSettingsMap()
		if mode, _ := settings["cdRipMode"].(string); mode == "burst" {
			options.Mode = "burst"
		} else {
			options.Mode = "paranoia"
		}
	}

	// 設定からライブラリパスを取得（未設定ならフォルダ選択ダイアログ）
	libraryPath, err := a.getOrPromptLibraryPath()
	if err != nil || libraryPath == "" {
		return nil, fmt.Errorf("ライブラリパスが設定されていません")
	}

	releasePaths, err := reserveMetadataPaths(a.ripper.OutputDir(libraryPath))
	if err != nil {
		return nil, err
	}
	defer releasePaths()

	fmt.Printf("[Wails] Starting rip of %d tracks to %s\n", len(tracks), libraryPath)

	progressChan := make(chan cdrip.RipProgress)
	progressDone := make(chan struct{})
	go func() {
		defer close(progressDone)
		for p := range progressChan {
			a.emit("rip-progress", p)
		}
	}()

	result := a.ripper.RipContext(ctx, tracks, options, libraryPath, progressChan)
	outputPaths := result.Paths
	close(progressChan)
	<-progressDone

	fmt.Printf("[Wails] Rip completed — %d files created\n", len(outputPaths))

	// 今回リップしたファイルのみをスキャンして重複を防ぐ
	artworksDir := config.GetUserDataPath() + "/Artworks"
	scanResult := scanner.ScanLibrary(outputPaths, artworksDir)

	existingSongs, loadErr := store.Instance.LoadSlice("library")
	if loadErr != nil {
		// Treating a failed load as an empty library would make the Save
		// below overwrite every existing entry with only the new rips.
		return nil, loadErr
	}
	existingPathIndex := map[string]int{}
	for i, item := range existingSongs {
		if m, ok := item.(map[string]interface{}); ok {
			if p, ok := m["path"].(string); ok && p != "" {
				existingPathIndex[p] = i
			}
		}
	}

	newSongs := make([]scanner.Song, 0, len(scanResult.Songs))
	updatedSongIDs := make([]string, 0)
	for _, song := range scanResult.Songs {
		if song.Path == "" {
			continue
		}
		if idx, exists := existingPathIndex[song.Path]; exists {
			// 既存エントリを上書き更新（再リップ時はメタデータを最新に）
			if existingMap, ok := existingSongs[idx].(map[string]interface{}); ok {
				mergeScannedSong(existingMap, song)
				if id, ok := existingMap["id"].(string); ok {
					updatedSongIDs = append(updatedSongIDs, id)
				}
			}
			continue
		}
		newSongs = append(newSongs, song)
	}

	// 並列スキャンによる不定順をディスク番号→トラック番号順に正規化してから永続化する
	sort.Slice(newSongs, func(i, j int) bool {
		di, dj := newSongs[i].DiscNumber, newSongs[j].DiscNumber
		if di != dj {
			return di < dj
		}
		return newSongs[i].TrackNumber < newSongs[j].TrackNumber
	})

	for _, song := range newSongs {
		existingPathIndex[song.Path] = len(existingSongs)
		existingSongs = append(existingSongs, song)
	}

	if err := store.Instance.Save("library", existingSongs); err != nil {
		fmt.Printf("[CDRip] Failed to save library: %v\n", err)
		a.emit("show-notification", "取り込んだ曲のライブラリ保存に失敗しました: "+err.Error())
	}

	// cd-rip-complete イベントで通知（scan-complete と区別してビュー再描画を回避）
	a.emit("cd-rip-complete", newSongs)
	a.queueLoudnessAnalysis(outputPaths)

	outputDir := a.ripper.OutputDir(libraryPath)

	response := map[string]interface{}{
		"count":     len(outputPaths),
		"outputDir": outputDir,
		"failed":    result.Failed,
		"cancelled": result.Cancelled,
	}
	finished := map[string]interface{}{
		"count": len(outputPaths), "outputDir": outputDir, "failed": result.Failed, "cancelled": result.Cancelled, "updatedSongIds": updatedSongIDs,
	}
	a.emit("cd-rip-finished", finished)
	if result.ArtworkWarning != "" {
		response["artworkWarning"] = result.ArtworkWarning
	}
	return response, nil
}

func decodeCDPayload(value interface{}, dest interface{}) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dest)
}

// CDCancelRip requests cancellation and retains tracks that have completed.
func (a *App) CDCancelRip() { a.ripper.CancelRip() }

// CDEject releases the disc when no rip is in progress.
func (a *App) CDEject() error { return a.ripper.Eject() }
