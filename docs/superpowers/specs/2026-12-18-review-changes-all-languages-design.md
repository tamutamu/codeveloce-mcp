# review_changes を全言語へ（設計）

2026-12-18 · 承認: ユーザー（「推奨で全て進めて」）

## 目的

エージェントが自分の変更の直し漏れ（未追従の利用箇所・関係テスト・新しい型エラー）を、テスト実行前に 1 回の呼び出しで見つけられるようにする。テスト失敗 → 調査 → 再修正の手戻り（日常ログで 1,224 秒 / 17.7M tokens）を減らす。現状は Go 限定。

- 目標: Go・TypeScript・Python で同じ結果形式。Go の既存挙動（`TestRealReviewChanges`）を維持。
- 非目標: テスト実行、自動修正、シェル実行（ユーザー判断で不採用）。
- アンチゴール: 同名の別シンボルの混入、未確認を完了と表示すること。

## 方式（採用: B）

- A. HEAD を取り出し言語サーバーを 2 つ起動（現行 Go 方式の拡張）: node_modules/.venv が git にないため依存が解決できず、メモリも倍。不採用。
- **B. 同じ言語サーバーに変更前の内容を一時的に見せる**（`check_errors` の baseline と同じ仕組み）: サーバー 1 つ、全言語同一コード。採用。
- C. 言語ごとの構文解析器: 依存と保守が増える。不採用。

## 設計

1. 変更ファイル: `git diff`（staged / unstaged）と未追跡のうち、設定済み言語のファイル。
2. 変更された宣言: 現行ファイルの `textDocument/documentSymbol`（トップレベルとクラス等のメンバー、関数の内部は除く）のうち、`git diff HEAD -U0` の現行側の変更行と重なる最も内側の宣言。未追跡ファイルは全宣言。
3. 削除・改名された宣言: 変更ファイルの HEAD 内容を overlay で見せて documentSymbol を取り、現行に同じキー（コンテナ名 + 名前）がなく、HEAD 側の削除行と重なるもの。参照は overlay 中に生の `textDocument/references`（インターフェース類は `implementation` も）で取得し、変更ファイル内の位置は行内容の一致で現行行へ写す。TypeScript は overlay 前に名前の候補ファイルを開く（既存の warm-up）。
4. 現行宣言の参照・実装: 既存の `Relationship`（warm-up 込み）。
5. エラー: `CheckErrors`（git 起点、依存ファイル込み、既存エラーの区別込み）を流用。依存ファイルの既存エラーは数のみ、変更ファイルで HEAD にもエラーがあったものは `current_error`。
6. 出力形式は現行どおり（`changes`, `findings[kind,path,line,column,reason]`, `total`, `preexisting_errors`, `meta`）。kind に `implementation` を正式に含める。テスト判定は `_test.go`、`*.test|spec.ts(x)`、`test_*.py`/`*_test.py`/`tests/` 配下。
7. HEAD 用の別エンジン（`reviewBase`、`git archive` 展開）と `go/parser` 依存を削除。
8. 公開面: ツール説明と `serverInstructions` の「Review Go edits」を「Review edits」へ（先頭 198 文字は不変）。readable の見出しから "Go" を外す。

## 受入条件

- 既存 `TestRealReviewChanges`（Go）が通る（必要なら `preexisting_errors` の数え方の差のみ調整）。
- TypeScript・Python の実 LSP テスト: 未追従の利用、関係テスト、シグネチャ変更での新エラー、改名後の旧利用、同名の別宣言を含まない、チェックアウトを変更しない。
- `go test ./... -race`、`go vet`、`gofmt` が通る。

## 実装者に任せる点

宣言の重なり判定の細部、上限値（宣言 24・ファイル 40 は現行値を流用）、警告文言。
