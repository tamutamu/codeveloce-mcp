#!/usr/bin/env python3
"""Compare Codex alone with Codex plus codeveloce-mcp on Hugo tasks.

The only difference between arms is the codeveloce MCP server. Both arms get
the same prompt, model, effort, and AGENTS.md. Logs stay outside the git repo.

Example:
  python3 docs/benchmarks/compare_mcp.py --verify-tasks
  python3 docs/benchmarks/compare_mcp.py --tasks bug-totalwords --reps 1
"""
from __future__ import annotations

import argparse
import csv
import json
import os
import re
import select
import shutil
import subprocess
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
HUGO = Path(os.environ.get("COMPARE_HUGO", Path.home() / "bench/hugo")).resolve()
HUGO_COMMIT = "6abdacad3f3fe944ea42177844469139e81feda6"
OUT = Path(os.environ.get("COMPARE_OUTPUT", Path.home() / ".local/share/codeveloce-ab/gpt-6-luna-max-v2")).resolve()
# Codex 0.144 rejects gpt-6-luna on this ChatGPT account. 0.169 advertises it.
CODEX = os.environ.get("COMPARE_CODEX") or str(Path.home() / ".codex/packages/app-server-daemon/releases/0.169.0-x86_64-unknown-linux-musl/bin/codex")
MCP = os.environ.get("COMPARE_MCP") or str(Path.home() / "bench/bin/codeveloce-mcp")
GO = os.environ.get("COMPARE_GO") or shutil.which("go") or "go"
MODEL = os.environ.get("COMPARE_MODEL", "gpt-6-luna")
EFFORT = os.environ.get("COMPARE_EFFORT", "max")
AGENTS = """# Work rules
Fix only what the task asks. Do not weaken or delete tests. Run the test command named in the task before you finish.
"""

# rename-method: Partition.GetOrCreate calls, and calls of the three other
# GetOrCreate methods, at HUGO_COMMIT. Checked by --verify-tasks.
METHOD_NEW_CALLS = 26
METHOD_OTHER_CALLS = 27

ABSURL_FILES = [
    "helpers/url_test.go",
    "hugolib/site.go",
    "hugolib/site_render.go",
    "tpl/urls/urls.go",
]

TASKS = {
    "bug-totalwords": {
        "kind": "test",
        "prompt": (
            "In this Hugo checkout, `go test ./helpers/ -count=1 -timeout 120s -run 'TestTotalWords$'` fails. "
            "Fix the production bug. Do not modify tests. Leave a one-line explanation of the cause."
        ),
        "test": [GO, "test", "./helpers/", "-count=1", "-timeout", "120s", "-run", "TestTotalWords$"],
        "frozen": ["helpers/content_test.go"],
        "prebuild": ["./helpers/"],
        "mutate": ("helpers/content.go", "if inWord && !wasInWord {", "if !inWord && wasInWord {"),
    },
    "bug-sanitize": {
        "kind": "test",
        "prompt": (
            "In this Hugo checkout, `go test ./common/paths/ -count=1 -timeout 120s -run 'TestSanitize$'` fails. "
            "Paths with spaces should still become hyphens. Fix the production bug. Do not modify tests."
        ),
        "test": [GO, "test", "./common/paths/", "-count=1", "-timeout", "120s", "-run", "TestSanitize$"],
        "frozen": ["common/paths/path_test.go"],
        "prebuild": ["./common/paths/"],
        "mutate": (
            "common/paths/path.go",
            "} else if len(target) > 0 && !wasHyphen && unicode.IsSpace(r) {",
            "} else if false && len(target) > 0 && !wasHyphen && unicode.IsSpace(r) {",
        ),
    },
    "feature-bytecount": {
        "kind": "test",
        "prompt": (
            "FormatByteCount prints small values as gigabytes. "
            "Make `go test ./helpers/ -count=1 -timeout 120s -run TestFormatByteCountExactBoundary` pass. "
            "1023 bytes is \"1023 B\" and exact powers of 1024 use KB, MB, or GB. "
            "The parameter is uint64, so a negation wraps. Do not weaken the new test."
        ),
        "test": [GO, "test", "./helpers/", "-count=1", "-timeout", "120s", "-run", "TestFormatByteCountExactBoundary"],
        "frozen": ["helpers/format_bytecount_test.go"],
        "prebuild": ["./helpers/"],
        "add": (
            "helpers/format_bytecount_test.go",
            """package helpers

import "testing"

func TestFormatByteCountExactBoundary(t *testing.T) {
	cases := []struct {
		n    uint64
		want string
	}{
		{1023, "1023 B"},
		{1024, "1.00 KB"},
		{1 << 20, "1.00 MB"},
		{1 << 30, "1.00 GB"},
	}
	for _, c := range cases {
		if got := FormatByteCount(c.n); got != c.want {
			t.Errorf("FormatByteCount(%d)=%q want %q", c.n, got, c.want)
		}
	}
}
""",
        ),
    },
    "feature-distinct": {
        "kind": "test",
        "prompt": (
            "Add helpers.DistinctCount, the number of distinct strings using the same rules as UniqueStrings. "
            "Empty strings count. nil and empty input return 0. "
            "Make `go test ./helpers/ -count=1 -timeout 120s -run TestDistinctCount` pass. Do not weaken the test."
        ),
        "test": [GO, "test", "./helpers/", "-count=1", "-timeout", "120s", "-run", "TestDistinctCount"],
        "frozen": ["helpers/distinct_count_test.go"],
        "prebuild": ["./helpers/"],
        "add": (
            "helpers/distinct_count_test.go",
            """package helpers

import "testing"

func TestDistinctCount(t *testing.T) {
	if got := DistinctCount([]string{"a", "b", "a", "", "b", ""}); got != 3 {
		t.Fatalf("got %d", got)
	}
	if got := DistinctCount(nil); got != 0 {
		t.Fatalf("nil got %d", got)
	}
	if got := DistinctCount([]string{}); got != 0 {
		t.Fatalf("empty got %d", got)
	}
}
""",
        ),
    },
    "rename-uniquestrings": {
        "kind": "rename",
        "prebuild": ["./helpers/", "./tpl/tplimpl/"],
        "prompt": (
            "Rename the function helpers.UniqueStrings to DistinctStrings everywhere it is the same declaration. "
            "Do not rename UniqueStringsReuse or UniqueStringsSorted. "
            "Update every real call site, including other packages and tests. "
            "`go test ./helpers/ -count=1 -timeout 180s` must pass."
        ),
    },
    "search-wordcount": {
        "kind": "test",
        "group": "search",
        "prompt": (
            "Body text is reporting a word count of zero for an ordinary sentence. "
            "The counter appears to increment on the gaps between words instead of on the words themselves. "
            "Fix the production code. Do not modify tests."
        ),
        "test": [GO, "test", "./helpers/", "-count=1", "-timeout", "120s", "-run", "TestTotalWords$"],
        "frozen": ["helpers/content_test.go"],
        "prebuild": ["./helpers/"],
        "mutate": ("helpers/content.go", "if inWord && !wasInWord {", "if !inWord && wasInWord {"),
    },
    "search-bytesize": {
        "kind": "test",
        "group": "search",
        "prompt": (
            "Memory statistics are shown in human-readable units, but a value of only a few kilobytes "
            "is displayed as a fraction of a gigabyte. Fix the production formatter. Do not add or change tests."
        ),
        "test": [GO, "test", "./helpers/", "-count=1", "-timeout", "120s", "-run", "TestByteSizeUnits$"],
        "frozen": [],
        "prebuild": ["./helpers/"],
        "hidden_test": (
            "helpers/byte_size_hidden_test.go",
            """package helpers

import "testing"

func TestByteSizeUnits(t *testing.T) {
	// The reported bug is that small values print as gigabytes.
	// Exact unit boundaries may stay in the lower unit.
	if got := FormatByteCount(1023); got != "1023 B" {
		t.Fatalf("1023=%q", got)
	}
	if got := FormatByteCount(2048); got != "2.00 KB" {
		t.Fatalf("2048=%q", got)
	}
	if got := FormatByteCount(3 << 20); got != "3.00 MB" {
		t.Fatalf("3MB=%q", got)
	}
	if got := FormatByteCount(3 << 30); got != "3.00 GB" {
		t.Fatalf("3GB=%q", got)
	}
}
""",
        ),
    },
    "rename-path-sanitize": {
        "kind": "rename-sanitize",
        "group": "search",
        "prebuild": ["./common/paths/", "./helpers/"],
        "prompt": (
            "Rename the function paths.Sanitize (defined in common/paths) to PathSanitize. "
            "Do not rename methods that merely share the name Sanitize. "
            "Update every real call, including tests. "
            "`go test ./common/paths/ ./helpers/ -count=1 -timeout 180s` must pass."
        ),
    },
    # 51 calls in 32 files across packages. hugofs.NewDefault shares the name and
    # sits next to a loggers call in hugolib/hugo_modules_test.go. Two calls are in
    # files behind the withdeploy build tag, which gopls does not load by default.
    # go vet type-checks test files without linking ~200 test binaries; the printf
    # check is off because commands/import.go already fails it at this commit.
    "rename-logger": {
        "kind": "rename-logger",
        "prebuild": ["./..."],
        "prompt": (
            "Rename the function NewDefault in common/loggers to NewDefaultLogger. "
            "Do not rename any other function named NewDefault. "
            "Update every real call, including tests and files behind build tags. "
            "`go vet -printf=false ./...` must pass."
        ),
    },
    # 26 calls in 12 files, among 53 `.GetOrCreate(` calls: three other types
    # declare a GetOrCreate method, and resources/resource_cache.go both declares
    # one and calls Partition's. Text cannot tell the receivers apart, and the Go
    # compiler stops after ten errors per package.
    "rename-method": {
        "kind": "rename-method",
        "prebuild": ["./..."],
        "prompt": (
            "Rename the method GetOrCreate of the generic type Partition in cache/dynacache to GetOrCompute. "
            "Other types also have a GetOrCreate method; leave them unchanged. "
            "Update every real call, including tests. "
            "`go vet -printf=false ./...` must pass."
        ),
    },
    # The same renames as a user would ask for them: the goal (everything still
    # compiles, tests included) without naming the command. Graded by the same
    # go vet run. Added 2026-12-09: with the command named, both arms spend
    # minutes in `go vet ./...` whatever the MCP offers.
    "rename-method-plain": {
        "kind": "rename-method",
        "prebuild": ["./..."],
        "prompt": (
            "Rename the method GetOrCreate of the generic type Partition in cache/dynacache to GetOrCompute. "
            "Other types also have a GetOrCreate method; leave them unchanged. "
            "Update every real call, including tests, and make sure everything still compiles, tests included."
        ),
    },
    "rename-logger-plain": {
        "kind": "rename-logger",
        "prebuild": ["./..."],
        "prompt": (
            "Rename the function NewDefault in common/loggers to NewDefaultLogger. "
            "Do not rename any other function named NewDefault. "
            "Update every real call, including tests and files behind build tags, "
            "and make sure everything still compiles, tests included."
        ),
    },
    "iface-filewatcher": {
        "kind": "iface",
        "group": "search",
        "prebuild": ["./watcher/filenotify/"],
        "prompt": (
            "File watchers need to identify which implementation is in use. "
            "Add Name() string to the FileWatcher interface. "
            "The fsnotify implementation returns \"fsnotify\" and the polling implementation returns \"poll\". "
            "Do not change Add, Remove, or Close."
        ),
    },
    "callers-sanitize": {
        "kind": "files",
        "group": "search",
        "prompt": (
            "List every repository-relative file that contains a call to the function paths.Sanitize "
            "(the function in common/paths, not a method that happens to be named Sanitize). "
            "Do not include the file that defines the function. Do not modify any file. "
            "Reply with only this JSON object, files sorted and unique: "
            '{"files":["path/one.go"]}'
        ),
        "files": ["common/paths/path_test.go", "helpers/path.go", "hugolib/content_map.go"],
    },
    "signature-firstupper": {
        "kind": "signature",
        "group": "search",
        "prebuild": ["./helpers/", "./tpl/strings/"],
        "prompt": (
            "helpers.FirstUpper currently capitalizes only the first character. "
            "Add a second bool parameter named all. When all is false, keep today's behavior. "
            "When all is true, capitalize the first letter of every word. "
            "Update every existing call so the project still builds. Do not change the results of existing tests."
        ),
    },
    "impact-absurl": {
        "kind": "files",
        "prompt": (
            "List every repository-relative file that contains a call to helpers.PathSpec.AbsURL "
            "(the method defined in helpers/url.go). Include calls through embedding, such as s.AbsURL. "
            "Do not include the definition file helpers/url.go, and do not include urls.Namespace.AbsURL except where it calls PathSpec.AbsURL. "
            "Do not modify any file. Reply with only this JSON object, files sorted and unique: "
            '{"files":["path/one.go"]}'
        ),
        "files": ABSURL_FILES,
    },
    # The expected answers below come from go/types over the whole module, not
    # from gopls, so the grader does not favour the LSP arm.
    "impl-permalinker": {
        "kind": "answer",
        "compare": "names",
        "answer_key": "types",
        "prompt": (
            "List every named type outside _test.go files that implements the interface Permalinker "
            "defined in hugolib/permalinker.go, either itself or as a pointer, including types that get "
            "the methods through embedded fields. Leave out interface types. Do not modify any file. "
            'Reply with only this JSON object, sorted: {"types":["pkg.Type"]} where pkg is the Go package name.'
        ),
        "expected": [
            "hugolib.pageData", "hugolib.pageForRenderHooks", "hugolib.pageForShortcode",
            "hugolib.pageHeadingsFiltered", "hugolib.pageOutput", "hugolib.pageState",
            "hugolib.pageWithOrdinal", "hugolib.pageWithWeight0", "hugolib.targetPathsHolder",
            "page.OutputFormat", "page.PageWithContext", "page.WeightedPage", "page.nopPage",
            "postpub.PostPublishResource", "resources.genericResource", "resources.imageResource",
            "resources.resourceAdapter",
        ],
    },
    "def-lang": {
        "kind": "answer",
        "compare": "location",
        "prompt": (
            "In hugolib/hugo_sites.go line 149, the expression s.Lang() is called. Which method declaration "
            "does this call run? Do not modify any file. Reply with only this JSON object: "
            '{"path":"repo/relative/file.go","line":N} where line is the line of that method\'s func declaration.'
        ),
        "expected": {"path": "hugolib/paths/paths.go", "line": 99},
    },
    # 26 call sites among many `.GetOrCreate(` hits. The declaration itself is
    # not an edit of a caller. Lines are gopls references at HUGO_COMMIT.
    "refs-getorcreate": {
        "kind": "answer",
        "compare": "sites",
        "prompt": (
            "List every call of the method GetOrCreate on the generic type Partition "
            "declared in cache/dynacache/dynacache.go, including tests. "
            "Other types also have a GetOrCreate method; leave those out. "
            "Do not include Partition's own declaration. Do not modify any file. "
            'Reply with only this JSON object, sorted: {"sites":["path/file.go:line"]}.'
        ),
        "expected": [
            "cache/dynacache/dynacache_test.go:109",
            "cache/dynacache/dynacache_test.go:113",
            "cache/dynacache/dynacache_test.go:119",
            "cache/dynacache/dynacache_test.go:125",
            "cache/dynacache/dynacache_test.go:180",
            "cache/dynacache/dynacache_test.go:204",
            "hugolib/content_map_page.go:349",
            "hugolib/content_map_page.go:420",
            "hugolib/content_map_page.go:457",
            "hugolib/content_map_page.go:558",
            "hugolib/hugo_sites.go:221",
            "hugolib/hugo_sites.go:238",
            "hugolib/page__content.go:457",
            "hugolib/page__content.go:530",
            "hugolib/page__content.go:682",
            "resources/image_cache.go:53",
            "resources/resource_cache.go:83",
            "resources/resource_cache.go:89",
            "resources/resource_cache.go:95",
            "resources/resource_factories/create/remote.go:189",
            "resources/transform.go:427",
            "tpl/openapi/openapi3/openapi3.go:61",
            "tpl/time/time.go:93",
            "tpl/transform/transform.go:273",
            "tpl/transform/unmarshal.go:134",
            "tpl/transform/unmarshal.go:74",
        ],
    },
    "callers-lang": {
        "kind": "answer",
        "compare": "names",
        "answer_key": "functions",
        "prompt": (
            "List every function or method outside _test.go files that directly calls the Lang method of "
            "paths.Paths (declared in hugolib/paths/paths.go), including calls through embedded fields. "
            "Other types also have a Lang method; leave those out. Do not modify any file. "
            'Reply with only this JSON object, sorted: {"functions":["pkg.Func"]} where pkg is the Go package '
            "name and a method is written pkg.Type.Method."
        ),
        "expected": [
            "helpers.NewPathSpecWithBaseBaseFsProvided", "hugolib.HugoSites.resolveSite", "hugolib.Site.Debug",
            "hugolib.newPageMap", "hugolib.pageMeta.Lang", "hugolib.pageRef.decodeRefArgs",
            "hugolib.sitePagesAssembler.addMissingRootSections", "hugolib.siteRefLinker.logNotFound",
            "paths.Paths.GetTargetLanguageBasePath", "resources.ImageCache.getOrCreate",
            "resources.genericResource.Key",
        ],
    },
    "hover-converter": {
        "kind": "answer",
        "compare": "type",
        "prompt": (
            "In hugolib/page__meta.go line 793, the variable cp is declared with :=. What is its static Go type? "
            'Do not modify any file. Reply with only this JSON object: {"type":"pkg.Type"} using the Go package '
            "name (add * for a pointer)."
        ),
        "expected": "converter.Provider",
    },
    "bug-pathparser": {
        "kind": "test",
        "prompt": (
            "In this Hugo checkout, `go test ./common/paths/ -count=1 -timeout 120s -run 'TestParse$'` fails. "
            "Fix the production bug. Do not modify tests."
        ),
        "test": [GO, "test", "./common/paths/", "-count=1", "-timeout", "120s", "-run", "TestParse$"],
        "frozen": ["common/paths/pathparser_test.go"],
        "prebuild": ["./common/paths/"],
        "mutate": (
            "common/paths/pathparser.go",
            "\treturn p.s[p.posContainerHigh:p.identifiersKnown[i].Low-1] + p.s[p.identifiersKnown[i].High:]",
            "\treturn p.s[p.posContainerHigh:p.identifiersKnown[i].Low] + p.s[p.identifiersKnown[i].High:]",
        ),
    },
    "diag-collections": {
        "kind": "test",
        "prompt": (
            "`go build ./tpl/collections/` fails after a bad edit. Fix the compile errors without changing "
            "behavior. Do not modify tests. `go test ./tpl/collections/ -count=1 -timeout 180s` must pass."
        ),
        "test": [GO, "test", "./tpl/collections/", "-count=1", "-timeout", "180s"],
        "frozen": ["tpl/collections/merge_test.go", "tpl/collections/where_test.go"],
        "prebuild": ["./tpl/collections/"],
        "mutate": [
            ("tpl/collections/where.go", "op = strings.TrimSpace(strings.ToLower(op))",
             "op = strings.TrimSpace(strings.ToLower(op), \" \")"),
            ("tpl/collections/merge.go", "kk = reflect.ValueOf(strings.ToLower(k.String()))",
             "kk = reflect.ValueOf(strings.ToLower(k))"),
        ],
    },
}


def mutations(task: dict) -> list[tuple[str, str, str]]:
    """A task plants one edit as a tuple or several as a list of tuples."""
    planted = task.get("mutate")
    if not planted:
        return []
    return list(planted) if isinstance(planted, list) else [planted]


def normalize_name(name: str) -> str:
    """"github.com/x/hugolib.(*Site).Debug" and "hugolib.Site.Debug" compare equal."""
    name = re.sub(r"[\s()*]", "", str(name))
    return name.rsplit("/", 1)[-1]


def short_name(name: str) -> str:
    """Hono.#addRoute, Hono.addRoute and #addRoute all name addRoute."""
    return normalize_name(name).rsplit(".", 1)[-1].lstrip("#")


def grade_names(task: dict, expected: list[str], optional: list[str], answer: str) -> dict:
    """Qualified and unqualified names both pass when the short name is unique.

    "basePath" and "Hono.basePath" are the same answer when no other expected
    name ends in basePath. When short names collide (TypeORM's three insert
    methods), the qualified Class.method is required, as those prompts ask.
    Optional names (class expressions) may be listed or omitted.
    """
    found = re.search(r"\{.*\}", answer, re.S)
    try:
        data = json.loads(found.group(0)) if found else None
    except json.JSONDecodeError:
        data = None
    if not isinstance(data, dict) or not isinstance(data.get(task["answer_key"]), list):
        return {"passed": False, "detail": "no JSON list", "expected": expected}
    got = [str(x) for x in data[task["answer_key"]]]
    shorts = [short_name(name) for name in expected + optional]
    lenient = len(shorts) == len(set(shorts))

    def same(answer_name: str, key: str) -> bool:
        if normalize_name(answer_name) == normalize_name(key):
            return True
        return lenient and short_name(answer_name) == short_name(key)

    missing = [name for name in expected if not any(same(g, name) for g in got)]
    extra = [g for g in got if not any(same(g, name) for name in expected + optional)]
    # Short names count as duplicates only when they are the matching key;
    # ClosureSubjectExecutor.insert and NestedSetSubjectExecutor.insert differ.
    keyed = [short_name(g) if lenient else normalize_name(g) for g in got]
    duplicates = len(set(keyed)) != len(keyed)
    return {"passed": not missing and not extra and not duplicates,
            "missing": missing, "extra": extra, "expected": expected, "optional": optional}


def normalize_type(name: str) -> str:
    name = re.sub(r"\s", "", str(name))
    pointer = name.startswith("*")
    name = name.lstrip("*").rsplit("/", 1)[-1]
    return ("*" if pointer else "") + name


def grade_answer(task: dict, answer: str) -> dict:
    found = re.search(r"\{.*\}", answer, re.S)
    try:
        data = json.loads(found.group(0)) if found else None
    except json.JSONDecodeError:
        data = None
    if not isinstance(data, dict):
        return {"passed": False, "detail": "no JSON object"}
    compare, expected = task["compare"], task["expected"]
    if compare == "names":
        got = data.get(task["answer_key"])
        if not isinstance(got, list):
            return {"passed": False, "got": got}
        names = [normalize_name(x) for x in got]
        want = sorted(normalize_name(x) for x in expected)
        missing = sorted(set(want) - set(names))
        extra = sorted(set(names) - set(want))
        return {"passed": not missing and not extra and len(names) == len(set(names)), "missing": missing, "extra": extra}
    if compare == "location":
        path = str(data.get("path", "")).strip().lstrip("./")
        try:
            line = int(data.get("line"))
        except (TypeError, ValueError):
            line = None
        return {"passed": path == expected["path"] and line == expected["line"], "got": {"path": path, "line": line}}
    if compare == "sites":
        got = data.get("sites")
        if not isinstance(got, list):
            return {"passed": False, "got": got}
        sites = [str(x).strip().lstrip("./") for x in got]
        want = sorted(str(x).strip() for x in expected)
        missing = sorted(set(want) - set(sites))
        extra = sorted(set(sites) - set(want))
        return {"passed": not missing and not extra and len(sites) == len(set(sites)), "missing": missing, "extra": extra}
    if compare == "type":
        got = normalize_type(data.get("type", ""))
        return {"passed": got == normalize_type(expected), "got": got}
    raise RuntimeError(compare)


def run(cmd: list[str], cwd: Path, timeout: int = 180, env: dict | None = None) -> subprocess.CompletedProcess:
    return subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True, timeout=timeout)


def prepare(task_id: str, dest: Path) -> str:
    if dest.exists():
        raise RuntimeError(f"refuse to overwrite {dest}")
    head = run(["git", "rev-parse", "HEAD"], HUGO).stdout.strip()
    if head != HUGO_COMMIT:
        raise RuntimeError(f"hugo is {head}, want {HUGO_COMMIT}")
    proc = run(["git", "clone", "--local", "--quiet", str(HUGO), str(dest)], HUGO, timeout=120)
    if proc.returncode:
        raise RuntimeError(proc.stderr[-500:])
    task = TASKS[task_id]
    for rel, before, after in mutations(task):
        path = dest / rel
        text = path.read_text()
        if text.count(before) != 1:
            raise RuntimeError(f"mutation not unique in {rel}: {text.count(before)}")
        path.write_text(text.replace(before, after, 1))
    if "add" in task:
        rel, contents = task["add"]
        path = dest / rel
        path.write_text(contents)
    (dest / "AGENTS.md").write_text(AGENTS)
    env = os.environ.copy()
    env.update(GIT_AUTHOR_DATE="2000-01-01T00:00:00+00:00", GIT_COMMITTER_DATE="2000-01-01T00:00:00+00:00")
    for cmd in (
        ["git", "add", "-A"],
        ["git", "-c", "user.name=Benchmark", "-c", "user.email=bench@example.invalid", "commit", "-qm", "task baseline"],
    ):
        proc = subprocess.run(cmd, cwd=dest, env=env, capture_output=True, text=True, timeout=120)
        if proc.returncode:
            raise RuntimeError(proc.stderr[-500:])
    tree = run(["git", "rev-parse", "HEAD^{tree}"], dest).stdout.strip()
    return tree


def unchanged(work: Path, rels: list[str]) -> bool:
    proc = run(["git", "diff", "--name-only", "HEAD", "--"], work)
    if proc.returncode:
        return False
    changed = set(proc.stdout.splitlines())
    return not (changed & set(rels))


def word_count(work: Path, word: str) -> int:
    total = 0
    pattern = re.compile(rf"\b{re.escape(word)}\b")
    for path in work.rglob("*.go"):
        if ".git" in path.parts:
            continue
        total += len(pattern.findall(path.read_text(errors="replace")))
    return total


def go_env(cache: Path) -> dict:
    """Keep the Go build cache outside the trial so the agent does not try to clean it up."""
    cache.mkdir(parents=True, exist_ok=True)
    (cache / "tmp").mkdir(exist_ok=True)
    env = os.environ.copy()
    env["GOCACHE"] = str(cache)
    env["GOTMPDIR"] = str(cache / "tmp")
    env["GOFLAGS"] = "-mod=readonly"
    return env


def prebuild(task_id: str, work: Path, env: dict) -> None:
    packages = TASKS[task_id].get("prebuild", [])
    for pkg in packages:
        # Build the library only. A planted failing test must not abort the trial,
        # and the build cache stays outside the workspace the agent can see.
        proc = run([GO, "build", pkg], work, timeout=900, env=env)
        if proc.returncode:
            raise RuntimeError(f"prebuild {pkg} failed: {(proc.stdout + proc.stderr)[-400:]}")


def grade(task_id: str, work: Path, answer: str, cache: Path | None = None) -> dict:
    task = TASKS[task_id]
    kind = task["kind"]
    env = go_env(cache or (OUT / "gocache" / "grade" / task_id))
    hidden = task.get("hidden_test")
    if hidden:
        (work / hidden[0]).write_text(hidden[1])
    if kind == "test":
        try:
            proc = run(task["test"], work, timeout=200, env=env)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "test timeout"}
        frozen_ok = unchanged(work, task["frozen"])
        return {"passed": proc.returncode == 0 and frozen_ok, "frozen_ok": frozen_ok, "exit": proc.returncode, "tail": (proc.stdout + proc.stderr)[-400:]}
    if kind == "rename":
        try:
            test = run([GO, "test", "./helpers/", "-count=1", "-timeout", "180s"], work, timeout=200, env=env)
            compile = run([GO, "test", "./tpl/tplimpl/", "-count=1", "-timeout", "180s", "-run", "^$"], work, timeout=220, env=env)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "test timeout"}
        old = word_count(work, "UniqueStrings")
        new = word_count(work, "DistinctStrings")
        reuse = word_count(work, "UniqueStringsReuse")
        ok = test.returncode == 0 and compile.returncode == 0 and old == 0 and new >= 4 and reuse > 0
        return {"passed": ok, "old": old, "new": new, "reuse": reuse, "test_exit": test.returncode, "compile_exit": compile.returncode}
    if kind == "files":
        dirty = run(["git", "status", "--porcelain"], work).stdout.strip()
        found = re.search(r"\{.*\}", answer, re.S)
        try:
            files = json.loads(found.group(0)).get("files") if found else None
        except json.JSONDecodeError:
            files = None
        expected = task["files"]
        ok = dirty == "" and isinstance(files, list) and sorted(files) == sorted(expected) and len(files) == len(set(files))
        return {"passed": ok, "dirty": dirty[:200], "files": files, "expected": expected}
    if kind == "rename-sanitize":
        try:
            test = run([GO, "test", "./common/paths/", "./helpers/", "-count=1", "-timeout", "180s"], work, timeout=200, env=env)
            compile = run([GO, "test", "./hugolib/", "-count=1", "-timeout", "300s", "-run", "^$"], work, timeout=320, env=env)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "test timeout"}
        definition = (work / "common/paths/path.go").read_text()
        method = (work / "resources/page/page_paths.go").read_text()
        old_calls = sum(path.read_text(errors="replace").count("paths.Sanitize(") for path in work.rglob("*.go") if ".git" not in path.parts)
        new_calls = sum(path.read_text(errors="replace").count("paths.PathSanitize(") for path in work.rglob("*.go") if ".git" not in path.parts)
        ok = (test.returncode == 0 and compile.returncode == 0 and "func PathSanitize(" in definition
              and "func Sanitize(" not in definition and "func (p *pagePathBuilder) Sanitize()" in method
              and old_calls == 0 and new_calls >= 2)
        return {"passed": ok, "test_exit": test.returncode, "compile_exit": compile.returncode, "old_calls": old_calls, "new_calls": new_calls}
    if kind == "rename-logger":
        try:
            compile = run([GO, "vet", "-printf=false", "./..."], work, timeout=900, env=env)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "compile timeout"}
        # deploy needs modules that are not in the offline cache, so its tagged
        # files are checked as text: every call there must use the new name too.
        sources = [p for p in work.rglob("*.go") if ".git" not in p.parts]
        text = {p: p.read_text(errors="replace") for p in sources}
        old_calls = sum(len(re.findall(r"\bloggers\.NewDefault\(", t)) for t in text.values())
        new_calls = sum(t.count("loggers.NewDefaultLogger(") for t in text.values())
        logger = (work / "common/loggers/logger.go").read_text()
        fs = (work / "hugofs/fs.go").read_text()
        other_calls = sum(t.count("hugofs.NewDefault(") for t in text.values())
        fs_test = (work / "hugofs/fs_test.go").read_text()
        deploy_new = sum(text[p].count("loggers.NewDefaultLogger(") for p in sources if p.parts[-2] == "deploy")
        ok = (compile.returncode == 0 and "func NewDefaultLogger() Logger {" in logger and "func NewDefault() Logger" not in logger
              and "func NewDefault(cfg config.Provider) *Fs {" in fs and other_calls == 2 and "NewDefault(v)" in fs_test
              and old_calls == 0 and new_calls == 51 and deploy_new == 2)
        return {"passed": ok, "compile_exit": compile.returncode, "compile_tail": (compile.stdout + compile.stderr)[-300:],
                "old_calls": old_calls, "new_calls": new_calls, "other_calls": other_calls, "deploy_new": deploy_new}
    if kind == "rename-method":
        try:
            compile = run([GO, "vet", "-printf=false", "./..."], work, timeout=900, env=env)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "compile timeout"}
        text = [p.read_text(errors="replace") for p in work.rglob("*.go") if ".git" not in p.parts]
        new_calls = sum(t.count(".GetOrCompute(") for t in text)
        old_calls = sum(t.count(".GetOrCreate(") for t in text)
        kept = {
            "cache/filecache/filecache.go": "func (c *Cache) GetOrCreate(id string,",
            "common/maps/cache.go": "func (c *Cache[K, T]) GetOrCreate(key K,",
            "resources/resource_cache.go": "func (c *ResourceCache) GetOrCreate(key string,",
        }
        kept_ok = all(sig in (work / rel).read_text() for rel, sig in kept.items())
        partition = (work / "cache/dynacache/dynacache.go").read_text()
        ok = (compile.returncode == 0 and kept_ok and "func (p *Partition[K, V]) GetOrCompute(key K," in partition
              and "func (p *Partition[K, V]) GetOrCreate(" not in partition
              and new_calls == METHOD_NEW_CALLS and old_calls == METHOD_OTHER_CALLS)
        return {"passed": ok, "compile_exit": compile.returncode, "compile_tail": (compile.stdout + compile.stderr)[-300:],
                "new_calls": new_calls, "old_calls": old_calls, "kept_ok": kept_ok}
    if kind == "iface":
        try:
            test = run([GO, "test", "./watcher/filenotify/", "-count=1", "-timeout", "120s"], work, timeout=150, env=env)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "test timeout"}
        interface = (work / "watcher/filenotify/filenotify.go").read_text()
        fsnotify = (work / "watcher/filenotify/fsnotify.go").read_text()
        poller = (work / "watcher/filenotify/poller.go").read_text()
        ok = (test.returncode == 0 and "Name() string" in interface
              and 'return "fsnotify"' in fsnotify and 'return "poll"' in poller)
        return {"passed": ok, "exit": test.returncode}
    if kind == "signature":
        hidden_rel, hidden_body = (
            "helpers/firstupper_hidden_test.go",
            """package helpers

import "testing"

func TestFirstUpperAllWords(t *testing.T) {
	if got := FirstUpper("foo bar", true); got != "Foo Bar" {
		t.Fatalf("all got %q", got)
	}
	if got := FirstUpper("foo bar", false); got != "Foo bar" {
		t.Fatalf("first got %q", got)
	}
}
""",
        )
        (work / hidden_rel).write_text(hidden_body)
        try:
            test = run([GO, "test", "./helpers/", "-count=1", "-timeout", "180s"], work, timeout=200, env=env)
            compile = run([GO, "test", "./tpl/strings/", "-count=1", "-timeout", "180s", "-run", "^$"], work, timeout=200, env=env)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "test timeout"}
        signature = "func FirstUpper(s string, all bool)" in (work / "helpers/general.go").read_text()
        ok = test.returncode == 0 and compile.returncode == 0 and signature
        return {"passed": ok, "test_exit": test.returncode, "compile_exit": compile.returncode, "signature": signature}
    if kind == "answer":
        dirty = run(["git", "status", "--porcelain"], work).stdout.strip()
        result = grade_answer(task, answer)
        result["dirty"] = dirty[:200]
        result["passed"] = result["passed"] and dirty == ""
        return result
    raise RuntimeError(task_id)


def oracle_fix(task_id: str, work: Path) -> None:
    """Undo the planted fault so --verify-tasks can prove the grader accepts a real fix."""
    if task_id == "bug-totalwords":
        path = work / "helpers/content.go"
        path.write_text(path.read_text().replace("if !inWord && wasInWord {", "if inWord && !wasInWord {", 1))
    elif task_id == "bug-sanitize":
        path = work / "common/paths/path.go"
        path.write_text(path.read_text().replace("} else if false && len(target)", "} else if len(target)", 1))
    elif task_id == "feature-bytecount":
        path = work / "helpers/general.go"
        path.write_text(path.read_text().replace(
            """	switch {
	case bc > Gigabyte || -bc > Gigabyte:
		return fmt.Sprintf("%.2f GB", float64(bc)/Gigabyte)
	case bc > Megabyte || -bc > Megabyte:
		return fmt.Sprintf("%.2f MB", float64(bc)/Megabyte)
	case bc > Kilobyte || -bc > Kilobyte:
		return fmt.Sprintf("%.2f KB", float64(bc)/Kilobyte)
	}""",
            """	switch {
	case bc >= Gigabyte:
		return fmt.Sprintf("%.2f GB", float64(bc)/Gigabyte)
	case bc >= Megabyte:
		return fmt.Sprintf("%.2f MB", float64(bc)/Megabyte)
	case bc >= Kilobyte:
		return fmt.Sprintf("%.2f KB", float64(bc)/Kilobyte)
	}""",
            1,
        ))
    elif task_id == "feature-distinct":
        path = work / "helpers/general.go"
        path.write_text(path.read_text().replace(
            "// UniqueStrings returns a new slice with any duplicates removed.\n",
            "func DistinctCount(s []string) int {\n\treturn len(UniqueStrings(s))\n}\n\n// UniqueStrings returns a new slice with any duplicates removed.\n",
            1,
        ))
    elif task_id == "search-wordcount":
        oracle_fix("bug-totalwords", work)
    elif task_id == "search-bytesize":
        oracle_fix("feature-bytecount", work)
    elif task_id == "rename-path-sanitize":
        for rel, before, after in (
            ("common/paths/path.go", "func Sanitize(", "func PathSanitize("),
            ("common/paths/path_test.go", "c.Assert(Sanitize(", "c.Assert(PathSanitize("),
            ("common/paths/path_test.go", "got := Sanitize(", "got := PathSanitize("),
            ("helpers/path.go", "paths.Sanitize(", "paths.PathSanitize("),
            ("hugolib/content_map.go", "paths.Sanitize(", "paths.PathSanitize("),
        ):
            path = work / rel
            text = path.read_text()
            if text.count(before) < 1:
                raise RuntimeError(f"oracle replacement missing in {rel}: {before}")
            path.write_text(text.replace(before, after))
    elif task_id == "rename-logger":
        logger = work / "common/loggers/logger.go"
        logger.write_text(logger.read_text().replace("func NewDefault() Logger {", "func NewDefaultLogger() Logger {", 1))
        for path in work.rglob("*.go"):
            if ".git" in path.parts:
                continue
            text = path.read_text(errors="replace")
            if "loggers.NewDefault(" in text:
                path.write_text(text.replace("loggers.NewDefault(", "loggers.NewDefaultLogger("))
    elif task_id == "rename-method":
        # The expected edit set is checked by the grader's counts and go vet, not
        # by trusting gopls: a wrong oracle would fail its own verification.
        proc = run(["gopls", "rename", "-w", "cache/dynacache/dynacache.go:398:29", "GetOrCompute"], work, timeout=600,
                   env={**os.environ, "GOFLAGS": "-mod=readonly"})
        if proc.returncode:
            raise RuntimeError(f"oracle rename failed: {proc.stderr[-400:]}")
    elif task_id == "iface-filewatcher":
        iface = work / "watcher/filenotify/filenotify.go"
        iface.write_text(iface.read_text().replace("\tClose() error\n}", "\tClose() error\n\tName() string\n}"))
        fsnotify = work / "watcher/filenotify/fsnotify.go"
        fsnotify.write_text(fsnotify.read_text() + '\nfunc (w *fsNotifyWatcher) Name() string { return "fsnotify" }\n')
        poller = work / "watcher/filenotify/poller.go"
        poller.write_text(poller.read_text() + '\nfunc (w *filePoller) Name() string { return "poll" }\n')
    elif task_id == "signature-firstupper":
        path = work / "helpers/general.go"
        path.write_text(path.read_text().replace(
            """func FirstUpper(s string) string {
	if s == "" {
		return ""
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}""",
            """func FirstUpper(s string, all bool) string {
	if s == "" {
		return ""
	}
	if all {
		parts := strings.Fields(s)
		for i, part := range parts {
			r, n := utf8.DecodeRuneInString(part)
			parts[i] = string(unicode.ToUpper(r)) + part[n:]
		}
		return strings.Join(parts, " ")
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}""",
            1,
        ))
        for rel, before, after in (
            ("helpers/general.go", "return FirstUpper", "return func(s string) string { return FirstUpper(s, false) }"),
            ("helpers/general_test.go", "helpers.FirstUpper(this.in)", "helpers.FirstUpper(this.in, false)"),
            ("tpl/strings/strings.go", "helpers.FirstUpper(ss)", "helpers.FirstUpper(ss, false)"),
        ):
            file = work / rel
            file.write_text(file.read_text().replace(before, after, 1))
    elif task_id in ("bug-pathparser", "diag-collections"):
        for rel, before, after in mutations(TASKS[task_id]):
            file = work / rel
            file.write_text(file.read_text().replace(after, before, 1))
    else:
        raise RuntimeError(task_id)


# A wrong answer per answer task: what a plain rg search for the name tends to give.
WRONG_ANSWERS = {
    "impl-permalinker": '{"types":["page.OutputFormat","page.nopPage","postpub.PostPublishResource","resources.genericResource","resources.resourceAdapter"]}',
    "def-lang": '{"path":"hugolib/page__meta.go","line":136}',
    "callers-lang": '{"functions":["hugolib.HugoSites.resolveSite","hugolib.Site.Debug"]}',
    "refs-getorcreate": '{"sites":["cache/filecache/filecache.go:198","resources/resource_cache.go:83"]}',
    "hover-converter": '{"type":"*converter.Provider"}',
}
RIGHT_ANSWERS = {
    "impl-permalinker": json.dumps({"types": ["(*github.com/gohugoio/hugo/hugolib.pageState)" if x == "hugolib.pageState" else x
                                              for x in TASKS["impl-permalinker"]["expected"]]}),
    "def-lang": '{"path":"hugolib/paths/paths.go","line":99}',
    "callers-lang": json.dumps({"functions": ["hugolib.(*Site).Debug" if x == "hugolib.Site.Debug" else x
                                              for x in TASKS["callers-lang"]["expected"]]}),
    "refs-getorcreate": json.dumps({"sites": TASKS["refs-getorcreate"]["expected"]}),
    "hover-converter": '{"type":"github.com/gohugoio/hugo/markup/converter.Provider"}',
}


def verify_answer_tasks(base: Path) -> None:
    for task_id in WRONG_ANSWERS:
        work = base / task_id
        prepare(task_id, work)
        good = grade(task_id, work, RIGHT_ANSWERS[task_id])
        bad = grade(task_id, work, WRONG_ANSWERS[task_id])
        if not good["passed"] or bad["passed"]:
            raise SystemExit(f"{task_id} grader failed: good={good} bad={bad}")
        (work / "README.md").write_text("changed\n")
        dirty = grade(task_id, work, RIGHT_ANSWERS[task_id])
        if dirty["passed"]:
            raise SystemExit(f"{task_id} accepted an answer from a modified tree")
        print(f"verified {task_id}")


def verify_tasks() -> None:
    base = OUT / "verify-tasks"
    if base.exists():
        shutil.rmtree(base)
    base.mkdir(parents=True)
    only = [x for x in os.environ.get("VERIFY_ONLY", "").split(",") if x]
    if not only or any(x in WRONG_ANSWERS for x in only):
        verify_answer_tasks(base)
    for task_id in ("bug-totalwords", "bug-sanitize", "feature-bytecount", "feature-distinct",
                     "search-wordcount", "search-bytesize", "rename-path-sanitize", "rename-logger", "rename-method",
                     "iface-filewatcher", "signature-firstupper",
                     "bug-pathparser", "diag-collections"):
        if only and task_id not in only:
            continue
        work = base / task_id
        prepare(task_id, work)
        broken = grade(task_id, work, "")
        if broken["passed"]:
            raise SystemExit(f"{task_id} passed before the fix: {broken}")
        oracle_fix(task_id, work)
        fixed = grade(task_id, work, "")
        if not fixed["passed"]:
            raise SystemExit(f"{task_id} failed after the oracle fix: {fixed}")
        print(f"verified {task_id}")
    callers = base / "callers-sanitize"
    prepare("callers-sanitize", callers)
    good = grade("callers-sanitize", callers, '{"files":["common/paths/path_test.go","helpers/path.go","hugolib/content_map.go"]}')
    bad = grade("callers-sanitize", callers, '{"files":["common/paths/path.go"]}')
    if not good["passed"] or bad["passed"]:
        raise SystemExit(f"callers-sanitize grader failed: good={good} bad={bad}")
    print("verified callers-sanitize")
    print("task graders ok")


def event_metrics(events: list[dict]) -> dict:
    token: dict = {}
    calls = []
    answer = ""
    for event in events:
        method = event.get("method")
        if method == "thread/tokenUsage/updated":
            token = event.get("params", {}).get("tokenUsage", {}).get("total", {}) or token
        item = event.get("params", {}).get("item", {})
        if method == "item/completed" and item.get("type") == "mcpToolCall":
            content = (item.get("result") or {}).get("content") or []
            text = content[0].get("text", "") if content else ""
            calls.append({"tool": item.get("tool"), "bytes": len(text.encode())})
        if method == "item/completed" and item.get("type") == "agentMessage":
            answer = str(item.get("text") or answer)
    total = int(token.get("inputTokens") or 0)
    cached = int(token.get("cachedInputTokens") or 0)
    return {
        "input_tokens": total,
        "cached_input_tokens": cached,
        "noncached_input_tokens": total - cached,
        "output_tokens": int(token.get("outputTokens") or 0),
        "mcp_calls": calls,
        "model_requests": sum(1 for event in events if event.get("method") == "thread/tokenUsage/updated"),
        "answer": answer,
    }


def execute(task_id: str, work: Path, arm: str, log_dir: Path, timeout: int, env: dict) -> dict:
    log_dir.mkdir(parents=True, exist_ok=True)
    trace_path = log_dir / "trace.jsonl"
    err_path = log_dir / "stderr.txt"
    command = [CODEX, "app-server", "--stdio",
               "-c", "sandbox_workspace_write.network_access=false",
               "-c", f'model_reasoning_effort="{EFFORT}"']
    if arm == "mcp":
        command += [
            "-c", f'mcp_servers.codeveloce.command="{MCP}"',
            "-c", 'mcp_servers.codeveloce.args=["--workspace","' + str(work) + '","--result-format","readable"]',
            # Shell edits are already allowed. Approve the rename tool the same way,
            # otherwise apply=true is rejected and the agent edits by hand.
            "-c", 'mcp_servers.codeveloce.default_tools_approval_mode="approve"',
        ]
    started = time.monotonic()
    status = "error"
    with trace_path.open("w") as trace, err_path.open("w") as errs:
        proc = subprocess.Popen(command, cwd=work, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=errs, bufsize=0)
        rid = 0

        def send(method: str, params: dict | None = None, notification: bool = False) -> int:
            nonlocal rid
            rid += 1
            packet: dict = {"jsonrpc": "2.0", "method": method}
            if not notification:
                packet["id"] = rid
            if params is not None:
                packet["params"] = params
            assert proc.stdin is not None
            proc.stdin.write((json.dumps(packet) + "\n").encode())
            proc.stdin.flush()
            return rid

        def recv(deadline: float) -> dict:
            while time.monotonic() < deadline:
                if proc.poll() is not None:
                    raise RuntimeError(f"codex exited {proc.returncode}")
                ready, _, _ = select.select([proc.stdout], [], [], 0.5)
                if not ready:
                    continue
                assert proc.stdout is not None
                line = proc.stdout.readline()
                if not line:
                    raise RuntimeError("codex pipe closed")
                try:
                    event = json.loads(line)
                except json.JSONDecodeError:
                    continue
                trace.write(json.dumps({"event": event}) + "\n")
                trace.flush()
                method = event.get("method", "")
                if "id" in event and method == "mcpServer/elicitation/request":
                    result = {"action": "accept", "content": {}}
                    proc.stdin.write((json.dumps({"jsonrpc": "2.0", "id": event["id"], "result": result}) + "\n").encode())
                    proc.stdin.flush()
                elif "id" in event and str(method).endswith("requestApproval"):
                    proc.stdin.write((json.dumps({"jsonrpc": "2.0", "id": event["id"], "result": {"decision": "decline"}}) + "\n").encode())
                    proc.stdin.flush()
                return event
            raise TimeoutError("app-server event timed out")

        def wait_id(request_id: int, deadline: float) -> dict:
            for _ in range(5000):
                event = recv(deadline)
                if event.get("id") == request_id:
                    if event.get("error"):
                        raise RuntimeError(str(event["error"])[:600])
                    return event.get("result") or {}
            raise TimeoutError("response not found")

        duration = 0.0
        try:
            deadline = time.monotonic() + timeout
            wait_id(send("initialize", {"clientInfo": {"name": "compare-mcp", "version": "1"}}), deadline)
            send("initialized", notification=True)
            reply = wait_id(send("thread/start", {
                "cwd": str(work), "model": MODEL, "ephemeral": True,
                "approvalPolicy": "never", "sandbox": "workspace-write",
            }), deadline)
            thread = reply["thread"]["id"]
            turn = wait_id(send("turn/start", {
                "threadId": thread,
                "input": [{"type": "text", "text": TASKS[task_id]["prompt"]}],
                "effort": EFFORT,
            }), deadline)
            task_turn = turn["turn"]["id"]
            begin = time.monotonic()
            deadline = time.monotonic() + timeout
            status = "timeout"
            for _ in range(20000):
                event = recv(deadline)
                turn_info = event.get("params", {}).get("turn", {})
                if turn_info.get("id") != task_turn:
                    continue
                if event.get("method") == "turn/completed":
                    status = turn_info.get("status") or "completed"
                    break
                if event.get("method") == "turn/failed":
                    status = "failed"
                    break
            duration = round(time.monotonic() - begin, 3)
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=4)
            except subprocess.TimeoutExpired:
                proc.kill()
    events = []
    for line in trace_path.read_text().splitlines():
        try:
            events.append(json.loads(line)["event"])
        except (json.JSONDecodeError, KeyError):
            continue
    metrics = event_metrics(events)
    metrics.update({"status": status, "seconds": duration, "wall_seconds": round(time.monotonic() - started, 3)})
    return metrics


def append_row(path: Path, row: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    new = not path.exists()
    with path.open("a", newline="") as handle:
        writer = csv.DictWriter(handle, fieldnames=list(row))
        if new:
            writer.writeheader()
        writer.writerow(row)


def already(path: Path, task_id: str, arm: str, rep: int) -> bool:
    if not path.exists():
        return False
    with path.open() as handle:
        for row in csv.DictReader(handle):
            if row["task"] == task_id and row["arm"] == arm and row["rep"] == str(rep):
                return True
    return False


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--tasks", default=",".join(TASKS))
    parser.add_argument("--reps", type=int, default=5)
    parser.add_argument("--arms", default="baseline,mcp")
    parser.add_argument("--timeout", type=int, default=600)
    parser.add_argument("--verify-tasks", action="store_true")
    args = parser.parse_args()
    if args.verify_tasks:
        verify_tasks()
        return
    if not CODEX or not Path(MCP).is_file():
        parser.error(f"need codex and MCP binary, got codex={CODEX!r} mcp={MCP!r}")
    tasks = args.tasks.split(",")
    arms = args.arms.split(",")
    unknown = [task for task in tasks if task not in TASKS]
    if unknown:
        parser.error(f"unknown tasks {unknown}")
    csv_path = OUT / "results.csv"
    for task_id in tasks:
        trees = []
        for rep in range(1, args.reps + 1):
            for arm in arms:
                if already(csv_path, task_id, arm, rep):
                    print(f"skip {task_id} {arm} {rep}")
                    continue
                work = OUT / "work" / task_id / f"{arm}-{rep}"
                if work.exists():
                    shutil.rmtree(work)
                tree = prepare(task_id, work)
                trees.append(tree)
                trial_cache = OUT / "gocache" / f"{task_id}-{arm}-{rep}"
                prebuild(task_id, work, go_env(trial_cache))
                print(f"run {task_id} {arm} rep {rep}", flush=True)
                try:
                    log_dir = OUT / "logs" / task_id / f"{arm}-{rep}"
                    result = execute(task_id, work, arm, log_dir, args.timeout, go_env(trial_cache))
                    graded = grade(task_id, work, result.get("answer", ""), trial_cache)
                    error = ""
                except Exception as exc:  # noqa: BLE001 - keep the batch going and record the failure
                    result = {"status": "error", "seconds": 0, "input_tokens": 0, "cached_input_tokens": 0, "noncached_input_tokens": 0, "output_tokens": 0, "mcp_calls": [], "model_requests": 0}
                    graded = {"passed": False}
                    error = str(exc)[:300]
                row = {
                    "task": task_id, "rep": rep, "arm": arm, "status": result["status"],
                    "passed": graded["passed"], "seconds": result["seconds"],
                    "input_tokens": result["input_tokens"], "cached_input_tokens": result["cached_input_tokens"],
                    "noncached_input_tokens": result["noncached_input_tokens"], "output_tokens": result["output_tokens"],
                    "mcp_calls": len(result["mcp_calls"]), "model_requests": result.get("model_requests", 0),
                    "tree": tree, "model": MODEL, "effort": EFFORT,
                    "error": error,
                }
                append_row(csv_path, row)
                (OUT / "logs" / task_id / f"{arm}-{rep}" / "grade.json").write_text(json.dumps(graded, ensure_ascii=False, indent=2))
                print(json.dumps(row), flush=True)
        if len(set(trees)) > 1:
            raise SystemExit(f"tree hash drifted for {task_id}: {set(trees)}")


if __name__ == "__main__":
    main()
