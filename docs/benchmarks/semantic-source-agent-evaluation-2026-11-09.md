# codeveloce — LSP情報をAIエージェントが1回で使える形にする評価（2026-11-09）

## 結論

- **同じ実コードの安全なリネームを、Codex + codeveloce MCPが2回連続でCodex単独より短時間で完了。平均18.4%短縮。** いずれも独立したGo全テスト・vet・gofmt・差分検査に合格。
- ツールは削らず fullプロファイルの20個を維持。エージェントが必要とする情報量を`relation_view` / `include_source` / `source_limit` / `max_lines` / `limit`で選べるようにした。
- 参照位置の件数とコード本体の件数を分離。MCPレスポンスの参照漏れと巨大化を同時に避ける。
- 所要時間に関するこの小規模な結果は普遍的な速度保証ではない。出力トークン/非キャッシュ入力トークンでは一様な優位性は確認していない。

## 改修の中身

1. `get_definition`、`find_references`、`find_implementations`、型・呼出し階層などは、`relation_view=locations|lines|source` を維持。`source`では位置一覧を保ったまま必要なコード本体を添付。
2. `search_symbols`、`get_document_symbols`には`include_source=true`。別途`inspect_symbol`を呼ばずに定義とコードを取得。
3. `limit`は意味解析による参照位置数の上限、`source_limit`は添付するコード本体の個数（既定5）。`source_limit`を超える参照も位置は返し、`source_omitted=source_limit`を明示。importなど所属するLSP宣言がない参照は`source_unavailable`と明示し、コード個数にカウントしない。
4. `max_lines`は本文1件あたりの行数。`source_truncated`で本文の打ち切りを明示。
5. `readable`応答でコードをJSONエスケープなしに表示。`AGENTS.md`と`CLAUDE.md`、MCP tool descriptionで、使う場合/使わない場合、返るもの、制御パラメータを説明。LSP利用の回数義務は撤廃。
6. `.mcp.json`、`.codex/config.toml`、MCPセットアップでは`full/readable`を既定にし、20機能を残す。既存の`symbol_id`は互換性維持のため本改修では廃止していない。

## 実エージェントによるA/B

同じ`git archive HEAD`の隔離コピーを各条件に作成し、同じ開発指示、同じ`gpt-5.6-sol`、同じ低思考設定でCodexを実行。意味解析MCPあり（full/readable）とMCPなしを比較した。baselineにも通常の`rg`・`gopls` CLIを使う自由を認めた。モデルに特定のLSPツール使用を強制しない。

課題：`internal/tools/engine.go`の`tools.New`を`tools.NewEngine`に変更し、別パッケージの`New`を残す。関連Goソースとテストを変更し、`go test ./...`・`go vet ./...`で検証。

| 試行 | Codex単独 | Codex + codeveloce | 短縮 |
| --- | ---: | ---: | ---: |
| 1（MCPから先に実行） | 126.06秒 | 97.91秒 | 28.15秒（22.3%） |
| 2（単独から先に実行） | 106.85秒 | 92.09秒 | 14.76秒（13.8%） |
| **平均** | **116.46秒** | **95.00秒** | **21.46秒（18.4%）** |

- 両試行ともMCP側はLSPによる`preview_rename`→`rename_symbol(apply=true)`を使用。試行1では`search_symbols(include_source=true, source_limit=10)`も利用。
- 両試行とも変更対象は同じ13ファイル。独立した外部再検査で**4結果すべてGo全テスト・vet・gofmt・差分検査に合格**。旧コンストラクタ宣言・旧`tools.New`呼び出しは残らない。
- MCPの全モデル入力（キャッシュ込）：試行1 427,685対単独522,868、試行2 557,246対単独497,495。これは試行ごとに増減。MCPの非キャッシュ入力トークンは両試行とも多い。時間短縮は確認できたが、コスト削減まで主張しない。
- 所要時間はエージェントがツールを選び、編集・テスト・修正する実行時間。起動単独のベンチマークを成果には使っていない。初回ツールの起動時間が総実行時間に含まれ得るため、完全な定常稼働性能ではない。
- 2試行の小サンプルであること、モデル/キャッシュ/実行順序の変動があることは留意点。

ソース：
- `.scratch/agent-go-semantic-rename-single-ab-20261109`
- `.scratch/agent-go-semantic-rename-single-repeat2-20261109`
- `.scratch/grade_go_semantic_rename_single_ab_20261109.py`
- `.scratch/grade_go_semantic_rename_single_repeat2_20261109.py`

## 実LSPでの機能品質

**Python / Pyright（FastAPI）**
- `get_user_by_email`の参照14件が、独立Python ASTオラクルの14件とファイル・行単位で完全一致。
- `relation_view=source`（既定）：**14件の位置情報すべて**、本文5件、`source_omitted`9件、`meta.truncated=false`、応答5976バイト。
- `source_limit=100`：14件の位置と本文14件を一度に取得、応答13536バイト。
- 実ファイル変更後の2回目の`get_definition(source)`は新しい関数本体を返す回帰テストが合格。

**Go / gopls（codeveloce実コード）**
- `tools.New`の正確な意味解析参照を取得。`rg \bNew\(`は別パッケージの同名Newも含む。
- LSP位置一覧とコード本体の取得数は独立。実MCPで40件以上の参照、本文5件、残りは`source_omitted`を確認。`source_limit=100`では全参照本体を返せる。
- `get_incoming_calls`で41件の呼び出し元位置＋3件のソース、残り38件省略を確認。`get_outgoing_calls`で4件の呼び出し先位置＋3件のソース、残り1件省略を確認。

## 品質・反映

- `go test ./...`：合格
- `go test -race ./internal/tools ./internal/mcpserver`：合格
- `go vet ./...`：合格
- `git diff --check`：合格
- mise実行バイナリへ差し替え、旧版を`codeveloce-mcp.backup-20261109-pre-source-budget`として保持。
- **インストール後の実MCP JSON-RPC**で20ツール公開、検索・定義・参照の最新情報、`source_limit`による本文予算分離、旧API互換を確認。
- 既存作業ツリーの未コミット変更は破棄・コミット・pushしていない。MCPの既存長寿命接続では新バイナリを使うため再接続が必要。

## 最後に

今回確認できたのは「LSPを実際に適切に利用した一つの開発作業で、品質を維持したまま繰り返し時間短縮できること」である。LSPが常にgrepに勝つ／すべての開発で大幅に短縮するといった一般化はしない。
