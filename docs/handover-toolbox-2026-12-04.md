# 引き継ぎ：共有デーモン、CLI、Claude Code での検証

作成日 2026-12-04。ブランチ `release/v0.12.0`、HEAD `ddadecd`。すべて未コミット。[2026-12-03 の引き継ぎ](handover-toolbox-2026-12-03.md)の続き。

## 方針の変更

- 目標は Claude for Open Source / Codex for Open Source に採用される製品。両プログラムとも審査は利用実績（依存リポジトリ数、月間ダウンロード数、外部コントリビューター数など）で、コードだけでは満たせない。製品として採用が広がる状態を作るのが作業範囲。
- 対応言語は増やさない（ユーザー指示）。
- 検証は Claude Code で行う。Codex での検証は行わない（ユーザー指示）。
- 効果を優先し、有益なツールは追加して検証する。

## 追加・修正したもの

- `--shared`：同じワークスペースのセッションが1つのデーモン（`internal/daemon`、`cmd/codeveloce-mcp/shared.go`）を共有し、起動済みの LSP を使う。Hono で新セッション最初の `find_references` が 13.0 秒 → 0.20 秒。`setup` と `.mcp.json` が登録する。Unix のみ、失敗時は従来どおり単独で起動。
- `codeveloce-mcp call <tool> key=value…`（`call.go`）と `shared status|stop`。
- `rename_symbol`：LSP が編集したファイル内のコメントと文字列にある旧名も書き換え、`mentions` として報告（`rename_mentions.go`）。
- `check_errors`：パス省略時は変更ファイルを import しているファイルも検査（`check_dependents.go`）。`tsc` より速くはない（Hono で 1.9 秒 対 2.1 秒）。利点は実装クラスやテストのエラーを見逃さないこと。
- 必須引数がない呼び出しには、足りない引数と呼び出し例を返す（`requireArguments`）。
- `describe_symbol`：メンバーに method / getter / field などの種別を表示。
- 修正：TypeScript の `search_symbols` が宣言を見落としたまま「完全」と返す問題（`workspace_symbols.go`）。typescript-language-server は最後に使ったファイルのプロジェクトだけに navto を送るため、宣言している候補ファイルに hover してから問い合わせる。Hono で `resolve_imports` の取りこぼしが 3/4 回 → 0/4 回。小さなフィクスチャでは再現できなかった（テストのコメントに記載）。
- README を刷新し、旧来の計測は `docs/benchmarks/history.md` に移動。

## Claude Code での計測

`docs/benchmarks/compare_claude.py`、詳細は [claude-hono-2026-12-04.md](benchmarks/claude-hono-2026-12-04.md)。最終版（v4、交互実行、3周、Sonnet 5.5）は 13課題合計で時間 −28%、費用 −18%、初回合格 34/39 → 38/39。呼び出し元、実装クラス、定義の特定で大きく改善。MCP を呼ばない課題は誤差の範囲で、一部は費用が少し増えた。検索の不具合修正は v4 の後に入れたもので、v4 の数値には含まれていない（v5 で imports の初回合格 3/3 を確認）。Hugo（Go、11課題×2周、`COMPARE_CORPUS=hugo`）は時間 −35%、費用 −45%、初回合格 19/22 → 22/22。原データは `~/.local/share/codeveloce-ab/claude-v{1,2,3,4,5}` と `claude-hugo-v1`。

## 検証

`go test ./...`、`go vet ./...`、`gofmt -l .`、`CODEVELOCE_REAL_LSP=1 go test ./internal/tools ./cmd/codeveloce-mcp -run '^TestReal'` はすべて通過（2026-12-04）。race test は `cmd`、`internal/daemon`、`internal/mcpserver` で実行済み。

## 未決事項

1. 製品名。決まるまでモジュールパス、バイナリ名、npm パッケージは作らない。npm で未使用の候補として `warmlsp`、`warm-lsp`、`lspkit-mcp` を確認済み。
2. npm 配布の雛形は作成済み（`npm/`、`release.yml` の `npm` ジョブ）。パッケージ名は `npm/config.json` の1か所。ローカルで6プラットフォーム分を生成し、linux-x64 を tarball からインストールして `--version`、`call`、MCP 経由の `--shared` 接続（2回目 37ms）を確認済み。公開には名前の決定、npm アカウント、リポジトリへの `NPM_TOKEN` 設定、タグ push が必要。Homebrew と MCP Registry は未着手。
3. コミット、push、リリースは依頼を受けてから行う。
4. `~/bench/hono` に以前のセッションで入った未コミットの変更（`mergePath` → `joinRoutePath` のリネーム）が残っている。計測は HEAD からクローンするため影響しないが、片付けるかはユーザーが判断する。
5. `/tmp/follow-definition-eval-20261202/` の原データの保存先が未決定。
