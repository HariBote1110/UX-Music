package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"ux-music-sidecar/internal/pathutil"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/normalize"
)

func (a *App) NormalizeAnalyze(path string) normalize.AnalysisResult {
	result := a.normalizer.AnalyzeLoudness(path)
	if result.Success {
		a.saveLoudnessEntry(path, result.Loudness, result.TruePeak)
	}
	return result
}

func (a *App) NormalizeApply(job normalize.NormalizeJob) normalize.NormalizeResult {
	return a.applyNormalizationContext(context.Background(), job)
}

type normalizeStartOptions struct {
	Backup   bool
	BasePath string
	Output   normalize.OutputSettings
}

func parseNormalizeStartOptions(raw interface{}) normalizeStartOptions {
	opts := normalizeStartOptions{
		Backup: false,
		Output: normalize.OutputSettings{
			Mode: "overwrite",
			Path: "",
		},
	}

	switch v := raw.(type) {
	case normalize.OutputSettings:
		if v.Mode != "" {
			opts.Output.Mode = v.Mode
		}
		opts.Output.Path = v.Path
	case map[string]interface{}:
		if mode, ok := v["mode"].(string); ok && mode != "" {
			opts.Output.Mode = mode
		}
		if path, ok := v["path"].(string); ok {
			opts.Output.Path = path
		}
		if outputRaw, ok := v["output"].(map[string]interface{}); ok {
			if mode, ok := outputRaw["mode"].(string); ok && mode != "" {
				opts.Output.Mode = mode
			}
			if path, ok := outputRaw["path"].(string); ok {
				opts.Output.Path = path
			}
		}
		if backup, ok := v["backup"].(bool); ok {
			opts.Backup = backup
		}
		if basePath, ok := v["basePath"].(string); ok {
			opts.BasePath = basePath
		}
	}

	if opts.Output.Mode == "" {
		opts.Output.Mode = "overwrite"
	}
	return opts
}

func normalizeResultEventType(jobType string) string {
	switch jobType {
	case "analyze":
		return "analysis-result"
	case "normalize":
		return "normalize-result"
	default:
		return jobType + "-result"
	}
}

func rehydrateNormalizeFiles(files []interface{}) []interface{} {
	if len(files) == 0 {
		return files
	}
	b, err := json.Marshal(files)
	if err != nil {
		return files
	}
	var out []interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		return files
	}
	return out
}

func rehydrateNormalizeOptions(options interface{}) interface{} {
	if options == nil {
		return options
	}
	b, err := json.Marshal(options)
	if err != nil {
		return options
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		return options
	}
	return out
}

// Active jobs are kept here because App also serves unrelated features.
// Entries are removed when all workers have stopped.
var normalizeJobs sync.Map // *App -> context.CancelFunc

func normalizeParallelism() int {
	concurrency := runtime.GOMAXPROCS(0) - 1
	if concurrency < 1 {
		return 1
	}
	if concurrency > 4 {
		return 4
	}
	return concurrency
}

// NormalizeGetFFmpegStatus uses the same resolver as analysis and normalisation.
func (a *App) NormalizeGetFFmpegStatus() map[string]interface{} {
	path, err := a.normalizer.FFmpegExecutable()
	return map[string]interface{}{"available": err == nil, "path": path}
}

// NormalizeCancelJob cancels the active batch, including its running commands.
func (a *App) NormalizeCancelJob() {
	if value, ok := normalizeJobs.Load(a); ok {
		value.(context.CancelFunc)()
	}
}

func (a *App) NormalizeStartJob(jobType string, files []interface{}, options interface{}) {
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	if _, loaded := normalizeJobs.LoadOrStore(a, cancel); loaded {
		cancel()
		a.emit("normalize-job-finished", map[string]interface{}{
			"jobType": jobType, "scheduled": 0, "rejected": true, "error": "別の処理が実行中です",
		})
		return
	}
	files = rehydrateNormalizeFiles(files)
	options = rehydrateNormalizeOptions(options)
	parsedOptions := parseNormalizeStartOptions(options)
	var jobs []normalize.NormalizeJob
	for _, f := range files {
		if job, ok := normaliseJobFromPayload(f, parsedOptions); ok {
			jobs = append(jobs, job)
		}
	}
	if len(jobs) == 0 {
		normalizeJobs.Delete(a)
		cancel()
		a.emit("normalize-job-finished", map[string]interface{}{"jobType": jobType, "scheduled": 0, "incomingFiles": len(files)})
		return
	}
	go func() {
		defer cancel()
		sem := make(chan struct{}, normalizeParallelism())
		var wg sync.WaitGroup
		emitResult := func(j normalize.NormalizeJob, result interface{}) {
			a.emit("normalize-worker-result", map[string]interface{}{
				"type": normalizeResultEventType(jobType), "id": j.ID, "path": j.FilePath, "result": result,
			})
		}
		for _, job := range jobs {
			// Recheck after acquiring a slot so cancellation cannot start another command.
			acquired := false
			select {
			case sem <- struct{}{}:
				acquired = true
			case <-ctx.Done():
			}
			if ctx.Err() != nil {
				if acquired {
					<-sem
				}
				var result interface{} = normalize.NormalizeResult{Error: "キャンセルしました"}
				if jobType == "analyze" {
					result = normalize.AnalysisResult{Error: "キャンセルしました"}
				}
				emitResult(job, result)
				continue
			}
			wg.Add(1)
			go func(j normalize.NormalizeJob) {
				defer wg.Done()
				defer func() { <-sem }()
				var result interface{}
				switch jobType {
				case "analyze":
					analysis := a.normalizer.AnalyzeLoudnessContext(ctx, j.FilePath)
					if analysis.Success {
						a.saveLoudnessEntry(j.FilePath, analysis.Loudness, analysis.TruePeak)
					}
					result = analysis
				case "normalize":
					result = a.applyNormalizationContext(ctx, j)
				default:
					result = normalize.NormalizeResult{Error: fmt.Sprintf("不明な処理の種類です: %s", jobType)}
				}
				emitResult(j, result)
			}(job)
		}
		wg.Wait()
		finished := map[string]interface{}{"jobType": jobType, "scheduled": len(jobs)}
		if ctx.Err() != nil {
			finished["cancelled"] = true
		}
		normalizeJobs.Delete(a)
		a.emit("normalize-job-finished", finished)
	}()
}

func (a *App) applyNormalizationContext(ctx context.Context, job normalize.NormalizeJob) normalize.NormalizeResult {
	outputPath := job.FilePath
	if job.Output.Mode != "overwrite" {
		ext := strings.ToLower(filepath.Ext(job.FilePath))
		outputExt := ext
		if ext == ".mp4" || ext == ".m4a" {
			outputExt = ".flac"
		}
		relativeDir := ""
		if job.BasePath != "" {
			if rel, err := filepath.Rel(job.BasePath, job.FilePath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				relativeDir = filepath.Dir(rel)
			}
		}
		outputPath = filepath.Join(job.Output.Path, relativeDir, strings.TrimSuffix(filepath.Base(job.FilePath), ext)+outputExt)
	}
	releasePaths, err := reserveMetadataPaths(job.FilePath, outputPath)
	if err != nil {
		return normalize.NormalizeResult{Error: err.Error()}
	}
	defer releasePaths()
	a.loudnessMu.Lock()
	existing := loadLoudnessMap()
	var loudness, peak float64
	var hasPeak, found bool
	for _, key := range loudnessPathCandidates(job.FilePath) {
		loudness, peak, hasPeak, found = extractLoudnessEntry(existing[key])
		if found {
			break
		}
	}
	a.loudnessMu.Unlock()
	result := a.normalizer.ApplyNormalizationContext(ctx, job)
	if !result.Success || !found {
		return result
	}
	a.loudnessMu.Lock()
	defer a.loudnessMu.Unlock()
	updated, loadErr := loadLoudnessMapChecked()
	if loadErr != nil {
		fmt.Printf("[Normalize] Failed to load loudness map for %s: %v\n", result.OutputPath, loadErr)
		return result
	}
	var entry interface{} = loudness + job.Gain
	if hasPeak {
		entry = map[string]interface{}{"loudness": loudness + job.Gain, "truePeak": peak + job.Gain}
	}
	for _, key := range loudnessPathCandidates(result.OutputPath) {
		updated[key] = entry
	}
	if err := store.Instance.Save("loudness", updated); err != nil {
		fmt.Printf("[Normalize] Failed to save loudness for %s: %v\n", result.OutputPath, err)
	}
	return result
}

// extractLoudnessEntry parses a stored value which may be either a plain float64
// (legacy format) or a map {"loudness": float64, "truePeak": float64} (current format).
func extractLoudnessEntry(value interface{}) (loudness float64, truePeak float64, hasTruePeak bool, ok bool) {
	switch v := value.(type) {
	case float64:
		return v, 0, false, true
	case map[string]interface{}:
		l, lOk := v["loudness"].(float64)
		if !lOk {
			return 0, 0, false, false
		}
		tp, tpOk := v["truePeak"].(float64)
		return l, tp, tpOk, true
	}
	return 0, 0, false, false
}

// GetLoudnessValue returns the saved loudness for a song as a plain number.
// Kept as number for backward compatibility with the playback pipeline.
func (a *App) GetLoudnessValue(path string) (interface{}, error) {
	loudnessMap := loadLoudnessMap()
	for _, key := range loudnessPathCandidates(path) {
		if value, ok := loudnessMap[key]; ok {
			loudness, _, _, valid := extractLoudnessEntry(value)
			if valid {
				return loudness, nil
			}
		}
	}
	return nil, nil
}

// GetAllLoudnessData returns all stored loudness data.
// Each value is a map {"loudness": float64, "truePeak": float64} when available,
// or a plain float64 for legacy entries that have no truePeak stored yet.
func (a *App) GetAllLoudnessData() (map[string]interface{}, error) {
	return loadLoudnessMap(), nil
}

func (a *App) GetLibraryForNormalize() ([]interface{}, error) {
	songs, _ := store.Instance.LoadSlice("library")
	return songs, nil
}

func (a *App) SelectFilesForNormalize() ([]string, error) {
	paths, err := a.dialogs.OpenMultipleFilesDialog(a.ctx, DialogOptions{
		Title: "音声ファイルを選択",
		Filters: []FileFilter{
			{DisplayName: "Audio Files (*.mp3;*.flac;*.wav;*.m4a;*.ogg)", Pattern: "*.mp3;*.flac;*.wav;*.m4a;*.ogg"},
		},
	})
	if err != nil {
		return []string{}, err
	}
	return paths, nil
}

func (a *App) SelectNormalizeOutputFolder() (string, error) {
	path, err := a.dialogs.OpenDirectoryDialog(a.ctx, DialogOptions{
		Title: "出力先フォルダを選択",
	})
	if err != nil {
		return "", err
	}
	return path, nil
}

func (a *App) SelectFolderForNormalize() ([]string, error) {
	root, err := a.dialogs.OpenDirectoryDialog(a.ctx, DialogOptions{
		Title: "フォルダを選択",
	})
	if err != nil {
		return []string{}, err
	}
	if root == "" {
		return []string{}, nil
	}

	supported := map[string]bool{
		".mp3":  true,
		".flac": true,
		".wav":  true,
		".m4a":  true,
		".ogg":  true,
	}

	var files []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if d != nil && d.IsDir() {
				fmt.Printf("[Normalize] Skipping directory %s: %v\n", path, walkErr)
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}

		if supported[strings.ToLower(filepath.Ext(name))] {
			files = append(files, path)
		}
		return nil
	})

	sort.Strings(files)
	return files, nil
}

func loadLoudnessMap() map[string]interface{} {
	m, _ := store.Instance.LoadMap("loudness")
	return m
}

// loadLoudnessMapChecked is for read-modify-write paths: on a load error
// the map is nil, and writing into it panics while saving it back would
// erase every other entry. Callers must skip the save on error.
func loadLoudnessMapChecked() (map[string]interface{}, error) {
	return store.Instance.LoadMap("loudness")
}

func hasNumericLoudnessValue(value interface{}) bool {
	switch value.(type) {
	case float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	}
	// Accept the current map format {"loudness": float64, ...}
	if m, ok := value.(map[string]interface{}); ok {
		_, lOk := m["loudness"].(float64)
		return lOk
	}
	return false
}

func loudnessPathCandidates(path string) []string {
	return pathutil.CandidateForms(path)
}

func hasStoredNumericLoudness(existing map[string]interface{}, path string) bool {
	for _, key := range loudnessPathCandidates(path) {
		if hasNumericLoudnessValue(existing[key]) {
			return true
		}
	}
	return false
}

func filterPendingLoudnessPaths(paths []string, existing map[string]interface{}) []string {
	if len(paths) == 0 {
		return nil
	}

	pending := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		path := strings.TrimSpace(p)
		if path == "" {
			continue
		}
		if _, duplicated := seen[path]; duplicated {
			continue
		}
		seen[path] = struct{}{}
		if hasStoredNumericLoudness(existing, path) {
			continue
		}
		pending = append(pending, path)
	}
	return pending
}

func (a *App) queueLoudnessAnalysis(paths []string) {
	if a == nil || a.normalizer == nil {
		return
	}

	existing := loadLoudnessMap()
	pending := filterPendingLoudnessPaths(paths, existing)
	if len(pending) == 0 {
		return
	}

	go func(targets []string) {
		sem := make(chan struct{}, normalizeParallelism())
		var wg sync.WaitGroup

		for _, path := range targets {
			filePath := path

			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()

				result := a.normalizer.AnalyzeLoudness(filePath)
				if result.Success {
					a.saveLoudnessEntry(filePath, result.Loudness, result.TruePeak)
				}

				if a.ctx != nil {
					a.emit("loudness-analysis-result", map[string]interface{}{
						"success":  result.Success,
						"loudness": result.Loudness,
						"truePeak": result.TruePeak,
						"error":    result.Error,
						"filePath": filePath,
					})
				}
			}()
		}

		wg.Wait()
	}(pending)
}

func (a *App) saveLoudnessEntry(path string, loudness float64, truePeak float64) {
	candidates := loudnessPathCandidates(path)
	if len(candidates) == 0 {
		return
	}

	a.loudnessMu.Lock()
	defer a.loudnessMu.Unlock()

	loudnessMap, loadErr := loadLoudnessMapChecked()
	if loadErr != nil {
		fmt.Printf("[Normalize] Failed to load loudness map for %s: %v\n", path, loadErr)
		return
	}
	entry := map[string]interface{}{"loudness": loudness, "truePeak": truePeak}
	for _, key := range candidates {
		loudnessMap[key] = entry
	}
	if err := store.Instance.Save("loudness", loudnessMap); err != nil {
		fmt.Printf("[Normalize] Failed to save loudness for %s: %v\n", path, err)
	}
}
