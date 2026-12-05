# codeveloce：エージェント応答の再検証・最適化（2026-11-10）

## 判断

実際のLSP結果をAIエージェントに返す際、**必要な正確性は変えず、モデルに再度読ませるコードの重複と適用済み編集の冗長な再掲を削減**した。20ツールは維持している。LSPの意味解析・シンボルID管理・独自検索エンジンへの変更は加えていない。

## 再現可能な直接MCP比較

### 1. 同じ関数本体の重複

独立した小型Go fixtureで、同じ`many()`から`shared()`を12回呼び出し、goplsの`find_references(relation_view=source, source_limit=20)`を実行。参照13件（定義を含む）はどちらでも一致。

| 条件 | 応答バイト数 | 関数`many`の本文 | 参照位置 |
| --- | ---: | ---: | ---: |
| 改修前 | 4,071 | 12回重複 | 13件すべて |
| 改修後 | **1,706** | **1回**（残り11件は同じ宣言範囲への案内） | 13件すべて |

送信文字列のバイト量は**58.1%減**。同じファイルパスとLSP定義範囲が一致した場合のみ、**ひとつのMCP応答内だけ**で表示を重複排除する。新規の永続状態や独自シンボルIDを追加していない。通常の`text`形式のJSON構造は変更しない。

再現：`.scratch/eval_readable_dedupe_20261110.py`、`.scratch/readable-dedupe-benchmark-20261110/metrics.json`

### 2. リネーム実行結果の冗長な再掲

同じ`git archive HEAD`から作成した、隔離した3つのGoリポジトリで、goplsによる`tools.New → tools.NewEngine`を実際に適用。13ファイル・51編集。すべて同一ファイル群・同一編集件数で`git diff --check`合格。

| MCP応答モード | 適用結果のサイズ | 内容 |
| --- | ---: | --- |
| 以前の`readable`（今回の明示`full`と同等） | 5,793 B | 全ファイル・全編集範囲 |
| **新しい`readable`既定** | **891 B** | 変更ファイル名、編集件数、適用結果 |
| `readable + result_detail=full` | 5,793 B | 従来の完全な編集一覧 |
| `text`互換モード（未指定） | 5,793 B | 従来の完全な編集一覧 |

**既定の応答を84.6%削減**。`preview_rename`は従来どおり閲覧可能で、`rename_symbol(apply=true)`後に同じ編集一覧を再掲する必要がない。明示`result_detail=full`なら従来どおり。

再現：`.scratch/eval_rename_response_compact_20261110.py`、`.scratch/rename-response-compact-eval-20261110/summary.json`

## Codexによる実開発A/B（同一タスク・独立コピー）

課題：`internal/tools/engine.go`の`tools.New`を`tools.NewEngine`に安全に変更。他パッケージの同名`New`を維持し、テスト期待値を直す。Codexにはどのツールの使用も強制しない。通常のCLI`gopls`と`rg`はLSPなし側でも自由に利用できる。

| 比較 | 単独Codex | Codex＋MCP（新版） |
| --- | ---: | ---: |
| 作業時間 | 161.78 秒 | **82.43 秒** |
| 総入力トークン（キャッシュ含む） | 758,655 | 537,681 |
| 非キャッシュ入力トークン | 45,567 | **25,297** |
| 出力トークン | 4,965 | 2,565 |
| 独立`go test ./...` | 合格 | 合格 |
| 独立`go vet ./...` | 合格 | 合格 |
| 独立gofmt/差分検査 | 合格 | 合格 |

MCP側で`search_symbols`→`preview_rename`→`rename_symbol(apply=true)`の3操作を実際に使った。適用結果は**891 B**でモデルに返り、途中のテスト失敗から必要な文字列ベースの期待値だけを修正。変更したGoファイル群は両条件で同一の13ファイル。

ただし、1比較で得られた49.0%の短縮は、モデルの選択・通常CLIの実行方法・キャッシュ・生成のゆらぎも含む。**84.6%の直接応答削減が49.0%の時間短縮すべての原因だとは主張できない。** 以前の同種2試行はそれぞれ22.3%と13.8%の時間短縮で、速度効果が一定ではない。

再現：`.scratch/agent_go_rename_compact_ab_20261110.py`、`.scratch/agent-go-rename-compact-ab-20261110/independent-grade.json`

## 汎用機能開発タスクとの比較

FastAPIの`GET /api/v1/items/summary`追加では、CodexはLSP MCPを呼ばず、既存の`rg`やファイル読み取りだけを使った。

| 比較 | 単独Codex | MCP接続時 |
| --- | ---: | ---: |
| 調査＋実装 | 93.92 秒 | 114.39 秒 |
| MCP呼び出し | 0 | 0 |
| 独立受け入れ6項目 | 全合格 | 全合格 |
| Ruff | 合格 | 合格 |

この結果は**あらゆる機能追加にLSPを使わせることが正解ではない**ことを示す。通常のコード調査だけで十分な場合もあり、LSP利用回数を強制しない方針は維持する。MCP接続側の遅さは、ツール登録コスト・検索手順・モデル変動の影響を分離できていないため、断定的な原因は示さない。

再現：`.scratch/agent_feature_source_ab_20261110.py`、`.scratch/agent-feature-source-graded-20261110.json`

## 技術・互換性

- `rename_symbol`に`result_detail=summary|full`を公開し、`readable`の`apply=true`では明示指定がない限り`summary`。`text`と`both`は後方互換性のため従来の全編集一覧が既定。`full`は明示上書き可能。
- `renderAgentSourceResponse`が、同一応答内で同一LSP宣言範囲の本文を1回だけ表示し、各参照位置は保持する。本文省略の説明を短縮。
- `AGENTS.md`、`CLAUDE.md`、READMEで、既知のファイルには直接アクセスすること、適用済み編集を重複閲覧しないことを明記。
- 重複排除・スキーマの単体テストを追加。Go実LSPを用いた既存の参照・位置・ソーステスト、リネーム編集テストも継続。
- 独自の`symbol_id`レジストリは今回変更していない。今回の成果はLSP結果の提示・応答量の削減であり、レジストリ削除の効果を主張しない。

## 最終検証と反映結果

- `go test ./...`：合格
- `go test -race ./internal/tools ./internal/mcpserver`：合格
- `go vet ./...`：合格
- `git diff --check`：合格
- mise実行ファイル`/home/tamutamu/.local/share/mise/installs/go/1.26.4/bin/codeveloce-mcp`に反映済み。更新前バイナリは同じ場所に`codeveloce-mcp.backup-20261110-pre-agent-response`として保管。
- **インストール済み実行ファイル**を使って、独立した3つのGoリポジトリで13ファイル51編集のリネーム結果を再確認。既定`readable`応答891 B、明示`full`と互換`text`は各5,793 B。適用対象のファイル・編集件数は一致。
- **インストール済み実行ファイル**で、同一関数12回参照の合計13参照をすべて返し、関数本体の重複を12回から1回に削減したことを再確認（4,071→1,706 B）。
- インストール後の検証記録：`.scratch/rename-response-installed-eval-20261110/summary.json`、`.scratch/readable-dedupe-installed-20261110/metrics.json`。

既存の作業ツリーにあった未コミットの変更は保持した。今回の修正を含め、未指示のコミット・pushは行っていない。既存のMCPクライアント接続には、新しい実行ファイルを利用するための再接続が必要。
