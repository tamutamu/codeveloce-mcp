# codeveloce MCP 出荷判定（2026-11-11）

判定：**未出荷／T01〜T56全件完了の証跡なし**。

## 現在のローカル環境

- `main` は `origin/main` より79コミット遅れており、多数の既存未コミット変更がある。既存差分は破棄・上書きしない。
- `docs/product-shipping-backlog.md` がT01〜T56の正式な全件必須一覧。CI改修は対象外。
- 既存20ツールの契約確認：`.scratch/validate_product_catalog_20261110.py` が `CATALOG_OK 20`。

## 当日独立検証

- `go test ./...`：合格（`.scratch/ship-go-test-20261111.log`）
- `go vet ./...`：合格
- `go test -race ./internal/tools ./internal/mcpserver`：合格
- `git diff --check`：合格
- `CODEVELOCE_REAL_LSP=1 go test ./... -count=1 -timeout=8m`：合格（`.scratch/ship-full-real-20261111.log`）

## 開発エージェントA/Bの状態

- `.scratch/product-ab-evaluation-frozen-20261110/summary.json` に15課題×2回×2条件＝60試行。
- 独立採点に合格した試行：42/60、両条件合格の比較ペア：21/30。
- この比較でMCP側の実MCP呼び出し：0。作業時間の差を**LSPの効果として説明してはならない**。
- 残りの試行にはCodex `usageLimitExceeded` で中断されたケースがある。ソフトウェアの不具合と混同しない。
- 詳細：`docs/benchmarks/product-ab-2026-11-10.md`。成功・失敗を含む一次ログは `.scratch/product-ab-evaluation-frozen-20261110/`。

## 出荷不可の理由

- T33〜T47の完備された有効なA/B比較、実際にLSPを選択した場合の寄与の証明が不足。
- T01〜T56のそれぞれについて完了証跡の突合と最終合否が未完了。
- ローカル変更と79コミット進んだリモートの統合、配布物の確認、リリースが未実施。

完了条件を満たすまではバージョン確定・リリースを行わない。CIファイルは編集しない。
