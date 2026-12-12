#!/usr/bin/env node
// Builds the npm packages from goreleaser's dist/ binaries.
//
//   node npm/build.mjs --version 0.13.0 --dist dist --out npm/out
//
// Output: one package per platform holding only the binary (os/cpu set, so
// npm installs just the matching one) and the main package with a small
// launcher and optionalDependencies on all of them. The product name lives in
// npm/config.json only.
import { chmodSync, copyFileSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const args = Object.fromEntries(
  process.argv.slice(2).reduce((acc, cur, i, all) => (cur.startsWith("--") ? [...acc, [cur.slice(2), all[i + 1]]] : acc), [])
);
const version = (args.version || "").replace(/^v/, "");
if (!/^\d+\.\d+\.\d+(-[\w.]+)?$/.test(version)) {
  console.error("usage: node npm/build.mjs --version X.Y.Z [--dist dist] [--out npm/out]");
  process.exit(2);
}
const dist = args.dist || "dist";
const out = args.out || join(here, "out");
const config = JSON.parse(readFileSync(join(here, "config.json"), "utf8"));
// The MCP Registry verifies npm ownership through package.json "mcpName".
const serverJSON = join(here, "..", "server.json");
const mcpName = existsSync(serverJSON) ? JSON.parse(readFileSync(serverJSON, "utf8")).name : undefined;
const readme = existsSync(join(here, "..", "README.md")) ? readFileSync(join(here, "..", "README.md"), "utf8") : "";

rmSync(out, { recursive: true, force: true });
mkdirSync(out, { recursive: true });

// goreleaser writes dist/<build>_<goos>_<goarch>[_<variant>]/<binary>.
function findBinary(goos, goarch) {
  const exe = config.binary + (goos === "windows" ? ".exe" : "");
  for (const entry of readdirSync(dist, { withFileTypes: true })) {
    if (!entry.isDirectory()) continue;
    const parts = entry.name.split("_");
    const i = parts.indexOf(goos);
    if (i >= 0 && parts[i + 1] === goarch && existsSync(join(dist, entry.name, exe))) {
      return join(dist, entry.name, exe);
    }
  }
  return null;
}

const common = { version, license: config.license, repository: { type: "git", url: `git+${config.repository}.git` } };
const optional = {};
for (const p of config.platforms) {
  const src = findBinary(p.goos, p.goarch);
  if (!src) {
    console.error(`missing binary for ${p.goos}/${p.goarch} in ${dist}`);
    process.exit(1);
  }
  const name = `${config.name}-${p.npm}`;
  const dir = join(out, name);
  mkdirSync(join(dir, "bin"), { recursive: true });
  const exe = config.binary + (p.os === "win32" ? ".exe" : "");
  copyFileSync(src, join(dir, "bin", exe));
  chmodSync(join(dir, "bin", exe), 0o755);
  writeFileSync(
    join(dir, "package.json"),
    JSON.stringify({ name, ...common, description: `${config.name} binary for ${p.os}-${p.cpu}.`, os: [p.os], cpu: [p.cpu], files: ["bin"], preferUnplugged: true }, null, 2) + "\n"
  );
  writeFileSync(join(dir, "README.md"), `Platform binary for [${config.name}](${config.repository}). Install \`${config.name}\` instead.\n`);
  optional[name] = version;
}

const main = join(out, config.name);
mkdirSync(join(main, "bin"), { recursive: true });
const launcher = readFileSync(join(here, "launcher.js"), "utf8").replaceAll("__NAME__", config.name).replaceAll("__BINARY__", config.binary);
writeFileSync(join(main, "bin", `${config.binary}.js`), launcher);
chmodSync(join(main, "bin", `${config.binary}.js`), 0o755);
writeFileSync(
  join(main, "package.json"),
  JSON.stringify(
    {
      name: config.name,
      ...common,
      description: config.description,
      mcpName,
      keywords: ["mcp", "lsp", "language-server", "claude-code", "codex", "coding-agent"],
      bin: { [config.binary]: `bin/${config.binary}.js` },
      files: ["bin"],
      optionalDependencies: optional,
      engines: { node: ">=18" },
    },
    null,
    2
  ) + "\n"
);
writeFileSync(join(main, "README.md"), readme
  .replace("(docs/context-demo.gif)", "(https://raw.githubusercontent.com/tamutamu/codeveloce-mcp/main/docs/context-demo.gif)")
  .replace(/\]\(((?:docs\/|[A-Z]+\.md)[^)]*)\)/g, "](" + config.repository + "/blob/main/$1)"));

console.log(`built ${config.platforms.length + 1} packages for ${version} in ${out}`);
