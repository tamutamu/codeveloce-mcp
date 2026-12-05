#!/usr/bin/env python3
"""Expected answers for the TypeORM tasks, taken from the TypeScript compiler.

The oracle does not use a language server. To list every site of a method it
renames the one declaration and runs `tsc`: every site whose receiver has that
class type fails with TS2551/TS2339 and tsc prints its position. Callers are the
enclosing functions of those positions, found with the compiler API. Implementers
are the classes whose `extends`/`implements` chain reaches the interface.

  python3 docs/benchmarks/ts_oracle.py sites    src/data-source/DataSource.ts DataSource getTreeRepository
  python3 docs/benchmarks/ts_oracle.py callers  src/metadata/ColumnMetadata.ts ColumnMetadata getEntityValue
  python3 docs/benchmarks/ts_oracle.py impls    src/query-runner/QueryRunner.ts QueryRunner
"""
from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

CORPUS = Path(os.environ.get("COMPARE_TYPEORM", Path.home() / "bench/typeorm")).resolve()
PKG = "packages/typeorm"

ENCLOSING = r"""
const path = require("path");
const ts = require(path.join(process.argv[2], process.argv[3], "node_modules/typescript"));
const root = process.argv[2];
const pkg = path.join(root, process.argv[3]);
const mode = process.argv[4];
const cfgPath = path.join(pkg, "tsconfig.json");
const cfg = ts.readConfigFile(cfgPath, ts.sys.readFile);
const parsed = ts.parseJsonConfigFileContent(cfg.config, ts.sys, pkg);
const program = ts.createProgram(parsed.fileNames, parsed.options);
const checker = program.getTypeChecker();
const rel = (f) => path.relative(root, f).split(path.sep).join("/");
function enclosing(node) {
  for (let n = node; n; n = n.parent) {
    if (ts.isMethodDeclaration(n) || ts.isConstructorDeclaration(n) || ts.isGetAccessor(n) || ts.isSetAccessor(n)) {
      const cls = n.parent && n.parent.name ? n.parent.name.text : "?";
      const name = ts.isConstructorDeclaration(n) ? "constructor" : n.name.getText();
      return cls + "." + name;
    }
    if (ts.isFunctionDeclaration(n) && n.name) return n.name.text;
  }
  return "(module)";
}
if (mode === "callers") {
  const sites = JSON.parse(process.argv[5]);
  const out = {};
  for (const s of sites) {
    const sf = program.getSourceFile(path.join(root, s.path));
    const pos = sf.getPositionOfLineAndCharacter(s.line - 1, s.col - 1);
    let tok = null;
    (function find(n) { if (pos >= n.getStart() && pos < n.getEnd()) { tok = n; ts.forEachChild(n, find); } })(sf);
    out[s.path + ":" + s.line] = enclosing(tok);
  }
  console.log(JSON.stringify(out));
} else if (mode === "impls") {
  const file = path.join(root, process.argv[5]);
  const name = process.argv[6];
  const sfile = program.getSourceFile(file);
  let target = null;
  ts.forEachChild(sfile, (n) => { if (ts.isInterfaceDeclaration(n) && n.name.text === name) target = checker.getSymbolAtLocation(n.name); });
  const found = [];
  function reaches(cls, seen) {
    if (seen.has(cls)) return false;
    seen.add(cls);
    for (const h of cls.heritageClauses || []) {
      for (const t of h.types) {
        let sym = checker.getSymbolAtLocation(t.expression);
        if (sym && (sym.flags & ts.SymbolFlags.Alias)) sym = checker.getAliasedSymbol(sym);
        if (sym === target) return true;
        if (h.token === ts.SyntaxKind.ExtendsKeyword && sym && sym.declarations) {
          for (const d of sym.declarations) if (ts.isClassDeclaration(d) && reaches(d, seen)) return true;
        }
      }
    }
    return false;
  }
  for (const sf of program.getSourceFiles()) {
    const r = rel(sf.fileName);
    if (!r.startsWith(process.argv[3] + "/src/")) continue;
    (function walk(n) {
      if (ts.isClassDeclaration(n) && n.name && reaches(n, new Set())) found.push(n.name.text);
      ts.forEachChild(n, walk);
    })(sf);
  }
  console.log(JSON.stringify(found.sort()));
}
"""


def run(cmd, cwd, timeout=600):
    return subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, timeout=timeout)


def workspace() -> Path:
    dest = Path(tempfile.mkdtemp(prefix="to-oracle-"))
    shutil.rmtree(dest)
    run(["git", "clone", "--quiet", str(CORPUS), str(dest)], CORPUS)
    run(["cp", "-al", str(CORPUS / "node_modules"), str(dest / "node_modules")], CORPUS)
    run(["cp", "-a", str(CORPUS / PKG / "node_modules"), str(dest / PKG / "node_modules")], CORPUS)
    return dest


def tsc_errors(work: Path) -> list[tuple[str, int, int, str]]:
    proc = run(["node", "node_modules/typescript/bin/tsc", "--project", "tsconfig.json", "--noEmit", "--pretty", "false"], work / PKG)
    rows = []
    for line in (proc.stdout + proc.stderr).splitlines():
        m = re.match(r"(.+?)\((\d+),(\d+)\): error (TS\d+): (.*)", line)
        if m:
            rows.append((PKG + "/" + m.group(1), int(m.group(2)), int(m.group(3)), m.group(4) + " " + m.group(5)))
    return rows


def rename_declaration(work: Path, rel: str, cls: str, method: str) -> None:
    path = work / PKG / rel
    text = path.read_text()
    start = text.index(f"class {cls}")
    pattern = re.compile(rf"^(    (?:public |private |protected |static |async |override )*){method}(\s*[<(])", re.M)
    match = pattern.search(text, start)
    if not match:
        raise SystemExit(f"no declaration of {cls}.{method} in {rel}")
    path.write_text(text[:match.start()] + match.group(1) + method + "_Renamed" + match.group(2) + text[match.end():])


def sites(rel: str, cls: str, method: str) -> list[dict]:
    work = workspace()
    try:
        rename_declaration(work, rel, cls, method)
        out = []
        for path, line, col, msg in tsc_errors(work):
            if f"'{method}'" in msg and f"type '{cls}'" in msg:
                out.append({"path": path, "line": line, "col": col})
        return out
    finally:
        shutil.rmtree(work, ignore_errors=True)


def node_oracle(work: Path, *args: str) -> str:
    script = work / "oracle.cjs"
    script.write_text(ENCLOSING)
    proc = run(["node", str(script), str(work), PKG, *args], work)
    if proc.returncode:
        raise SystemExit(proc.stderr[-800:])
    return proc.stdout.strip()


def main() -> None:
    kind = sys.argv[1]
    if kind == "sites":
        found = sites(sys.argv[2], sys.argv[3], sys.argv[4])
        rows = sorted({f"{s['path']}:{s['line']}" for s in found})
        print(json.dumps({"count": len(found), "distinct_lines": len(rows), "files": len({r.rsplit(':', 1)[0] for r in rows}), "sites": rows}, indent=1))
    elif kind == "callers":
        found = sites(sys.argv[2], sys.argv[3], sys.argv[4])
        work = workspace()
        try:
            names = json.loads(node_oracle(work, "callers", json.dumps(found)))
        finally:
            shutil.rmtree(work, ignore_errors=True)
        src = sorted({v for k, v in names.items() if "/src/" in k})
        tests = sorted({v for k, v in names.items() if "/test/" in k})
        print(json.dumps({"sites": len(found), "src_callers": src, "test_callers": len(tests)}, indent=1))
    elif kind == "impls":
        work = workspace()
        try:
            print(node_oracle(work, "impls", PKG + "/" + sys.argv[2], sys.argv[3]))
        finally:
            shutil.rmtree(work, ignore_errors=True)
    else:
        raise SystemExit(__doc__)


if __name__ == "__main__":
    main()
