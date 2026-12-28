"""Python tasks on FastAPI for compare_claude.py (COMPARE_CORPUS=fastapi).

FastAPI declares several names twice: `SecurityBase` is a class in
fastapi/security/base.py and an unrelated OpenAPI model in
fastapi/openapi/models.py; `make_not_authenticated_error` is a method of four
security classes. The tasks ask about one of them, so a text search has to be
sorted by hand.

Answer keys are written out below and re-derived with Python's `ast` module,
never with codeveloce or Pyright:

  python3 docs/benchmarks/fastapi_tasks.py --verify

Setup (the venv holds FastAPI's test dependencies, not FastAPI itself):

  git clone https://github.com/fastapi/fastapi ~/bench/fastapi
  git -C ~/bench/fastapi checkout db70c3c1a3369c2a0ae26ceb92239abaf305e17b
  uv venv ~/bench/fastapi-venv --python 3.12
  uv pip install --python ~/bench/fastapi-venv/bin/python "starlette>=1.6.0" "anyio>=4.1.0" \
      "pydantic>=2.9.0" "typing-extensions>=4.13.0" "typing-inspection>=0.4.2" "annotated-doc>=0.0.2" \
      "opentelemetry-api>=1.44.0" pytest pytest-timeout pytest-xdist coverage httpx httpx2 \
      inline-snapshot dirty-equals python-multipart pyyaml
"""
from __future__ import annotations

import ast
import json
import os
import re
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import compare_mcp as mcp  # noqa: E402

CORPUS = Path(os.environ.get("COMPARE_FASTAPI", Path.home() / "bench/fastapi")).resolve()
CORPUS_COMMIT = "db70c3c1a3369c2a0ae26ceb92239abaf305e17b"
VENV = Path(os.environ.get("COMPARE_FASTAPI_VENV", Path.home() / "bench/fastapi-venv")).resolve()
PYTEST = [str(VENV / "bin/python"), "-m", "pytest", "-q", "-x", "-p", "no:cacheprovider"]
PYTEST_TEXT = "`python -m pytest -q"

SECURITY_FILES = ["fastapi/security/oauth2.py", "fastapi/security/open_id_connect_url.py",
                  "fastapi/security/api_key.py", "fastapi/security/http.py", "fastapi/dependencies/models.py"]
# Uses of the class SecurityBase of fastapi/security/base.py: its imports, its
# subclasses and the isinstance/annotation uses. Not the OpenAPI model.
REFS_EXPECTED = [
    "fastapi/dependencies/models.py:10", "fastapi/dependencies/models.py:132", "fastapi/dependencies/models.py:135",
    "fastapi/dependencies/models.py:138",
    "fastapi/security/api_key.py:5", "fastapi/security/api_key.py:11",
    "fastapi/security/http.py:9", "fastapi/security/http.py:69",
    "fastapi/security/oauth2.py:8", "fastapi/security/oauth2.py:330",
    "fastapi/security/open_id_connect_url.py:5", "fastapi/security/open_id_connect_url.py:11",
]
CALLERS_EXPECTED = ["HTTPBase.__call__", "HTTPBasic.__call__", "HTTPBearer.__call__", "HTTPDigest.__call__"]
SECURITY_TESTS = ["tests/test_security_oauth2.py", "tests/test_security_http_bearer.py",
                  "tests/test_security_api_key_header.py", "tests/test_security_openid_connect.py",
                  "tests/test_security_http_basic_optional.py"]
# Uses of fields of the dataclass Dependant (fastapi/dependencies/models.py).
# Attribute names like .name, .path and .dependencies are everywhere in
# FastAPI (route.path, field.name, router.dependencies): grep finds 120, 63 and
# 61 lines, of which 6, 6 and 12 are this class's fields.
DEP_NAME_EXPECTED = [
    "fastapi/dependencies/utils.py:346", "fastapi/dependencies/utils.py:727", "fastapi/dependencies/utils.py:728",
    "fastapi/dependencies/utils.py:745", "fastapi/dependencies/utils.py:796", "fastapi/dependencies/utils.py:797",
]
DEP_DEPENDENCIES_EXPECTED = [
    "fastapi/dependencies/models.py:122", "fastapi/dependencies/utils.py:198", "fastapi/dependencies/utils.py:252",
    "fastapi/dependencies/utils.py:403", "fastapi/dependencies/utils.py:711", "fastapi/openapi/utils.py:127",
    "fastapi/routing.py:940", "fastapi/routing.py:2355", "fastapi/routing.py:2770", "fastapi/routing.py:2785",
    "tests/test_dependency_models.py:157", "tests/test_dependency_models.py:168",
]
DEP_PATH_TESTS = ["tests/test_validation_error_context.py", "tests/test_dependency_overrides.py",
                  "tests/test_dependency_models.py", "tests/test_router_include_context.py",
                  "tests/test_dependency_cache.py", "tests/test_security_scopes_sub_dependency.py"]
FIELD_TESTS = ["tests/test_response_model_as_return_annotation.py", "tests/test_dependency_cache.py",
               "tests/test_parameter_extraction.py", "tests/test_security_oauth2.py"]

TASKS = {
    "fastapi-refs": {
        "kind": "answer", "compare": "sites", "answer_key": "sites", "expected": REFS_EXPECTED,
        "prompt": (
            "In this FastAPI checkout, list every place that uses the class SecurityBase declared in "
            "fastapi/security/base.py: imports, subclasses and other uses, but not the declaration itself and not "
            "comments. fastapi/openapi/models.py has an unrelated class of the same name; its uses do not count. "
            "Do not modify any file. "
            'Finish with this JSON only: {"sites":["path/file.py:line"]}'
        ),
    },
    "fastapi-callers": {
        "kind": "answer", "compare": "names", "answer_key": "methods", "expected": CALLERS_EXPECTED,
        "prompt": (
            "In this FastAPI checkout, which methods call the make_not_authenticated_error declared in "
            "fastapi/security/http.py? Other security classes declare a method of the same name; calls that run "
            "those do not count. Do not modify any file. "
            'Finish with this JSON only: {"methods":["Class.method"]}'
        ),
    },
    "fastapi-def": {
        "kind": "answer", "compare": "location", "expected": {"path": "fastapi/security/base.py", "line": 4},
        "prompt": (
            "In this FastAPI checkout, fastapi/dependencies/models.py line 138 checks isinstance(unwrapped, SecurityBase). "
            "Which declaration is that SecurityBase? Two classes have this name. Do not modify any file. "
            'Finish with this JSON only: {"path":"repo/relative/file.py","line":N}'
        ),
    },
    "fastapi-rename": {
        "kind": "rename",
        "prompt": (
            "In this FastAPI checkout, rename the class SecurityBase declared in fastapi/security/base.py to "
            "SecuritySchemeBase and update everything that uses it. The class SecurityBase in "
            "fastapi/openapi/models.py is a different class and must keep its name. Do not weaken or delete tests. "
            f"{PYTEST_TEXT} {' '.join(SECURITY_TESTS)}` must pass."
        ),
    },
    "fastapi-kwarg": {
        "kind": "kwarg",
        "mutate": [
            ("fastapi/utils.py", "    name: str,\n    type_: Any,\n    default: Any | None = Undefined,",
             "    name: str,\n    annotation: Any,\n    default: Any | None = Undefined,"),
            ("fastapi/utils.py", "    if annotation_is_pydantic_v1(type_):\n        raise PydanticV1NotSupportedError(\n"
             "            \"pydantic.v1 models are no longer supported by FastAPI.\"\n"
             "            f\" Please update the response model {type_!r}.\"",
             "    if annotation_is_pydantic_v1(annotation):\n        raise PydanticV1NotSupportedError(\n"
             "            \"pydantic.v1 models are no longer supported by FastAPI.\"\n"
             "            f\" Please update the response model {annotation!r}.\""),
            ("fastapi/utils.py", "    field_info = field_info or FieldInfo(annotation=type_, default=default, alias=alias)",
             "    field_info = field_info or FieldInfo(annotation=annotation, default=default, alias=alias)"),
            ("fastapi/utils.py", "_invalid_args_message.format(type_=type_)", "_invalid_args_message.format(type_=annotation)"),
        ],
        "frozen": ["fastapi/utils.py"],
        "prompt": (
            "In this FastAPI checkout, the parameter type_ of create_model_field in fastapi/utils.py was renamed to "
            "annotation. The definition is already changed; do not edit fastapi/utils.py. Update every call of "
            "create_model_field. Other functions also take a type_ argument; leave those alone. "
            f"{PYTEST_TEXT} {' '.join(FIELD_TESTS)}` must pass."
        ),
    },
    "fastapi-field-name": {
        "kind": "answer", "compare": "sites", "answer_key": "sites", "expected": DEP_NAME_EXPECTED,
        "prompt": (
            "In this FastAPI checkout, list every place that reads or sets the field name of the dataclass Dependant "
            "in fastapi/dependencies/models.py, including keyword arguments that set it when a Dependant is built. "
            "Not the declaration, and not the name attribute of other objects. Do not modify any file. "
            'Finish with this JSON only: {"sites":["path/file.py:line"]}'
        ),
    },
    "fastapi-field-deps": {
        "kind": "answer", "compare": "sites", "answer_key": "sites", "expected": DEP_DEPENDENCIES_EXPECTED,
        "prompt": (
            "In this FastAPI checkout, list every place that reads or sets the field dependencies of the dataclass "
            "Dependant in fastapi/dependencies/models.py, tests included, and keyword arguments that set it when a "
            "Dependant is built. Not the declaration, and not the dependencies of routers, routes or apps. "
            "Do not modify any file. "
            'Finish with this JSON only: {"sites":["path/file.py:line"]}'
        ),
    },
    "fastapi-field-rename": {
        "kind": "field-rename",
        "prompt": (
            "In this FastAPI checkout, rename the field path of the dataclass Dependant in "
            "fastapi/dependencies/models.py to route_path and update every use of that field. Paths of routes, "
            "routers, requests and functions' own path parameters are different things; leave them alone. "
            f"Do not weaken or delete tests. {PYTEST_TEXT} {' '.join(DEP_PATH_TESTS)}` must pass."
        ),
    },
}
GROUPS = {task_id: [task_id] for task_id in TASKS}
mutations = mcp.mutations
CODEX, EFFORT, MCP, MODEL = mcp.CODEX, mcp.EFFORT, mcp.MCP, mcp.MODEL
# Restrict sessions to one task until their read sets have been audited.
TASK_FILES = {task: ["fastapi/"] for task in TASKS}
WARMUP_FILES = ["fastapi/background.py"]
WARMUP_PROMPT = "Reply with the word ready. Do not modify any file."


def go_env(cache: Path) -> dict:
    """The session and the grader see the venv's python, so Pyright resolves FastAPI's dependencies."""
    cache.mkdir(parents=True, exist_ok=True)
    env = os.environ.copy()
    env["PATH"] = str(VENV / "bin") + os.pathsep + env.get("PATH", "")
    env["VIRTUAL_ENV"] = str(VENV)
    env["PYTHONDONTWRITEBYTECODE"] = "1"
    return env


def prebuild(task_id: str, work: Path, env: dict) -> None:
    return None


def make_workspace(dest: Path) -> None:
    head = mcp.run(["git", "rev-parse", "HEAD"], CORPUS).stdout.strip()
    if head != CORPUS_COMMIT:
        raise RuntimeError(f"fastapi is {head}, want {CORPUS_COMMIT}")
    proc = mcp.run(["git", "clone", "--local", "--quiet", str(CORPUS), str(dest)], CORPUS, timeout=180)
    if proc.returncode:
        raise RuntimeError(proc.stderr[-400:])
    (dest / "AGENTS.md").write_text(mcp.AGENTS)


def _json(answer: str):
    found = re.search(r"\{.*\}", answer, re.S)
    try:
        return json.loads(found.group(0)) if found else None
    except json.JSONDecodeError:
        return None


def _pytest(work: Path, tests: list[str], cache: Path | None) -> subprocess.CompletedProcess:
    return mcp.run(PYTEST + tests, work, timeout=300, env=go_env(cache or work / ".cache"))


def _words(work: Path, rel: str, word: str) -> list[int]:
    """Lines of rel that use word as a name in code, comments and strings excluded."""
    tree = ast.parse((work / rel).read_text())
    lines = set()
    for node in ast.walk(tree):
        if isinstance(node, ast.Name) and node.id == word:
            lines.add(node.lineno)
        elif isinstance(node, ast.Attribute) and node.attr == word:
            lines.add(node.lineno)
        elif isinstance(node, ast.ClassDef) and node.name == word:
            lines.add(node.lineno)
        elif isinstance(node, ast.alias) and word in (node.name, node.asname):
            lines.add(node.lineno)
    return sorted(lines)


def _dependant_field_uses(work: Path, field: str) -> list[str]:
    """Uses of a Dependant field: attribute access on a *dependant* variable and
    the keyword in a Dependant(...) call. Matches Pyright's references on the
    pinned commit for name, path and dependencies."""
    hits = set()
    for top in ["fastapi", "tests"]:
        for p in sorted((work / top).rglob("*.py")):
            rel = p.relative_to(work).as_posix()
            for n in ast.walk(ast.parse(p.read_text())):
                if isinstance(n, ast.Attribute) and n.attr == field:
                    v = n.value
                    base = v.attr if isinstance(v, ast.Attribute) else v.id if isinstance(v, ast.Name) else ""
                    if "dependant" in base.lower():
                        hits.add(f"{rel}:{n.lineno}")
                elif isinstance(n, ast.Call):
                    f = n.func
                    fn = f.id if isinstance(f, ast.Name) else f.attr if isinstance(f, ast.Attribute) else ""
                    if fn == "Dependant":
                        hits.update(f"{rel}:{k.lineno}" for k in n.keywords if k.arg == field)
    return sorted(hits)


def _dependant_fields(work: Path) -> list[str]:
    tree = ast.parse((work / "fastapi/dependencies/models.py").read_text())
    cls = next(c for c in tree.body if isinstance(c, ast.ClassDef) and c.name == "Dependant")
    return [n.target.id for n in cls.body if isinstance(n, ast.AnnAssign) and isinstance(n.target, ast.Name)]


def grade(task_id: str, work: Path, answer: str, cache: Path | None = None) -> dict:
    task = TASKS[task_id]
    kind = task["kind"]
    if kind == "answer":
        if task["compare"] == "names":
            return mcp.grade_names(task, task["expected"], [], answer)
        if task["compare"] == "location":
            return mcp.grade_answer(task, answer)
        data = _json(answer)
        if not isinstance(data, dict) or not isinstance(data.get("sites"), list):
            return {"passed": False, "detail": "no JSON list"}
        got = sorted({str(x).strip().lstrip("./") for x in data["sites"]})
        want = sorted(task["expected"])
        return {"passed": got == want, "missing": sorted(set(want) - set(got)), "extra": sorted(set(got) - set(want))}
    if kind == "rename":
        try:
            proc = _pytest(work, SECURITY_TESTS, cache)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "test timeout"}
        try:
            left = {rel: _words(work, rel, "SecurityBase") for rel in SECURITY_FILES + ["fastapi/security/base.py"]}
            model = _words(work, "fastapi/openapi/models.py", "SecurityBase")
            new_model = _words(work, "fastapi/openapi/models.py", "SecuritySchemeBase")
            declared = _words(work, "fastapi/security/base.py", "SecuritySchemeBase")
        except SyntaxError as exc:
            return {"passed": False, "detail": f"syntax error: {exc}"}
        # base.py line 1 imports the model under an alias; that name stays.
        left["fastapi/security/base.py"] = [n for n in left["fastapi/security/base.py"] if n != 1]
        leftover = {rel: rows for rel, rows in left.items() if rows}
        ok = proc.returncode == 0 and not leftover and len(model) == 5 and not new_model and bool(declared)
        return {"passed": ok, "exit": proc.returncode, "leftover": leftover, "model_uses": len(model),
                "tail": (proc.stdout + proc.stderr)[-400:]}
    if kind == "field-rename":
        try:
            fields = _dependant_fields(work)
            left = _dependant_field_uses(work, "path")
            renamed = _dependant_field_uses(work, "route_path")
        except SyntaxError as exc:
            return {"passed": False, "detail": f"syntax error: {exc}"}
        try:
            proc = _pytest(work, DEP_PATH_TESTS, cache)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "test timeout"}
        ok = (proc.returncode == 0 and "route_path" in fields and "path" not in fields and not left
              and len(renamed) == 6)
        return {"passed": ok, "exit": proc.returncode, "fields_ok": "route_path" in fields and "path" not in fields,
                "leftover": left, "renamed": len(renamed), "tail": (proc.stdout + proc.stderr)[-400:]}
    if kind == "kwarg":
        changed = set(mcp.run(["git", "diff", "--name-only", "HEAD", "--"], work).stdout.splitlines())
        frozen_ok = not (changed & set(task["frozen"]))
        old_calls = []
        for rel in ["fastapi/routing.py", "fastapi/dependencies/utils.py"]:
            try:
                tree = ast.parse((work / rel).read_text())
            except SyntaxError as exc:
                return {"passed": False, "detail": f"syntax error in {rel}: {exc}"}
            for node in ast.walk(tree):
                if (isinstance(node, ast.Call) and isinstance(node.func, ast.Name) and node.func.id == "create_model_field"
                        and any(k.arg == "type_" for k in node.keywords)):
                    old_calls.append(f"{rel}:{node.lineno}")
        try:
            proc = _pytest(work, FIELD_TESTS, cache)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "test timeout"}
        return {"passed": frozen_ok and not old_calls and proc.returncode == 0, "frozen_ok": frozen_ok,
                "old_calls": old_calls, "exit": proc.returncode, "tail": (proc.stdout + proc.stderr)[-400:]}
    raise RuntimeError(task_id)


def verify() -> int:
    """Answer keys from ast on the pinned commit; planted task fails as planted."""
    failures = 0

    def check(name: str, ok: bool, detail: object = "") -> None:
        nonlocal failures
        print(("ok   " if ok else "FAIL ") + name, detail if not ok else "")
        failures += 0 if ok else 1

    head = mcp.run(["git", "rev-parse", "HEAD"], CORPUS).stdout.strip()
    check("commit", head == CORPUS_COMMIT, head)
    refs = [f"{rel}:{n}" for rel in SECURITY_FILES for n in _words(CORPUS, rel, "SecurityBase")]
    check("refs key", sorted(refs) == sorted(REFS_EXPECTED), sorted(set(refs) ^ set(REFS_EXPECTED)))
    check("declaration", _words(CORPUS, "fastapi/security/base.py", "SecurityBase") == [1, 4])
    check("model uses", len(_words(CORPUS, "fastapi/openapi/models.py", "SecurityBase")) == 5)
    callers = []
    tree = ast.parse((CORPUS / "fastapi/security/http.py").read_text())
    overriding = [c.name for c in tree.body if isinstance(c, ast.ClassDef)
                  and any(isinstance(f, ast.FunctionDef) and f.name == "make_not_authenticated_error" for f in c.body)]
    for cls in (c for c in tree.body if isinstance(c, ast.ClassDef)):
        for fn in (f for f in cls.body if isinstance(f, (ast.FunctionDef, ast.AsyncFunctionDef))):
            if any(isinstance(n, ast.Call) and isinstance(n.func, ast.Attribute)
                   and n.func.attr == "make_not_authenticated_error" for n in ast.walk(fn)):
                callers.append(f"{cls.name}.{fn.name}")
    check("callers key", sorted(callers) == sorted(CALLERS_EXPECTED) and overriding == ["HTTPBase"], (callers, overriding))
    for rel, before, _ in TASKS["fastapi-kwarg"]["mutate"]:
        check(f"mutation unique in {rel}", (CORPUS / rel).read_text().count(before) == 1, before[:40])
    check("field name key", _dependant_field_uses(CORPUS, "name") == sorted(DEP_NAME_EXPECTED))
    check("field dependencies key",
          _dependant_field_uses(CORPUS, "dependencies") == sorted(DEP_DEPENDENCIES_EXPECTED))
    check("field path uses", len(_dependant_field_uses(CORPUS, "path")) == 6)
    proc = mcp.run(PYTEST + SECURITY_TESTS + FIELD_TESTS + DEP_PATH_TESTS, CORPUS, timeout=300, env=go_env(Path("/tmp/fastapi-verify-cache")))
    check("tests pass on the clean tree", proc.returncode == 0, (proc.stdout + proc.stderr)[-300:])
    return failures


if __name__ == "__main__":
    if "--verify" in sys.argv:
        raise SystemExit(1 if verify() else 0)
    print(__doc__)
