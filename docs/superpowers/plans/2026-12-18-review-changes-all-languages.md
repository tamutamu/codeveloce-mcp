# review_changes 全言語化 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** `review_changes` を Go・TypeScript・Python で同じ形式・同じコードで動かす。

**Architecture:** 宣言は LSP の documentSymbol と `git diff -U0` の行範囲で特定。削除宣言の参照は HEAD 内容を overlay した同じサーバーに生リクエスト。エラーは `CheckErrors` を流用。HEAD 用の別エンジンは削除。

**Tech Stack:** Go 1.26, gopls / typescript-language-server / pyright（実 LSP テストは `CODEVELOCE_REAL_LSP=1`）

**Spec:** `docs/superpowers/specs/2026-12-18-review-changes-all-languages-design.md`

## Global Constraints

- `serverInstructions` の先頭 198 文字は不変。
- 出力キー `changes`, `findings`, `total`, `preexisting_errors`, `meta` は不変（公開 API）。
- チェックアウトを書き換えない。シェル実行しない（git 読み取りのみ）。
- 上限: 変更ファイル 40（`baselineMaxChanged`）、宣言 24。

## Review Focus

- 削除済みファイル（HEAD にのみ存在）: overlay 後にサーバーへ didClose し、他ツールが幽霊ファイルを見ない → `Store.Close` の単体テスト。
- 関数内部のローカル変数: 宣言として拾わない → `TestReviewChangedSymbols`。
- 改行コード CRLF: 行の照合で失敗しない → `matchLine` は既存の CRLF 正規化を維持。
- 言語サーバー未設定の言語だけが変更された: エラーにせず空結果 + 警告。
- 同名の別宣言（他パッケージの `Price`）: 混入しない → 既存 Go テストと TS テストで確認。

---

### Task 1: 変更行と宣言の対応（純粋関数）

**Files:** Create `internal/tools/review_symbols.go`, Test `internal/tools/review_symbols_test.go`

**Interfaces — Produces:**
- `type lineRange struct{ start, end int }`（1 始まり・両端含む。削除のみの hunk は `end = start-1` を `start..start` として扱う）
- `parseDiffHunks(diff []byte) (old, cur map[string][]lineRange)`（`git diff -U0 --relative HEAD` の出力。パスは `+++ b/`・`--- a/` から）
- `type reviewSymbol struct{ key, name, path string; line, column, endLine int; kind int }`（key = コンテナ名 + "." + 名前）
- `flattenReviewSymbols(path string, syms []core.Symbol) []reviewSymbol`：トップレベルと、Class/Interface/Struct/Enum/Module/Namespace の子のみ。Function/Method の子は除外。
- `touchedSymbols(syms []reviewSymbol, ranges []lineRange) []reviewSymbol`：各 range に重なる最も内側の宣言（重複排除、順序はパス・行順）。

- [ ] テスト `TestParseDiffHunks`（追加・削除・変更 hunk、2 ファイル）、`TestTouchedSymbols`（メソッド変更はクラスでなくメソッドを返す・関数内部ローカルは無視・import 行変更は空）を書き、失敗を確認。
- [ ] 実装、`go test ./internal/tools -run 'TestParseDiffHunks|TestTouchedSymbols'` PASS。

### Task 2: `Store.Close`

**Files:** Modify `internal/document/store.go`; Test `internal/document/store_test.go`

- [ ] `func (s *Store) Close(n Notifier, path string) error`：開いていれば didClose を送りエントリを削除。テストは fake Notifier で didClose 1 回とエントリ消去を確認。

### Task 3: ReviewChanges を書き換え

**Files:** Modify `internal/tools/review.go`, `internal/tools/review_git.go`（`reviewBase`/`copyReviewHead`/`extractReviewTree` 削除、`reviewStatus` を設定済み言語の拡張子へ）, Test `internal/tools/review_test.go`

**Interfaces — Consumes:** Task 1 の関数、`Store.Close`、`e.CheckErrors`、`e.Relationship`、`e.locationsAt`、`e.warmProjectSymbolCandidates`、`isProjectTestFile`（Python の `test_*.py` と `tests/` 配下を追加）。

流れ:
1. `reviewStatus` → paths（言語未設定のみなら空結果 + 警告）。
2. `CheckErrors(ctx, {})` → `new_error`（依存ファイル、または `errors_before[path]==0` の変更ファイル）/ `current_error`、`preexisting_errors`、確認済みファイル集合。
3. 現行宣言: 各 path の documentSymbol → `touchedSymbols(cur ranges)`（未追跡は全宣言）。
4. 削除宣言: TS などは overlay 前に名前で warm。`OverlayMu.Lock` → 変更ファイルへ HEAD 内容を `Overlay`（HEAD に無ければスキップ）→ documentSymbol → 現行にキーが無く old range に重なるもの → `locationsAt` で references（Interface 類は implementation も）→ defer で変更ファイルを `Sync`、ディスクに無いものは `Close`。
5. 現行宣言の references / implementation は `Relationship`（lock 外）。
6. 位置の写像・`use`/`implementation`/`test` 分類・重複排除は既存ロジック（HEAD 行は `git show` の内容から）。

- [ ] `TestReviewDeclarations`・`TestReviewTreeRejectsUnsafeEntries` を削除し、`TestRealReviewChanges`（Go）を維持。
- [ ] `TestRealReviewChangesTypeScript`、`TestRealReviewChangesPython` を追加（Go と同じシナリオ: 本体変更→利用とテスト、シグネチャ変更→新エラー、改名→旧利用、他モジュールの同名関数は出ない、チェックアウト不変）。
- [ ] 実装、`CODEVELOCE_REAL_LSP=1 go test ./internal/tools -run 'TestRealReviewChanges' -count=1 -v` PASS。

### Task 4: 公開面とドキュメント

**Files:** `internal/mcpserver/server.go`（説明 "Review your diff vs HEAD for missed uses, implementations and tests (Go, TypeScript, Python)."、`serverInstructions` の "Review Go edits" → "Review edits"、ラベル）、`readable_assist.go`（見出しから Go を外す、"No changed source files."）、`cmd/codeveloce-mcp/guidance.go`、`AGENTS.md`、`README.md`、`docs/usage.md`、`CLAUDE.md`、`CHANGELOG.md`。

- [ ] `go test ./... && go test -race ./... && go vet ./... && gofmt -l .` が通る。コミット。
