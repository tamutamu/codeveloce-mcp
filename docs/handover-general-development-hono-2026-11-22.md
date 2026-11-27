# 引継ぎ資料: 一般開発向け simple-lsp MCP（Hono / Codex 評価）

作成日: 2026-11-22  
対象リポジトリ: `simple-lsp`（モジュール名 `github.com/tamutamu/simple-lsp-mcp`）  
関連会話トランスクリプト: `.cursor/projects/.../agent-transcripts/e2aaa022-cf10-403d-b766-fc4f7fc600f0/e2aaa022-cf10-403d-b766-fc4f7fc600f0.jsonl`

---

## 1. ユーザーが求めていたこと

**「この MCP を、通常の開発に入れただけで誰もが有益だと思える状態にする」**

具体的には:

- プロンプトや課題文に **ツール名や答えを書かない**（日本語の普通の依頼でも Codex が MCP を選ぶ）
- **改名・呼び出し元追跡・参照列挙・実装者列挙・定義解決** で速度とコンテキスト（input tokens）が改善する
- **局所の 1 行バグ修正**では無理に LSP を使わせず、baseline と同程度でよい
- TypeScript（Hono のように `tsconfig.build` がテストを除外する構成）でも **`find_references` にテスト参照を含める**
- 変更範囲は **MCP の案内（serverInstructions・ツール説明・readable 応答）と実装** に限定（ベンチ用スクリプト追加は評価用）

ユーザーは **`cd ~/bench/hono && codex`** で体感検証している。MCP 設定は `~/bench/hono` 側の Codex 用設定ファイルに simple-lsp を登録済み。

---

## 2. 達成状況（要約）

| 領域 | 状態 |
| --- | --- |
| TS テストファイル warm + 参照にテスト含む | 実装・ユニットテスト済み |
| Codex 向け serverInstructions（約 247 文字） | 実装済み |
| plain 日本語プロンプトで MCP 選択 | 呼び出し元・実装者・リネームで大幅改善を確認 |
| plain 参照列挙 | 2026-11-22 修正後、**1 回の `find_references`・baseline 同等**を再ベンチで確認 |
| 局所バグ（control） | MCP あり/なしとも ~30s 前後（不要な LSP 連鎖は抑制） |
| git コミット / リリース | **未実施**（作業ツリーに大量の未コミット変更） |

---

## 3. 主要な実装変更（後続エージェントが触るファイル）

### 3.1 TypeScript `find_references` とテスト warm

- **`internal/tools/engine.go`**
  - TS の `find_references` 時に `warmProjectTestCandidates` → `primeProjectOnce` を実行
  - `meta.Complete` を `!truncated` に修正（切り詰め時に complete と矛盾しない）
- **`internal/tools/warm.go`**
  - `warmProjectTestCandidates`: シンボル名を含む **テストファイルのみ** `didOpen`（`.test.ts` / `.spec.ts` 等）
  - `isProjectTestFile` で本番ファイルの全走査を避ける

検証: `internal/tools/references_typescript_test.go` の `TestReferencesIncludeTestProjectFiles`

### 3.2 ターゲット解決（名前のみ）

- **`internal/tools/helpers.go`**
  - `line` が無い / 誤っているとき `name` / `symbol_path` から宣言行を `lineAndColumnOfName` で解決

### 3.3 Codex プレビュー用 serverInstructions

- **`internal/mcpserver/server.go`**

```text
Rename: rename_symbol first, not rg or sed. Who calls it: get_incoming_calls. Every use, tests included: find_references. Implementers: find_implementations. Declaration a call runs: get_definition. Unknown file: search_symbols.
```

- Codex は MCP 展開前に **先頭 ~247 文字だけ**をモデルに見せる。ここがツール選択の要。
- `find_references` は `referenceLines` 経由で常に `relation_view=lines`（path:line + preview）

### 3.4 readable 応答（エージェントの二重呼び出し抑制）

- **`internal/mcpserver/readable_relations.go`**
  - `find_references`: 「Edit these lines」系の文言をやめ、**一覧タスク向け**に変更
    - 完全リスト時: `Complete sorted list ... Do not call find_references again. Do not rg or open files.`
  - `metaIndicatesComplete`: `meta.complete` / `meta.truncated` から完全性を判定
  - 参照行の path:line ソート・同一行 dedupe
- **`internal/mcpserver/readable_relations.go`** / **`readable.go`**
  - 適用済み rename はコンパクト確認（再読・rg 抑制）— 既存方針

- **ツール説明（lean wrap）**: `find_references` を  
  `One call returns the sorted path:line list` に更新（`server.go`）

### 3.5 メタデータ整合

- **`internal/tools/hierarchy.go`**: `get_incoming_calls` 等の `Complete: !tr` に統一

### 3.6 ベンチ（評価用・未コミット多数）

- **`docs/benchmarks/hono_tasks.py`**: `_PLAIN` タスク（`hono-plain-*`）、`GROUPS` に `plain-*`
- **`docs/benchmarks/compare_session.py`**: `--arms baseline,mcp` など

---

## 4. 参照列挙の回帰と最終修正（重要）

### 問題（session-hono-plain-refs2）

- LSP は **20 件・テスト含む正しい一覧**を 1 回目で返していた
- readable が「**Edit these lines**」だったため、Codex が **同一 `find_references` を 3 回**呼び、追加でファイル読み
- 計測: MCP **63.9s / 95k tokens** vs baseline **30.1s / 72k**

トレース:  
`~/.local/share/simple-lsp-ab/session-hono-plain-refs2/logs/lap1-plain-refs-mcp/trace.jsonl`

### 修正後（session-hono-plain-refs3）

```bash
go build -o /tmp/simple-lsp-mcp ./cmd/simple-lsp-mcp/
COMPARE_CORPUS=hono COMPARE_MCP=/tmp/simple-lsp-mcp \
  SESSION_OUTPUT=~/.local/share/simple-lsp-ab/session-hono-plain-refs3 \
  python3 docs/benchmarks/compare_session.py --tasks hono-plain-refs --laps 1
```

| arm | seconds | input_tokens | mcp_calls | tools |
| --- | ---: | ---: | ---: | --- |
| baseline | 27 | ~52k | 0 | — |
| mcp | 28 | ~54k | 1 | find_references |

CSV:  
`~/.local/share/simple-lsp-ab/session-hono-plain-refs3/sessions/lap1-tasks-{baseline,mcp}.csv`

ユーザー向けバイナリ更新（実施済み）:

```bash
cp /tmp/simple-lsp-mcp ~/bench/bin/simple-lsp-mcp
# Codex 再起動で反映
```

---

## 5. Hono plain プロンプト A/B（代表値・要再集計なら `compare_session.py --summary`）

コーパス: `COMPARE_CORPUS=hono`  
出力ルート: `~/.local/share/simple-lsp-ab/session-hono-plain*`  

| グループ | MCP 代表 | baseline 代表 | 備考 |
| --- | --- | --- | --- |
| plain-callers (`session-hono-plain-now` lap1) | 26.6s / 72k / `get_incoming_calls`×1 | 116.4s / 200k | 大幅改善 |
| plain-rename (`session-hono-plain-now` lap1) | 34.8s / 74k / `rename_symbol`×1 | 65.3s / 152k | 改善 |
| plain-impl (`session-hono-plain` lap3) | 13.8s / 54k | 363.1s / 1085k | 大幅改善 |
| plain-def (lap3) | 22.1s / 74k | 25.1s / 105k | ほぼ同等 |
| plain-refs (refs3) | 28s / 54k / ×1 | 27s / 52k | **修正後は同等** |
| control バグ (`session-hono-plain-fix5`) | ~30s | ~30s | 引き分け想定 |

プロンプト例（ツール名なし）: `docs/benchmarks/hono_tasks.py` の `_PLAIN["hono-plain-callers"]` 等。

---

## 6. ローカル開発・検証コマンド

```bash
cd /home/tamutamu/Workspace/Repository/tamutamu/simple-lsp

# テスト（LSP 統合含む・時間かかる）
go test ./internal/mcpserver/... ./internal/tools/... -count=1

# ビルド
go build -o ~/bench/bin/simple-lsp-mcp ./cmd/simple-lsp-mcp/

# Hono 単タスク A/B
export COMPARE_CORPUS=hono
export COMPARE_MCP=$HOME/bench/bin/simple-lsp-mcp
export SESSION_OUTPUT=$HOME/.local/share/simple-lsp-ab/session-$(date +%Y%m%d-%H%M)
python3 docs/benchmarks/compare_session.py --tasks hono-plain-callers --laps 1
# グループ名でまとめて: hono_tasks.GROUPS のキー（plain-callers 等）は
# compare_session ではタスク ID のカンマ区切りか、スクリプトの GROUPS 既定を確認すること
```

**注意**: `compare_session.py --tasks` には **タスク ID**（例 `hono-plain-refs`）を渡す。グループ名 `plain-refs` だけだと `unknown task` になる。

### Codex 手動試行（ユーザー手順の要約）

1. `cd ~/bench/hono`
2. MCP 登録済みの状態で `codex` 起動
3. 例（呼び出し元）:  
   `src/utils/url.ts にある mergePath を呼んでいる関数とメソッドを全部挙げてください。src/client/utils.ts の mergePath は対象外。ファイルは変更しないでください。`

---

## 7. git 状態（2026-11-22 時点）

- **HEAD**: `200aa0a`（`main...origin/main [behind 79]`）
- **未コミット**: MCP 6 ツール化・readable・warm・ベンチ類・ドキュメント等、**大量の M/U/??**
- **コミット・push**: ユーザーは本セッションで明示依頼なし
- コミットする場合、ユーザー規則どおり **日本語 Conventional Commits**

---

## 8. 未完了・次にやるとよいこと

1. **変更の整理とコミット**
   - プロダクションコード（`internal/`, `cmd/`, `server.json`, プラグイン JSON, README/AGENTS 等）と `docs/benchmarks/*` を分けるか、まとめて 1 PR にするか判断
2. **plain 全グループの 1〜2 lap 再実行**（refs 修正後の全体サマリ）
3. **mise / グローバル `simple-lsp-mcp` への反映**（ユーザー環境が `~/bench/bin` 以外を参照している場合）
4. **origin/main との 79 コミット差**: マージ・リベース方針はユーザー確認
5. **拡張コーパス**: TypeORM session (`session-ts18`) 等は別ゴール；本引継ぎの主眼は Hono + 一般開発

---

## 9. 設計上の制約（後続が壊さないこと）

- **serverInstructions** は短く、開発者の問いとツールを 1:1 で対応させる（rg 推奨は cross-file 意味論タスク向けに避ける）
- **`find_references`**: TS はテスト warm が必須；readable は **一覧と編集で文面を分ける**（再呼び出しコストが大きい）
- **`prepareRelationInput`**: 一覧系は compact のため `relation_view=lines` がデフォルト（`get_definition` 等）
- **エージェント向けルール**: リポジトリの `AGENTS.md` / `CLAUDE.md` は LSP MCP 6 ツール前提
- **ベンチ**: 同一スレッドでファイルを共有するタスクを並べない（`compare_session.py` の `TASK_FILES` 設計）

---

## 10. MCP 公開ツール（6 本）

`search_symbols`, `get_definition`, `find_references`, `get_incoming_calls`, `find_implementations`, `rename_symbol`

削除・統合済みの高レベルツール（impact 等）は **作業ツリーでは削除方向**。後続は古いドキュメントやスクラッチ Issue（`.scratch/simple-lsp-mcp/` 削除済みのものあり）に惑わされないこと。

---

## 11. 連絡用コンテキスト（ユーザー心理）

- 「圧倒的に早いのにモデルが simple-lsp を選ばない」→ **serverInstructions の先頭 247 文字**が主因として対処済み
- 「テストも対象にしたい」→ TS warm で対応；**正確性は LSP 側 OK**、遅さは **readable の文言＋二重呼び出し**が原因だった
- 「対照実験そのもの」より **実開発での有益性**を重視；ベンチは手段

---

## 12. クイックチェックリスト（引継ぎ受け入れ）

- [ ] `go test ./internal/mcpserver/... ./internal/tools/...` が通る
- [ ] `~/bench/bin/simple-lsp-mcp` が最新ビルドか
- [ ] `hono-plain-refs` で mcp_calls=1 を確認
- [ ] `git status` でコミット範囲を把握
- [ ] ユーザーがコミット/PR を望むか確認してから git 操作