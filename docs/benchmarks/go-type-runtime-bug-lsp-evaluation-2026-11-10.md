# Goの型エラー・動作不具合とLSPの活用評価（2026-11-10）

## 結論

CodexがGoの型エラーと動作上の不具合の修正にLSPを**実際に利用する**ことを確認した。MCPツールの説明とエージェントのデバッグ手順を改善し、`get_diagnostics`と`inspect_symbol`を問題に応じて選択した。ただし、利用の安定性および全体速度の優位性は立証できていない。LSPが役立つ状況と、単純な修正で追加照会が過剰になる状況は分けて判断する。

## 変更内容

- `internal/mcpserver/server.go`：Go型エラーには `get_diagnostics(path,relation_view=source)`、型の推論には `get_hover(include_source=true)`、動作上の不具合には `inspect_symbol(view=edit)` や正確な参照／呼び出し検索という使用目的を明確にした。言語サーバーの機能を直接公開する薄いMCP構成を維持した。20ツールは維持。
- `internal/tools/hover.go`：`get_hover(include_source=true)`で、型の推論とクエリ位置を囲む最新の関数・クラス本体を1回のMCP要求で返すようにした。デフォルトは従来どおり型情報のみ。
- `internal/mcpserver/readable_hover.go`：取得した本文をコードブロックで読みやすく表示。宣言範囲・`source_truncated`・`source_unavailable`も表示。
- `AGENTS.md`、`CLAUDE.md`、`.agents/skills/diagnosing-bugs/SKILL.md`、`docs/general-development.md`：実際のGoデバッグの操作例、型と動作の切り分け、既知のコードを不要にgrepしないこと、テストが正しさの判定基準であることを追記。スキルの利用判断表は文書の冒頭へ置いた。

## 言語サーバーを使った実テスト

`internal/tools/go_bugfix_evidence_real_test.go` を追加。

1. `time.Duration`を`int`として返すGo関数を用意し、`go test`でコンパイル失敗を確認。
2. 実際のgoplsで`get_diagnostics(relation_view=source)`を実行。型不一致の診断と、実装本体を同時に取得できることを確認。
3. `get_hover(include_source=true)`で、対象式の推論型と現在の関数本体を同時に取得できることを確認。
4. 型エラーを直すと、今度は`map[string]any`の`applied`値が文字列のため、期待値`bool`の振る舞いテストが失敗することを確認。
5. `inspect_symbol(view=source)`で誤った実装を取得し、`find_references(relation_view=source)`で実際のテスト側の参照を取得した。
6. 動作上の誤りを修正して`go test`が成功すること、古い型エラーが残らないことを確認。

追加テストは合格。Pyrightのホバー統合テストも合格。TypeScriptの実MCPでも`get_hover(include_source=true)`で推論型＋宣言本体の同時取得を確認した。

## Codexによる開発作業A/B

同一のGoソースに「型エラー」と「コンパイルは通るが`applied`値が間違っている不具合」を注入し、Codexに両方修正させた。A/Bの結果はいずれも独立したGo全テスト・vet・差分・gofmt検査に合格。

| 条件 | Codex単独 | Codex＋MCP | LSPの選択 |
| --- | ---: | ---: | --- |
| デバッグ手順へのLSP説明追加後（初回） | 79.12秒 | 75.27秒 | `get_diagnostics`と`inspect_symbol`を利用 |
| 短縮版の説明による試行 | 80.09秒 | 70.05秒 | LSPを呼ばず、テストと通常の検索で修正 |
| **両条件に同一の詳細ガイドを与えた比較** | **80.40秒** | **107.36秒** | `get_diagnostics`と`inspect_symbol`を利用 |

速度に大きな変動がある。最後の条件は、MCP側がLSP自体に時間を取られたのではなく、追加のテスト実行・検索・試行を行った。2回のLSP呼び出しは数百ミリ秒と数ミリ秒だった。したがって「LSP呼び出しが遅い」と断定する根拠にはならないが、**LSPを実際に呼んだことだけでは作業全体の高速化を保証しない**。

短縮版ガイドの試行ではMCP側がLSPを呼ばなかったため、速度差をLSPのおかげとすることもできない。

最終的な改修では、失敗の再実行・広範囲検索の無駄を避ける指針を明記した。これらの指針の速度改善効果そのものは、今回のA/Bで分離して立証していない。

再現ログ：
- `.scratch/agent-debug-guidance-ab-20261110`
- `.scratch/agent-debug-guidance-compact-ab-20261110`
- `.scratch/agent-debug-guidance-controlled-ab-20261110`
- `.scratch/grade_debug_guidance_ab_20261110.py`
- `internal/tools/go_bugfix_evidence_real_test.go`
- `.scratch/eval_installed_hover_with_source_20261110.py`

## 品質と反映

- `go test ./...` — 合格
- `go test -race ./internal/tools ./internal/mcpserver` — 合格
- `go vet ./...` — 合格
- `git diff --check` — 合格
- mise実行バイナリを更新。更新前の実行ファイルを`simple-lsp-mcp.backup-20261110-pre-go-bugfix-guidance`としてバックアップ。
- **インストール済みの実行ファイル**に対してTypeScriptの実LSPで、エラー・構造・推論型＋宣言本体・修正後の診断更新まで再確認して合格。
- 既存変更を破棄せず、コミット・pushはしていない。起動済みのMCPプロセスには再接続が必要。

## 判断

一般的な開発でLSPを使うための説明と機能を強化し、Goの型エラーと動作不具合という具体的な利用例で実証できた。一方、**Codexが毎回LSPを選ぶこと、LSP利用が毎回速いことは未実証**であり、ソフトウェア開発全般に対する平均的な効果を推定してはならない。
