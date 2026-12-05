#!/usr/bin/env python3
"""Expected answers for the Hono answer tasks, from the TypeScript compiler.

The grader used to build expected answers from codeveloce's own output, so a
baseline answer that disagreed with the MCP (a test-file reference, a class
expression, a qualified name) was marked wrong. This oracle uses only the
compiler API over tsconfig.spec.json (all of src, tests included):

  refs     every identifier in src that resolves, through import aliases, to
           the declaration; one entry per path:line; the declaration excluded
  callers  the enclosing named function or method (Class.method) of every
           call of the declaration
  impls    classes whose extends/implements chain reaches the interface;
           (directly, via base classes, or via interfaces extending it);
           class expressions are optional (either answer passes)

  python3 docs/benchmarks/hono_oracle.py refs    WORK src/utils/url.ts checkOptionalParameter
  python3 docs/benchmarks/hono_oracle.py callers WORK src/utils/url.ts mergePath
  python3 docs/benchmarks/hono_oracle.py impls   WORK src/router.ts Router
"""
from __future__ import annotations

import json
import subprocess
import sys
from pathlib import Path

SCRIPT = r"""
const path = require("path");
const [root, mode, declFile, name] = process.argv.slice(2);
const ts = require(path.join(root, "node_modules/typescript"));
const cfgPath = path.join(root, "tsconfig.spec.json");
const cfg = ts.readConfigFile(cfgPath, ts.sys.readFile);
const parsed = ts.parseJsonConfigFileContent(cfg.config, ts.sys, root);
const program = ts.createProgram(parsed.fileNames, parsed.options);
const checker = program.getTypeChecker();
const rel = (f) => path.relative(root, f).split(path.sep).join("/");
const inSrc = (sf) => rel(sf.fileName).startsWith("src/");

function resolved(sym) {
  while (sym && (sym.flags & ts.SymbolFlags.Alias)) {
    const next = checker.getAliasedSymbol(sym);
    if (!next || next === sym) break;
    sym = next;
  }
  return sym;
}

function declarationSymbol() {
  const sf = program.getSourceFile(path.join(root, declFile));
  let found = null;
  (function walk(n) {
    if (found) return;
    if ((ts.isFunctionDeclaration(n) || ts.isVariableDeclaration(n) || ts.isInterfaceDeclaration(n) || ts.isClassDeclaration(n))
        && n.name && ts.isIdentifier(n.name) && n.name.text === name) {
      found = { sym: checker.getSymbolAtLocation(n.name), node: n.name };
      return;
    }
    ts.forEachChild(n, walk);
  })(sf);
  if (!found) { console.error("no declaration " + name + " in " + declFile); process.exit(2); }
  return found;
}

function references(target) {
  const out = [];
  for (const sf of program.getSourceFiles()) {
    if (!inSrc(sf)) continue;
    (function walk(n) {
      if (ts.isIdentifier(n) && n !== target.node) {
        const sym = checker.getSymbolAtLocation(n);
        if (sym && resolved(sym) === target.sym) {
          const lc = sf.getLineAndCharacterOfPosition(n.getStart());
          out.push({ path: rel(sf.fileName), line: lc.line + 1, node: n });
        }
      }
      ts.forEachChild(n, walk);
    })(sf);
  }
  return out;
}

function memberName(n) {
  if (ts.isConstructorDeclaration(n)) return "constructor";
  return n.name ? n.name.getText() : null;
}

// Nearest named function-like ancestor. Anonymous callbacks belong to the
// function or method that contains them.
function enclosing(node) {
  for (let n = node.parent; n; n = n.parent) {
    if (ts.isMethodDeclaration(n) || ts.isConstructorDeclaration(n) || ts.isGetAccessor(n) || ts.isSetAccessor(n)) {
      const cls = n.parent && n.parent.name ? n.parent.name.text : null;
      return cls ? cls + "." + memberName(n) : memberName(n);
    }
    if (ts.isPropertyDeclaration(n) && n.initializer && (ts.isArrowFunction(n.initializer) || ts.isFunctionExpression(n.initializer))) {
      const cls = n.parent && n.parent.name ? n.parent.name.text : null;
      return cls ? cls + "." + memberName(n) : memberName(n);
    }
    if (ts.isFunctionDeclaration(n) && n.name) return n.name.text;
    if ((ts.isArrowFunction(n) || ts.isFunctionExpression(n)) && n.parent && ts.isVariableDeclaration(n.parent) && ts.isIdentifier(n.parent.name)) {
      return n.parent.name.text;
    }
  }
  return "(module)";
}

function isCallee(n) {
  let callee = n;
  while (callee.parent && ts.isPropertyAccessExpression(callee.parent) && callee.parent.name === callee) callee = callee.parent;
  return callee.parent && ts.isCallExpression(callee.parent) && callee.parent.expression === callee;
}

function implementers(target) {
  const required = [], optional = [];
  function reaches(cls, seen) {
    if (seen.has(cls)) return false;
    seen.add(cls);
    for (const h of cls.heritageClauses || []) {
      for (const t of h.types) {
        const sym = resolved(checker.getSymbolAtLocation(t.expression));
        if (sym === target.sym) return true;
        // A class reaches the interface through a base class it extends, or
        // through any interface it implements that extends it (the extra
        // Hono boards implement a private interface extending an aliased Router).
        if (sym && sym.declarations) {
          for (const d of sym.declarations) {
            if (h.token === ts.SyntaxKind.ExtendsKeyword && (ts.isClassDeclaration(d) || ts.isClassExpression(d)) && reaches(d, seen)) return true;
            if (ts.isInterfaceDeclaration(d) && reaches(d, seen)) return true;
          }
        }
      }
    }
    return false;
  }
  for (const sf of program.getSourceFiles()) {
    if (!inSrc(sf) || /\.test\.tsx?$/.test(sf.fileName)) continue;
    (function walk(n) {
      if (ts.isClassDeclaration(n) && n.name && reaches(n, new Set())) required.push(n.name.text);
      if (ts.isClassExpression(n) && reaches(n, new Set())) {
        const label = n.name ? n.name.text : (n.parent && ts.isVariableDeclaration(n.parent) && ts.isIdentifier(n.parent.name) ? n.parent.name.text : null);
        if (label) optional.push(label);
      }
      ts.forEachChild(n, walk);
    })(sf);
  }
  return { expected: [...new Set(required)].sort(), optional: [...new Set(optional)].sort() };
}

const target = declarationSymbol();
if (mode === "refs") {
  const sites = [...new Set(references(target).map((r) => r.path + ":" + r.line))].sort();
  console.log(JSON.stringify({ expected: sites, optional: [] }));
} else if (mode === "callers") {
  const names = references(target).filter((r) => isCallee(r.node)).map((r) => enclosing(r.node));
  console.log(JSON.stringify({ expected: [...new Set(names)].sort(), optional: [] }));
} else if (mode === "impls") {
  console.log(JSON.stringify(implementers(target)));
} else {
  console.error("unknown mode " + mode); process.exit(2);
}
"""


def oracle(work: Path, mode: str, decl_file: str, name: str) -> dict:
    """Return {"expected": [...], "optional": [...]} for one question."""
    script = work / ".hono-oracle.cjs"
    script.write_text(SCRIPT)
    try:
        proc = subprocess.run(["node", str(script), str(work), mode, decl_file, name],
                              cwd=work, capture_output=True, text=True, timeout=600)
    finally:
        script.unlink(missing_ok=True)
    if proc.returncode:
        raise RuntimeError(f"hono oracle failed: {proc.stderr[-800:]}")
    return json.loads(proc.stdout)


def main() -> None:
    if len(sys.argv) != 5:
        raise SystemExit(__doc__)
    mode, work, decl_file, name = sys.argv[1], Path(sys.argv[2]).resolve(), sys.argv[3], sys.argv[4]
    print(json.dumps(oracle(work, mode, decl_file, name), indent=1))


if __name__ == "__main__":
    main()
