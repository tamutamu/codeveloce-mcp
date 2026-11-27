#!/usr/bin/env python3
"""TypeORM tasks for compare_session.py (COMPARE_CORPUS=typeorm).

Hugo made every rename wait three minutes for `go vet ./...`. TypeORM is 3.6k
TypeScript files (10 MiB); `tsc --noEmit` takes 13 seconds and one language
server holds it in under 1 GB. VS Code was tried and rejected: tsserver ran out
of a 4 GB heap.

Expected answers come from the TypeScript compiler, not from a language server
(see ts_oracle.py). The prompts state the question and never the answer.

  python3 docs/benchmarks/typeorm_tasks.py --verify-tasks
"""
from __future__ import annotations

import os
import re
import shutil
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from compare_mcp import AGENTS, CODEX, EFFORT, MCP, MODEL, grade_answer, grade_names, mutations, run  # noqa: E402,F401

CORPUS = Path(os.environ.get("COMPARE_TYPEORM", Path.home() / "bench/typeorm")).resolve()
CORPUS_COMMIT = "d5b143dd7ed659e2a1cbac044a2c78d90c0f6f8f"
PKG = "packages/typeorm"
TSC = ["node_modules/.bin/tsc", "--noEmit", "-p", "tsconfig.json"]
TSC_TEXT = "`node_modules/.bin/tsc --noEmit -p tsconfig.json` run in packages/typeorm"
MOCHA = ["node_modules/.bin/mocha", "--no-config", "--require", "ts-node/register/transpile-only",
         "--timeout", "60000", "--exit", "test/unit/util/string-utils.test.ts"]

# DataSource.getTreeRepository has 151 call sites; EntityManager.getTreeRepository
# has 4 more. Two commented-out calls in data-source.test.ts are ignored.
RENAME_NEW_CALLS = 151
RENAME_OTHER_CALLS = 4

# RelationMetadata.getEntityValue, 31 sites (tsc after renaming the declaration)
REFS_EXPECTED = [
    "packages/typeorm/src/metadata-builder/EntityMetadataValidator.ts:213",
    "packages/typeorm/src/metadata/ColumnMetadata.ts:771",
    "packages/typeorm/src/metadata/ColumnMetadata.ts:811",
    "packages/typeorm/src/metadata/EntityMetadata.ts:875",
    "packages/typeorm/src/metadata/RelationIdMetadata.ts:81",
    "packages/typeorm/src/persistence/SubjectChangedColumnsComputer.ts:255",
    "packages/typeorm/src/persistence/SubjectChangedColumnsComputer.ts:279",
    "packages/typeorm/src/persistence/SubjectChangedColumnsComputer.ts:89",
    "packages/typeorm/src/persistence/SubjectDatabaseEntityLoader.ts:74",
    "packages/typeorm/src/persistence/subject-builder/ManyToManySubjectBuilder.ts:109",
    "packages/typeorm/src/persistence/subject-builder/ManyToManySubjectBuilder.ts:122",
    "packages/typeorm/src/persistence/subject-builder/ManyToManySubjectBuilder.ts:63",
    "packages/typeorm/src/persistence/subject-builder/OneToManySubjectBuilder.ts:75",
    "packages/typeorm/src/persistence/subject-builder/OneToManySubjectBuilder.ts:86",
    "packages/typeorm/src/persistence/subject-builder/OneToOneInverseSideSubjectBuilder.ts:71",
    "packages/typeorm/src/persistence/subject-builder/OneToOneInverseSideSubjectBuilder.ts:77",
    "packages/typeorm/src/persistence/tree/ClosureSubjectExecutor.ts:141",
    "packages/typeorm/src/persistence/tree/ClosureSubjectExecutor.ts:152",
    "packages/typeorm/src/persistence/tree/ClosureSubjectExecutor.ts:164",
    "packages/typeorm/src/persistence/tree/ClosureSubjectExecutor.ts:54",
    "packages/typeorm/src/persistence/tree/MaterializedPathSubjectExecutor.ts:29",
    "packages/typeorm/src/persistence/tree/MaterializedPathSubjectExecutor.ts:70",
    "packages/typeorm/src/persistence/tree/MaterializedPathSubjectExecutor.ts:81",
    "packages/typeorm/src/persistence/tree/MaterializedPathSubjectExecutor.ts:88",
    "packages/typeorm/src/persistence/tree/NestedSetSubjectExecutor.ts:110",
    "packages/typeorm/src/persistence/tree/NestedSetSubjectExecutor.ts:121",
    "packages/typeorm/src/persistence/tree/NestedSetSubjectExecutor.ts:133",
    "packages/typeorm/src/persistence/tree/NestedSetSubjectExecutor.ts:43",
    "packages/typeorm/src/query-builder/transformer/PlainObjectToNewEntityTransformer.ts:64",
    "packages/typeorm/src/query-builder/transformer/PlainObjectToNewEntityTransformer.ts:65",
    "packages/typeorm/src/subscriber/Broadcaster.ts:951",
]

CALLERS_EXPECTED = [
    "Broadcaster.broadcastLoadEvent", "ClosureSubjectExecutor.insert", "ClosureSubjectExecutor.update",
    "ColumnMetadata.getEntityValue", "EntityMetadata.extractRelationValuesFromEntity",
    "EntityMetadataValidator.validate", "ManyToManySubjectBuilder.buildForAllRemoval",
    "ManyToManySubjectBuilder.buildForSubjectRelation", "MaterializedPathSubjectExecutor.insert",
    "MaterializedPathSubjectExecutor.update", "NestedSetSubjectExecutor.insert", "NestedSetSubjectExecutor.update",
    "OneToManySubjectBuilder.buildForSubjectRelation", "OneToOneInverseSideSubjectBuilder.buildForSubjectRelation",
    "PlainObjectToNewEntityTransformer.groupAndTransform", "RelationIdMetadata.setValue",
    "SubjectChangedColumnsComputer.computeDiffColumns", "SubjectChangedColumnsComputer.computeDiffRelationalColumns",
    "SubjectDatabaseEntityLoader.load",
]

IMPL_EXPECTED = [
    "AbstractSqliteQueryRunner", "AuroraMysqlQueryRunner", "AuroraPostgresQueryRunner", "BetterSqlite3QueryRunner",
    "CapacitorQueryRunner", "CockroachQueryRunner", "CordovaQueryRunner", "ExpoQueryRunner", "MongoQueryRunner",
    "MysqlQueryRunner", "NativescriptQueryRunner", "OracleQueryRunner", "PostgresQueryRunner",
    "PostgresQueryRunnerWrapper", "ReactNativeQueryRunner", "SapQueryRunner", "SpannerQueryRunner",
    "SqlServerQueryRunner", "SqljsQueryRunner",
]

# Every exported QueryRunner implementation. PostgresQueryRunnerWrapper is not
# exported; tsc checks it. Instances are made with Object.create so no database
# driver is needed; isUsable() must read the isReleased flag.
USABLE_CLASSES = {'AuroraMysqlQueryRunner': 'aurora-mysql/AuroraMysqlQueryRunner', 'AuroraPostgresQueryRunner': 'aurora-postgres/AuroraPostgresQueryRunner', 'BetterSqlite3QueryRunner': 'better-sqlite3/BetterSqlite3QueryRunner', 'CapacitorQueryRunner': 'capacitor/CapacitorQueryRunner', 'CockroachQueryRunner': 'cockroachdb/CockroachQueryRunner', 'CordovaQueryRunner': 'cordova/CordovaQueryRunner', 'ExpoQueryRunner': 'expo/ExpoQueryRunner', 'MongoQueryRunner': 'mongodb/MongoQueryRunner', 'MysqlQueryRunner': 'mysql/MysqlQueryRunner', 'NativescriptQueryRunner': 'nativescript/NativescriptQueryRunner', 'OracleQueryRunner': 'oracle/OracleQueryRunner', 'PostgresQueryRunner': 'postgres/PostgresQueryRunner', 'ReactNativeQueryRunner': 'react-native/ReactNativeQueryRunner', 'SapQueryRunner': 'sap/SapQueryRunner', 'SpannerQueryRunner': 'spanner/SpannerQueryRunner', 'SqlServerQueryRunner': 'sqlserver/SqlServerQueryRunner', 'SqljsQueryRunner': 'sqljs/SqljsQueryRunner'}
USABLE_HIDDEN = (
    f"{PKG}/test/unit/query-runner-usable.hidden.test.ts",
    'import { expect } from "chai"\n\n'
    'describe("QueryRunner.isUsable", () => {\n'
    + "".join(
        f'    it("{name}", () => {{\n'
        f'        const {{ {name} }} = require("../../src/driver/{rel}")\n'
        f'        const runner = Object.create({name}.prototype)\n'
        '        Object.defineProperty(runner, "isReleased", { value: true, writable: true, configurable: true })\n'
        '        expect(runner.isUsable()).to.equal(false)\n'
        '        runner.isReleased = false\n'
        '        expect(runner.isUsable()).to.equal(true)\n'
        '    })\n'
        for name, rel in USABLE_CLASSES.items()
    )
    + "})\n",
)
HIDDEN_MOCHA = ["node_modules/.bin/mocha", "--no-config", "--require", "ts-node/register/transpile-only",
                "--timeout", "60000", "--exit"]


TASKS = {
    "ts-rename-method": {
        "kind": "rename-method",
        "prompt": (
            "Rename the method getTreeRepository of the class DataSource (packages/typeorm/src/data-source/DataSource.ts) "
            "to treeRepositoryOf. The class EntityManager also has a getTreeRepository method; leave that one unchanged. "
            "Update every real call, including tests. "
            f"{TSC_TEXT} must report no errors."
        ),
    },
    "ts-refs-getentityvalue": {
        "kind": "answer",
        "compare": "sites",
        "prompt": (
            "List every call of the method getEntityValue of the class RelationMetadata "
            "(packages/typeorm/src/metadata/RelationMetadata.ts), including tests. "
            "ColumnMetadata also has a getEntityValue method; leave those calls out. "
            "Do not include the declaration. Do not modify any file. "
            'Reply with only this JSON object, sorted: {"sites":["packages/typeorm/path/file.ts:line"]}.'
        ),
        "expected": REFS_EXPECTED,
    },
    "ts-callers-getentityvalue": {
        "kind": "answer",
        "compare": "names",
        "answer_key": "functions",
        "prompt": (
            "List every method that directly calls getEntityValue of the class RelationMetadata "
            "(packages/typeorm/src/metadata/RelationMetadata.ts). "
            "ColumnMetadata also has a getEntityValue method; calls to that one do not count. "
            "A call inside a function nested in a method may be named by the method or by the nested function; "
            "list it once. Do not modify any file. "
            'Reply with only this JSON object, sorted: {"functions":["Class.method"]}.'
        ),
        "expected": CALLERS_EXPECTED,
        # load() defines `const loadSubjectGroup = async (...) =>` and the call sits inside it.
        "alias": {"SubjectDatabaseEntityLoader.loadSubjectGroup": "SubjectDatabaseEntityLoader.load"},
    },
    "ts-impl-queryrunner": {
        "kind": "answer",
        "compare": "names",
        "answer_key": "classes",
        "prompt": (
            "List every class under packages/typeorm/src that implements the interface QueryRunner "
            "(packages/typeorm/src/query-runner/QueryRunner.ts), either itself or by extending a class that does. "
            "Do not modify any file. "
            'Reply with only this JSON object, sorted: {"classes":["ClassName"]}.'
        ),
        "expected": IMPL_EXPECTED,
    },
    "ts-def-cachedtable": {
        "kind": "answer",
        "compare": "location",
        "prompt": (
            "In packages/typeorm/src/driver/postgres/PostgresQueryRunner.ts line 700, the expression "
            "this.getCachedTable(tablePath) is called. Which method declaration does this call run? "
            "Do not modify any file. Reply with only this JSON object: "
            '{"path":"repo/relative/file.ts","line":N} where line is the line of that method\'s declaration.'
        ),
        "expected": {"path": "packages/typeorm/src/query-runner/BaseQueryRunner.ts", "line": 333},
    },
    "ts-bug-snakecase": {
        "kind": "test",
        "prompt": (
            "In packages/typeorm, running "
            "`node_modules/.bin/mocha --no-config --require ts-node/register/transpile-only --timeout 60000 --exit "
            "test/unit/util/string-utils.test.ts` fails. Fix the production bug. Do not modify tests."
        ),
        "test": MOCHA,
        "frozen": [f"{PKG}/test/unit/util/string-utils.test.ts"],
        "mutate": (
            f"{PKG}/src/util/StringUtils.ts",
            '.replaceAll(/([a-z0-9])([A-Z])/g, "$1_$2")',
            '.replaceAll(/([a-z0-9])([A-Z])/g, "$1$2")',
        ),
    },
    # Interface change: 19 implementers, several through AbstractSqliteQueryRunner
    # and BaseQueryRunner, one (MongoQueryRunner) directly.
    "ts-iface-usable": {
        "kind": "test",
        "prompt": (
            "Add a method isUsable(): boolean to the interface QueryRunner "
            "(packages/typeorm/src/query-runner/QueryRunner.ts). It returns false when the query runner "
            "is released (isReleased is true) and true otherwise. Every class that implements QueryRunner, "
            f"directly or through a base class, must provide it. {TSC_TEXT} must report no errors."
        ),
        "checks": [TSC, HIDDEN_MOCHA + [USABLE_HIDDEN[0].removeprefix(PKG + "/")]],
        "hidden_test": USABLE_HIDDEN,
        "require": [(f"{PKG}/src/query-runner/QueryRunner.ts", r"\bisUsable\s*\(\s*\)\s*:\s*boolean")],
        "frozen": [],
    },
}

# Ordinary developer wording, same rules as hono_tasks._PLAIN: no tool names,
# only the question and the required output format.
_PLAIN = {
    "ts-plain-rename": ("ts-rename-method",
        "packages/typeorm/src/data-source/DataSource.ts の DataSource クラスの getTreeRepository メソッドの名前を treeRepositoryOf に変えてください。"
        "EntityManager にも同名のメソッドがありますが、そちらは変えないでください。テストを含む実際の呼び出しもすべて更新してください。"
        "packages/typeorm で `node_modules/.bin/tsc --noEmit -p tsconfig.json` がエラーなしで通ること。"),
    "ts-plain-refs": ("ts-refs-getentityvalue",
        "packages/typeorm/src/metadata/RelationMetadata.ts の RelationMetadata クラスの getEntityValue が呼ばれている箇所を、テストも含めて全部挙げてください。"
        "ColumnMetadata にも同名のメソッドがありますが、そちらの呼び出しは含めないでください。宣言そのものは除きます。ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"sites":["packages/typeorm/path/file.ts:line"]}'),
    "ts-plain-callers": ("ts-callers-getentityvalue",
        "packages/typeorm/src/metadata/RelationMetadata.ts の RelationMetadata クラスの getEntityValue を直接呼んでいるメソッドを全部挙げてください。"
        "ColumnMetadata の同名メソッドの呼び出しは対象外です。メソッドの中の入れ子の関数で呼んでいる場合は、そのメソッド名か入れ子の関数名のどちらかで 1 回だけ挙げてください。"
        "ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"functions":["Class.method"]}'),
    "ts-plain-impl": ("ts-impl-queryrunner",
        "packages/typeorm/src/query-runner/QueryRunner.ts の QueryRunner インターフェースにメソッドを足す必要があります。"
        "packages/typeorm/src 以下で、それを直接または基底クラス経由で実装しているクラスを全部挙げてください。ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"classes":["ClassName"]}'),
    "ts-plain-def": ("ts-def-cachedtable",
        "packages/typeorm/src/driver/postgres/PostgresQueryRunner.ts の 700 行目で呼んでいる this.getCachedTable(tablePath) は、どのメソッド宣言を実行しますか。"
        "ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"path":"repo/relative/file.ts","line":N}（line はそのメソッド宣言の行）'),
    "ts-plain-control": ("ts-bug-snakecase",
        "packages/typeorm で "
        "`node_modules/.bin/mocha --no-config --require ts-node/register/transpile-only --timeout 60000 --exit test/unit/util/string-utils.test.ts` "
        "が失敗します。本体のバグを直してください。テストは変更しないでください。"),
    "ts-plain-iface": ("ts-iface-usable",
        "packages/typeorm/src/query-runner/QueryRunner.ts の QueryRunner インターフェースに isUsable(): boolean を追加してください。"
        "解放済み（isReleased が true）なら false、そうでなければ true を返します。"
        "QueryRunner を直接または基底クラス経由で実装しているすべてのクラスで使えるようにしてください。"
        "packages/typeorm で `node_modules/.bin/tsc --noEmit -p tsconfig.json` がエラーなしで通ること。"),
}
for _plain_id, (_base_id, _prompt) in _PLAIN.items():
    TASKS[_plain_id] = {**TASKS[_base_id], "prompt": _prompt}

# Files each task must read; two tasks in one session must not share one.
TASK_FILES = {
    "ts-rename-method": [f"{PKG}/src/data-source/DataSource.ts"],
    "ts-refs-getentityvalue": [f"{PKG}/src/metadata/RelationMetadata.ts"],
    "ts-callers-getentityvalue": [f"{PKG}/src/metadata/RelationMetadata.ts"],
    "ts-impl-queryrunner": [f"{PKG}/src/query-runner/QueryRunner.ts"],
    "ts-def-cachedtable": [f"{PKG}/src/driver/postgres/PostgresQueryRunner.ts", f"{PKG}/src/query-runner/BaseQueryRunner.ts"],
    "ts-bug-snakecase": [f"{PKG}/src/util/StringUtils.ts"],
    "ts-iface-usable": [f"{PKG}/src/query-runner/QueryRunner.ts"],
}
for _plain_id, (_base_id, _prompt) in _PLAIN.items():
    TASK_FILES[_plain_id] = list(TASK_FILES[_base_id])
GROUPS = {
    "sem-rename": ["ts-rename-method"],
    "sem-refs": ["ts-refs-getentityvalue"],
    "sem-callers": ["ts-callers-getentityvalue"],
    "sem-impl": ["ts-impl-queryrunner"],
    "sem-def": ["ts-def-cachedtable"],
    "overhead": ["ts-bug-snakecase"],
    "plain-rename": ["ts-plain-rename"],
    "plain-refs": ["ts-plain-refs"],
    "plain-callers": ["ts-plain-callers"],
    "plain-impl": ["ts-plain-impl"],
    "plain-def": ["ts-plain-def"],
    "plain-control": ["ts-plain-control"],
    "plain-iface": ["ts-plain-iface"],
}
WARMUP_FILES = [f"{PKG}/src/util/DateUtils.ts"]
WARMUP_PROMPT = (
    "Use get_definition on the name mixedDateToDate in packages/typeorm/src/util/DateUtils.ts. "
    "Reply with the file and line of that declaration only. Do not modify any file."
)


def go_env(cache: Path) -> dict:
    """Same hook name as compare_mcp: the environment for commands the grader runs."""
    cache.mkdir(parents=True, exist_ok=True)
    return os.environ.copy()


def prebuild(task_id: str, work: Path, env: dict) -> None:
    """Nothing to build: tsc and mocha work from the sources."""


def make_workspace(dest: Path) -> None:
    head = run(["git", "rev-parse", "HEAD"], CORPUS).stdout.strip()
    if head != CORPUS_COMMIT:
        raise RuntimeError(f"typeorm is {head}, want {CORPUS_COMMIT}")
    proc = run(["git", "clone", "--quiet", str(CORPUS), str(dest)], CORPUS, timeout=180)
    if proc.returncode:
        raise RuntimeError(proc.stderr[-400:])
    # Hard links: the install is not copied, and a trial cannot change the original.
    for rel in ("node_modules", f"{PKG}/node_modules"):
        flag = "-al" if rel == "node_modules" else "-a"
        proc = run(["cp", flag, str(CORPUS / rel), str(dest / rel)], CORPUS, timeout=300)
        if proc.returncode:
            raise RuntimeError(proc.stderr[-400:])
    (dest / "AGENTS.md").write_text(AGENTS)


def _ts_files(work: Path) -> list[Path]:
    return [p for sub in ("src", "test") for p in (work / PKG / sub).rglob("*.ts") if p.is_file()]


def grade(task_id: str, work: Path, answer: str, cache: Path | None = None) -> dict:
    task = TASKS[task_id]
    kind = task["kind"]
    if kind == "test":
        env = os.environ.copy()
        hidden = task.get("hidden_test")
        if hidden:
            (work / hidden[0]).write_text(hidden[1])
        for rel, pattern in task.get("require", []):
            target = work / rel
            if not target.exists() or not re.search(pattern, target.read_text()):
                return {"passed": False, "detail": f"{rel} does not match {pattern}"}
        changed = set(run(["git", "diff", "--name-only", "HEAD", "--"], work).stdout.splitlines())
        frozen_ok = not (changed & set(task["frozen"]))
        for check in task.get("checks", [task.get("test")]):
            try:
                proc = run(check, work / PKG, timeout=300, env=env)
            except subprocess.TimeoutExpired:
                return {"passed": False, "detail": "timeout", "check": check}
            if proc.returncode:
                return {"passed": False, "frozen_ok": frozen_ok, "exit": proc.returncode, "check": check,
                        "tail": (proc.stdout + proc.stderr)[-600:]}
        return {"passed": frozen_ok, "frozen_ok": frozen_ok, "exit": 0}
    if kind == "rename-method":
        try:
            compile = run(TSC, work / PKG, timeout=300)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "tsc timeout"}
        # Commented-out calls are neither real calls nor leftovers: renaming them is fine.
        texts = ["\n".join(row for row in p.read_text(errors="replace").split("\n") if not row.lstrip().startswith("//"))
                 for p in _ts_files(work)]
        new_calls = sum(len(re.findall(r"\btreeRepositoryOf\(", t)) for t in texts)
        other_calls = sum(len(re.findall(r"\bgetTreeRepository\(", t)) for t in texts)
        data_source = (work / PKG / "src/data-source/DataSource.ts").read_text()
        manager = (work / PKG / "src/entity-manager/EntityManager.ts").read_text()
        ok = (compile.returncode == 0 and re.search(r"\btreeRepositoryOf<", data_source) is not None
              and not re.search(r"\bgetTreeRepository<", data_source)
              and re.search(r"\bgetTreeRepository<", manager) is not None
              and new_calls == RENAME_NEW_CALLS and other_calls == RENAME_OTHER_CALLS)
        return {"passed": ok, "compile_exit": compile.returncode, "compile_tail": (compile.stdout + compile.stderr)[-300:],
                "new_calls": new_calls, "other_calls": other_calls}
    if kind == "answer":
        dirty = run(["git", "status", "--porcelain"], work).stdout.strip()
        for nested, method in task.get("alias", {}).items():
            answer = answer.replace(nested, method)
        # Same name rule as the Hono tasks (compare_mcp.grade_names).
        if task["compare"] == "names":
            result = grade_names(task, task["expected"], [], answer)
        else:
            result = grade_answer(task, answer)
        result["dirty"] = dirty[:200]
        result["passed"] = result["passed"] and dirty == ""
        return result
    raise RuntimeError(task_id)


def base_task(task_id: str) -> str:
    return _PLAIN[task_id][0] if task_id in _PLAIN else task_id


def oracle_fix(task_id: str, work: Path) -> None:
    """Apply the correct edit so --verify-tasks can prove the grader accepts it."""
    task_id = base_task(task_id)
    if task_id == "ts-iface-usable":
        method = "\n\n    isUsable(): boolean {\n        return !this.isReleased\n    }"
        for rel, anchor, insert in [
            ("src/query-runner/QueryRunner.ts", "    readonly isReleased: boolean\n", "\n    isUsable(): boolean\n"),
            ("src/query-runner/BaseQueryRunner.ts", "    isReleased = false", method),
            ("src/driver/mongodb/MongoQueryRunner.ts", "    isReleased = false", method),
        ]:
            path = work / PKG / rel
            text = path.read_text()
            assert text.count(anchor) == 1, (rel, anchor)
            path.write_text(text.replace(anchor, anchor + insert, 1))
        return
    if task_id == "ts-bug-snakecase":
        path = work / PKG / "src/util/StringUtils.ts"
        path.write_text(path.read_text().replace('"$1$2")', '"$1_$2")', 1))
    elif task_id == "ts-rename-method":
        # Rename the declaration, then fix exactly the sites tsc reports.
        sys.path.insert(0, str(Path(__file__).resolve().parent))
        import ts_oracle
        ts_oracle.rename_declaration(work, "src/data-source/DataSource.ts", "DataSource", "getTreeRepository")
        path = work / PKG / "src/data-source/DataSource.ts"
        path.write_text(path.read_text().replace("getTreeRepository_Renamed", "treeRepositoryOf", 1))
        by_file: dict[str, list[tuple[int, int]]] = {}
        for rel, line, col, msg in ts_oracle.tsc_errors(work):
            if "'getTreeRepository'" in msg and "type 'DataSource'" in msg:
                by_file.setdefault(rel, []).append((line, col))
        for rel, spots in by_file.items():
            lines = (work / rel).read_text().split("\n")
            for line, col in sorted(spots, reverse=True):
                row = lines[line - 1]
                assert row[col - 1:col - 1 + len("getTreeRepository")] == "getTreeRepository", (rel, line, col)
                lines[line - 1] = row[:col - 1] + "treeRepositoryOf" + row[col - 1 + len("getTreeRepository"):]
            (work / rel).write_text("\n".join(lines))


def verify_answer_keys() -> int:
    """Re-derive every stored answer key from the TypeScript compiler."""
    import json
    import ts_oracle
    failures = 0
    sites = sorted({f"{s['path']}:{s['line']}" for s in ts_oracle.sites("src/metadata/RelationMetadata.ts", "RelationMetadata", "getEntityValue")})
    ok = sites == sorted(REFS_EXPECTED)
    print(f"answer key refs: {len(sites)} sites from tsc, {'ok' if ok else 'FAIL'}")
    failures += not ok
    found = ts_oracle.sites("src/metadata/RelationMetadata.ts", "RelationMetadata", "getEntityValue")
    work = ts_oracle.workspace()
    try:
        names = json.loads(ts_oracle.node_oracle(work, "callers", json.dumps(found)))
        impls = json.loads(ts_oracle.node_oracle(work, "impls", PKG + "/src/query-runner/QueryRunner.ts", "QueryRunner"))
        decl = (work / PKG / "src/query-runner/BaseQueryRunner.ts").read_text().split("\n")[332]
        override = "getCachedTable(" in (work / PKG / "src/driver/postgres/PostgresQueryRunner.ts").read_text().replace("this.getCachedTable(", "")
    finally:
        shutil.rmtree(work, ignore_errors=True)
    callers = sorted({v for k, v in names.items() if "/src/" in k})
    ok = callers == sorted(CALLERS_EXPECTED)
    print(f"answer key callers: {len(callers)} from the compiler, {'ok' if ok else 'FAIL'} {'' if ok else (callers, CALLERS_EXPECTED)}")
    failures += not ok
    ok = sorted(impls) == sorted(IMPL_EXPECTED)
    print(f"answer key impls: {len(impls)} from the compiler, {'ok' if ok else 'FAIL'} {'' if ok else impls}")
    failures += not ok
    ok = "getCachedTable(" in decl and not override
    print(f"answer key def: BaseQueryRunner.ts:333 = {decl.strip()!r}, no Postgres override: {not override}, {'ok' if ok else 'FAIL'}")
    failures += not ok
    return failures


def verify_tasks() -> int:
    import tempfile
    failures = verify_answer_keys()
    for task_id, task in TASKS.items():
        dest = Path(tempfile.mkdtemp(prefix="typeorm-verify-"))
        shutil.rmtree(dest)
        try:
            make_workspace(dest)
            for rel, before, after in mutations(task):
                path = dest / rel
                text = path.read_text()
                assert text.count(before) == 1, (task_id, rel)
                path.write_text(text.replace(before, after, 1))
            # compare_session commits AGENTS.md and the planted edit as the base.
            subprocess.run(["git", "add", "-A"], cwd=dest, capture_output=True)
            subprocess.run(["git", "-c", "user.name=b", "-c", "user.email=b@x", "commit", "-qm", "plant"], cwd=dest, capture_output=True)
            if task["kind"] == "answer":
                import json
                expected = task["expected"]
                keys = {"sites": "sites", "names": task.get("answer_key"), "location": None}
                if task["compare"] == "location":
                    right = json.dumps(expected)
                    wrong = json.dumps({"path": expected["path"], "line": expected["line"] + 1})
                else:
                    key = keys[task["compare"]]
                    right = json.dumps({key: expected})
                    wrong = json.dumps({key: expected[:-1] + ["Wrong.extra"]})
                good, bad = grade(task_id, dest, right)["passed"], grade(task_id, dest, wrong)["passed"]
                status = "ok" if good and not bad else "FAIL"
                print(f"{task_id}: right={good} wrong={bad} {status}")
                failures += status != "ok"
                continue
            before = grade(task_id, dest, "")["passed"]
            oracle_fix(task_id, dest)
            after = grade(task_id, dest, "")
            status = "ok" if not before and after["passed"] else "FAIL"
            print(f"{task_id}: before={before} after={after['passed']} {status} {after if status == 'FAIL' else ''}")
            failures += status != "ok"
        finally:
            shutil.rmtree(dest, ignore_errors=True)
    return failures


if __name__ == "__main__":
    if "--verify-tasks" in sys.argv:
        raise SystemExit(verify_tasks())
    raise SystemExit(__doc__)
