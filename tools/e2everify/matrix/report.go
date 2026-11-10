package matrix

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// WriteMarkdown writes the Japanese human report: summary, assertions, failing
// and unavailable operations, and uncalled operations grouped by path prefix.
func WriteMarkdown(w io.Writer, r Report) error {
	var b strings.Builder
	b.WriteString("# 実プロセス検証レポート（生成物）\n\n")
	fmt.Fprintf(&b, "実行モード: %s", r.Run.Mode)
	if r.Run.Mode == ModeCopy {
		b.WriteString("（実データの複製。元のフォルダには書かない）")
	}
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "- 開始: %s\n", r.Run.StartedAt.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "- 終了: %s\n", r.Run.FinishedAt.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "- バイナリ: `%s`\n", r.Run.Binary)
	fmt.Fprintf(&b, "- データフォルダ: `%s`（保持: %s）\n", r.Run.DataDir, yesNo(r.Run.DataDirKept))
	fmt.Fprintf(&b, "- プロセス終了: %s / ソケットファイル削除: %s\n", r.Run.ProcessExit, yesNo(r.Run.SocketRemoved))
	fmt.Fprintf(&b, "- 起動時間（IPC 応答まで）: %.1f s\n\n", float64(r.Run.StartMs)/1000)

	s := r.Summary
	b.WriteString("## 概要\n\n")
	b.WriteString("| 分類 | 件数 |\n|---|---|\n")
	fmt.Fprintf(&b, "| 合計（registry の operation） | %d |\n", s.Total)
	fmt.Fprintf(&b, "| pass（期待どおり・schema 適合） | %d |\n", s.Pass)
	fmt.Fprintf(&b, "| fail | %d |\n", s.Fail)
	fmt.Fprintf(&b, "| unavailable（capability_unavailable） | %d |\n", s.Unavailable)
	fmt.Fprintf(&b, "| waived（lan-only・IPC 不可） | %d |\n", s.Waived)
	fmt.Fprintf(&b, "| uncalled（呼べていない） | %d |\n\n", s.Uncalled)

	b.WriteString("## シナリオの主張\n\n")
	if len(r.Assertions) == 0 {
		b.WriteString("（なし）\n\n")
	} else {
		b.WriteString("| 名前 | 結果 | 内容 |\n|---|---|---|\n")
		for _, a := range r.Assertions {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", a.Name, passText(a.Pass), escape(a.Message))
		}
		b.WriteString("\n")
	}

	b.WriteString("## fail の operation\n\n")
	writeTable(&b, r.Operations, Fail, func(op OperationResult) string {
		call := firstCall(op, Fail)
		return fmt.Sprintf("| %s | %s %s | %s | %d | %s | %s |\n", op.ID, op.Method, op.Path, transportOrDash(call.Transport), call.Status, codeOrDash(call.ErrorCode), escape(firstProblem(op, call)))
	}, "| operationId | 呼び出し | transport | status | error code | 最初の問題 |\n|---|---|---|---|---|---|\n")

	b.WriteString("## unavailable の operation\n\n")
	writeTable(&b, r.Operations, Unavailable, func(op OperationResult) string {
		call := firstCall(op, Unavailable)
		return fmt.Sprintf("| %s | %s %s | %d | %s |\n", op.ID, op.Method, op.Path, call.Status, codeOrDash(call.ErrorCode))
	}, "| operationId | 呼び出し | status | error code |\n|---|---|---|---|\n")

	b.WriteString("## uncalled の operation（パス接頭辞ごと）\n\n")
	groups := map[string][]OperationResult{}
	var keys []string
	for _, op := range r.Operations {
		if op.Classification != Uncalled {
			continue
		}
		k := prefixOf(op.Path)
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], op)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		b.WriteString("（なし）\n\n")
	}
	for _, k := range keys {
		fmt.Fprintf(&b, "### %s（%d 件）\n\n", k, len(groups[k]))
		for _, op := range groups[k] {
			note := op.Note
			if note == "" {
				note = "（理由の記録なし）"
			}
			fmt.Fprintf(&b, "- `%s` %s %s: %s\n", op.ID, op.Method, op.Path, escape(note))
		}
		b.WriteString("\n")
	}

	b.WriteString("## waived の operation\n\n")
	found := false
	for _, op := range r.Operations {
		if op.Classification == Waived {
			found = true
			fmt.Fprintf(&b, "- `%s` %s %s: %s\n", op.ID, op.Method, op.Path, escape(op.WaiverReason))
		}
	}
	if !found {
		b.WriteString("（なし）\n")
	}
	writeLegacySection(&b, r)
	_, err := io.WriteString(w, b.String())
	return err
}

func writeTable(b *strings.Builder, ops []OperationResult, class string, row func(OperationResult) string, header string) {
	var rows []string
	for _, op := range SortedOperations(ops) {
		if op.Classification == class {
			rows = append(rows, row(op))
		}
	}
	if len(rows) == 0 {
		b.WriteString("（なし）\n\n")
		return
	}
	b.WriteString(header)
	for _, r := range rows {
		b.WriteString(r)
	}
	b.WriteString("\n")
}

func firstCall(op OperationResult, outcome string) Call {
	for _, c := range op.Calls {
		if c.Outcome == outcome {
			return c
		}
	}
	if len(op.Calls) > 0 {
		return op.Calls[0]
	}
	return Call{}
}

// transportOrDash names the transport of a call, or "-" for a call recorded before transports were tracked.
func transportOrDash(t string) string {
	if t == "" {
		return "-"
	}
	return t
}

func firstProblem(op OperationResult, call Call) string {
	for _, c := range op.Calls {
		if c.SchemaError != "" {
			return "schema: " + c.SchemaError
		}
	}
	if call.ErrorMessage != "" {
		return "product: " + call.ErrorMessage
	}
	return call.Message
}

func prefixOf(path string) string {
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(segs) >= 2 && segs[0] == "v1" {
		return "/v1/" + segs[1]
	}
	return path
}

func passText(ok bool) string {
	if ok {
		return "合格"
	}
	return "不合格"
}

func yesNo(ok bool) string {
	if ok {
		return "はい"
	}
	return "いいえ"
}

func codeOrDash(code string) string {
	if code == "" {
		return "-"
	}
	return code
}

func escape(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.ReplaceAll(s, "\n", " ")
}

// writeLegacySection writes 「旧機能との突き合わせ」: counts, then the features that
// are broken, unavailable, unverified (by source), unknown-target, and deleted.
func writeLegacySection(b *strings.Builder, r Report) {
	b.WriteString("\n## 旧機能との突き合わせ\n\n")
	if len(r.LegacyFeatures) == 0 {
		b.WriteString("（台帳なし：`--ledger \"\"` で無効化された）\n")
		return
	}
	s := r.LegacySummary
	b.WriteString("| 状態 | 件数 |\n|---|---|\n")
	fmt.Fprintf(b, "| 合計（台帳の行） | %d |\n", s.Total)
	fmt.Fprintf(b, "| verified（全ての目標が pass） | %d |\n", s.Verified)
	fmt.Fprintf(b, "| broken（目標に fail がある） | %d |\n", s.Broken)
	fmt.Fprintf(b, "| unavailable（目標が capability_unavailable） | %d |\n", s.Unavailable)
	fmt.Fprintf(b, "| unverified（目標が未呼び出しまたは waived） | %d |\n", s.Unverified)
	fmt.Fprintf(b, "| unknown-target（台帳の目標が registry にない） | %d |\n", s.UnknownTarget)
	fmt.Fprintf(b, "| not-applicable（operation 以外の disposition） | %d |\n\n", s.NotApplicable)
	b.WriteString("disposition 別: ")
	disp := make([]string, 0, len(s.ByDisposition))
	for d := range s.ByDisposition {
		disp = append(disp, d)
	}
	sort.Strings(disp)
	for i, d := range disp {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(b, "%s %d", d, s.ByDisposition[d])
	}
	b.WriteString("\n\n")

	writeFeatureTable(b, "### broken（旧機能の目標が fail）", r.LegacyFeatures, FeatureBroken)
	writeFeatureTable(b, "### unavailable（目標が GUI 専用などで headless では評価不能）", r.LegacyFeatures, FeatureUnavailable)
	writeFeatureGroups(b, "### unverified（目標が未呼び出しまたは waived・source 別）", r.LegacyFeatures, FeatureUnverified)
	writeFeatureTable(b, "### unknown-target（台帳の目標が registry に存在しない）", r.LegacyFeatures, FeatureUnknownTarget)

	b.WriteString("### deleted（意図的に削除された旧機能）\n\n")
	var deleted []LegacyFeature
	for _, f := range r.LegacyFeatures {
		if f.Disposition == "deleted" {
			deleted = append(deleted, f)
		}
	}
	if len(deleted) == 0 {
		b.WriteString("（なし）\n\n")
		return
	}
	b.WriteString("| 旧名 | 参照 | 理由 |\n|---|---|---|\n")
	for _, f := range deleted {
		fmt.Fprintf(b, "| %s | %s | %s |\n", escape(f.LegacyName), escape(f.LegacyRef), escape(f.Reason))
	}
	b.WriteString("\n")
}

func writeFeatureTable(b *strings.Builder, heading string, features []LegacyFeature, status string) {
	b.WriteString(heading + "\n\n")
	var rows []LegacyFeature
	for _, f := range features {
		if f.Status == status {
			rows = append(rows, f)
		}
	}
	if len(rows) == 0 {
		b.WriteString("（なし）\n\n")
		return
	}
	b.WriteString("| 旧名 | source | 参照 | 目標 | 未知の目標 |\n|---|---|---|---|---|\n")
	for _, f := range rows {
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n", escape(f.LegacyName), f.Source, escape(f.LegacyRef), escape(strings.Join(f.Targets, ", ")), escape(strings.Join(f.UnknownTargets, ", ")))
	}
	b.WriteString("\n")
}

func writeFeatureGroups(b *strings.Builder, heading string, features []LegacyFeature, status string) {
	b.WriteString(heading + "\n\n")
	groups := map[string][]LegacyFeature{}
	var sources []string
	for _, f := range features {
		if f.Status != status {
			continue
		}
		if _, ok := groups[f.Source]; !ok {
			sources = append(sources, f.Source)
		}
		groups[f.Source] = append(groups[f.Source], f)
	}
	if len(sources) == 0 {
		b.WriteString("（なし）\n\n")
		return
	}
	sort.Strings(sources)
	for _, src := range sources {
		fmt.Fprintf(b, "#### %s（%d 件）\n\n", src, len(groups[src]))
		for _, f := range groups[src] {
			fmt.Fprintf(b, "- %s（%s）→ %s\n", escape(f.LegacyName), escape(f.LegacyRef), escape(strings.Join(f.Targets, ", ")))
		}
		b.WriteString("\n")
	}
}
