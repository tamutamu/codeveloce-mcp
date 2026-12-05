# 引継ぎ資料: 十徳ナイフ化（follow_definition / resolve_imports）

作成日: 2026-11-30
リポジトリ: `codeveloce`（モジュール `github.com/tamutamu/codeveloce-mcp`）
ブランチ: `release/v0.12.0`（HEAD `ddadecd`）。以下の変更はすべて**未コミット**です。
計画書: `~/.claude/plans/mcp-snoopy-sparrow.md`

---

## 1. 方針（ユーザー決定事項）

- LSP の機能を公開するだけの製品をやめ、**エージェントの推論を補助する道具箱**にする。分担は「判断はモデル、機械的な作業は Go」。
- **v0.12.0 は codeveloce-mcp の名前ではリリースしない。** 提供形態は MCP のまま。名前は後で決める。決まるまで、モジュールパス・バイナリ名・リポジトリ名は変えない。
- 公開基準: **「Hono くらいのレベルで活用できないツールは意味がない」**。A/B で効果が出ないツールは公開しない。
- LSP を使わない編集ツール（一括置換など）は、危険だとして却下された。
- 「テストから離れて、調査と実装にフォーカスする」という指示を受けて、次の 2 つを実装した。
  - follow_definition（調査）
  - resolve_imports（実装）
- `/goal`（v0.12.0 をリリースすること）は方針と合わない。ユーザーには `/goal clear` を案内済み。

### 作業上の制約

- 応答は日本語。コミットは日本語の Conventional Commits。
- **コミットと push は明示的な依頼があるまで行わない。**
- WSL の負荷を抑える。
  - 並列は 2 まで。
  - 長い計測は `setsid nohup` で切り離して起動する。
- git の破壊的な操作は cwd を確認してから行い、`git -C <絶対パス>` を使う。

---

## 2. 今回の変更（未コミット）

### 新規ツール

| ツール | ファイル | 内容 |
|---|---|---|
| `follow_definition(path, name, line?)` | `internal/tools/follow.go` | 下の「follow_definition の動き」を参照 |
| `resolve_imports(path, names[], apply?)` | `internal/tools/imports.go` | 下の「resolve_imports の動き」を参照 |

**follow_definition の動き**
- 呼び出しを、ラッパー・別名・再エクスポート・オーバーロードを越えて、実際に実行される本体までたどる。最大 8 ホップ。
- 返すもの:
  - 本体（最大 150 行）
  - 同じファイル内で本体から呼ばれる補助関数。対象は 40 行以下のもの最大 4 個で、トップレベル関数と `this.x()` のメソッドが含まれる。
- 次のものは本体として扱わない（`typeDeclaration` の判定）: interface、class、type、enum、namespace の宣言。
- 転送とみなすのは、呼び出しがその文の全体になっている場合だけ（`callEndsStatement` で判定）。

**resolve_imports の動き**
- `SearchSymbols` を使い、名前ごとにそれをエクスポートしているプロジェクト内のモジュールを探す。
- 見つかったモジュールについて、ファイルの書き方（引用符・セミコロン・`.js` 拡張子・`import type`）に合わせた import 行を作る。
- 候補が複数あるとき:
  - 最も近いモジュールを使う。
  - 他の候補は `ambiguous` で返す。
- `apply=true` のとき:
  - 最後の import 文の後（無ければ先頭コメントの後）に、`workspaceEditPlan` / `applyWorkspaceEditPlan` で書き込む。
  - Go には未対応（MethodNotSupported）。
  - ファイルが存在しない場合はエラーになる。

### 既存コードの不具合修正（ツール選定と無関係に必要）

| 対象 | 問題 | 修正 |
|---|---|---|
| `internal/tools/assist.go`、`internal/lsp/session/session.go` | 下の「check_errors の問題」を参照 | `Session.LastPublish()` を追加した。下の「check_errors の修正」を参照 |
| `internal/tools/helpers.go` | `columnOfName` が文字列の中の同名テキストを拾い、get_definition が失敗した（例: `` `${c.req.param('path')}` ``）。 | `stringMask` で文字列リテラルを除外するようにした。テンプレートの `${…}` の中はコードとして扱う。 |

**check_errors の問題**
- 対象の言語サーバーは typescript-language-server。
- このサーバーは version -1 で診断を送り、内容が変わらない場合は再送しない。
- そのため check_errors が毎回 20 秒のタイムアウトまで待っていた。

**check_errors の修正**
- 他の publish が届いて 1 秒静かになったら、完了とみなす。
- 送信から 5 秒たっても publish が無ければ、「変化なし」として完了にする（`diagnosticsUnchanged`）。
- 効果:
  - Hono で 20 秒 → 2.0 秒になった。
  - わざと入れたエラーは 3/3 回で検出できた。

### 公開面

- `internal/mcpserver/server.go`
  - 12 ツールにした。
  - `resolve_imports` に destructive の注釈を付け、`apply` 引数を追加した。
  - refactor の説明は、import については resolve_imports を案内するようにした。
- serverInstructions の扱い:
  - 先頭 198 文字は変えていない。
  - その次の句を、「Missing imports: refactor, not hand edits.」から **「Missing imports: resolve_imports(apply=true).」** に変えた。旧文面だと、エージェントが名前ごとに quick fix を 1 つずつ適用するループに入っていた。
  - 末尾に「Code a call really runs: follow_definition.」を追加した。
- `internal/mcpserver/readable_assist.go`
  - follow_definition の結果表示（hops、本体、補助関数）を実装した。
  - resolve_imports は、適用したときに「Added these lines…(done)」と表示する。
- `cmd/codeveloce-mcp/guidance.go`: `setup --apply` が書くガイドに、2 つのツールの行を追加した。
- `CLAUDE.md`: 12 ツール、先頭 198 文字のルール、文面を置き換えた経緯を追記した。

### テスト

| ファイル | 内容 |
|---|---|
| `internal/tools/follow_test.go` | 転送の判定、本体の切り詰め、文字列内の列の除外 |
| `internal/tools/imports_test.go` | エクスポートの判定、モジュールの指定、import 行の書式、挿入位置 |
| `internal/tools/follow_real_test.go` | 実 LSP で次を確認する: <br>・ホップの連鎖（メソッド → 別名 → オーバーロード）と補助関数 <br>・`import type` <br>・候補が複数ある場合と見つからない場合 <br>・apply=true の後に check_errors が 0 件になること |
| `internal/mcpserver/server_test.go`、`cmd/codeveloce-mcp/guidance_test.go` | ツールの一覧と文面の追従 |

最終確認の結果（いずれも通過）:
- `go test ./...`
- `go test -race`（`internal/tools` と `internal/mcpserver`）
- `go vet ./...`
- `gofmt -l .`（出力なし）
- `CODEVELOCE_REAL_LSP=1 go test ./internal/tools -run '^TestReal'`

---

## 3. A/B 計測結果（Codex、Hono、3 周 × 2 アーム）

ハーネスは `docs/benchmarks/compare_session.py`（`--groups X --laps 3 --arms baseline,mcp --no-warmup --guidance --jobs 2`）。

| タスク | MCP なし（中央値） | MCP あり（中央値） | ツール利用 | 判定 |
|---|---|---|---|---|
| plain-imports | 41 秒 / 入力 148k | 36 秒（−11%）/ 101k（−32%） | resolve_imports を 3/3 回で使用。ほとんどが 1〜2 回の呼び出し | **効果あり** |
| plain-symptom | 35 秒 | 34 秒（−3%）、入力 −13% | follow_definition は 1/3 回 | 差なし |
| plain-decode（新規） | 108／177／655 秒、3/3 正解 | 104／127／723 秒、2/3 正解 | **3 周とも MCP 呼び出し 0 回** | ばらつきのみ。ツールの効果ではない |

**plain-decode の補足**
- 修正前のバイナリでも 2 周取っている。follow_definition を使ったのはその 2 周だけで、どちらも 146〜147 秒だった。
- その 2 周でも、受け取った本体があるのに `url.ts` を sed で読み直していた。
- MCP ありの lap 2 は、`getPath` のテスト（`url.test.ts:189`）を壊して不合格になった。この周は MCP を呼んでいない。
- 時間は推論が支配的で、108〜723 秒とばらつきが大きい。3 周では差を判断できない。

**最初の A/B で出た退行（修正済み）**
- 案内文の「refactor」の句が原因で、quick fix のループが起きていた。
- check_errors が 20 秒待っていた。

**結論**
- resolve_imports、check_errors の修正、列の修正は残す価値がある。
- follow_definition は効果が確認できていない。

### 計測データの場所

| データ | 場所 |
|---|---|
| plain-decode の結果 | `~/.local/share/codeveloce-ab/decode-1/`（修正前バイナリの周は `decode-1/old-binary/`） |
| 再利用できる MCP なしの CSV | `~/.local/share/codeveloce-ab/release-0.12.0/sessions/` |
| plain-decode タスクの定義 | `docs/benchmarks/hono_tasks.py` |

**plain-decode タスクの中身**
- 次の 3 つで構成される。
  - タスク ID: `hono-symptom-decode` / `hono-plain-decode`
  - 群 `plain-decode`
  - 隠しテスト `DECODE_HIDDEN_TEST`
- 壊し方: `src/utils/url.ts` の `/(?:%[0-9A-Fa-f]{2})+/g` を `/%[0-9A-Fa-f]{2}/g` に変える。

**ハーネスの注意点**
- `sessions/lapN-group-arm.csv` が既にある周は、自動で飛ばされる。
- スクラッチパッドは外部の掃除で 2 回消えた。honows の clone は作り直せばよい。

---

## 4. 未決事項（ユーザーの判断待ち）

1. **follow_definition をどうするか**
   - 推奨は **外す** こと。公開カタログ、serverInstructions の末尾の句、ガイドの行、`follow.go`、テストを削除する。
   - `stringMask` の修正は `helpers.go` にあるので、follow を外しても残る。
   - 代替案は、6 周程度で計測を続けること。ただし利用率が低く、ばらつきも大きいため、決着しない可能性が高い。
2. **コミットするかどうか**: 依頼があるまでコミットしない。コミットする場合の分け方の案:
   - 修正（check_errors、列）
   - 機能（resolve_imports）
   - 機能または削除（follow_definition）
   - ベンチ（hono_tasks）

## 5. その後の予定（計画書より）

- 計画の 3 つの道具（一括編集、シグネチャ変更、移動）のうち、一括編集は「LSP を使わない編集は危険」として却下された。シグネチャ変更と移動は未着手。
  - シグネチャ変更は、LSP の参照を土台にすれば方針と両立する可能性がある。
  - どちらも、Hono で使われる見込みを先に検討する必要がある。
- 名前が決まったら、次を一括で変更する:
  - モジュールパス、バイナリ、プラグイン定義（`.claude-plugin`、`.codex-plugin`、`.mcp.json`、`server.json`）
  - `skills/`、ガイドのマーカー
  - README（「道具箱」としての説明と最終計測の表に書き直す）
- リリース（タグ、push）は、ユーザーの指示を受けてから行う。

## 6. 再開時のチェック

```sh
cd /home/tamutamu/Workspace/Repository/tamutamu/codeveloce
git status --short          # 上記ファイルが未コミットで残っていること
go test ./... && go vet ./... && gofmt -l .
CODEVELOCE_REAL_LSP=1 go test ./internal/tools -run '^TestRealFollow' -count=1 -v -timeout=6m
go build -o ~/bench/bin/codeveloce-mcp ./cmd/codeveloce-mcp/   # ~/bench/hono の Codex 用（Codex の再起動が必要）
```
