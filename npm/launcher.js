#!/usr/bin/env node
// Runs the prebuilt Go binary from the platform package npm installed as an
// optional dependency, passing stdio through so MCP clients can speak to it.
"use strict";
const { spawnSync } = require("child_process");
const path = require("path");

const NAME = "__NAME__";
const BINARY = "__BINARY__";
const pkg = `${NAME}-${process.platform}-${process.arch}`;
const exe = BINARY + (process.platform === "win32" ? ".exe" : "");

let binPath;
try {
  binPath = require.resolve(`${pkg}/bin/${exe}`);
} catch {
  console.error(
    `${NAME}: no prebuilt binary for ${process.platform}-${process.arch} (package ${pkg} is not installed).\n` +
      `Reinstall without --no-optional / --omit=optional, or install from https://github.com/tamutamu/codeveloce-mcp/releases.`
  );
  process.exit(1);
}

// Tells `setup` how it was started, so it registers a command that survives
// npx's cache being cleared (see serverCommand in cmd/codeveloce-mcp/setup.go).
const env = { ...process.env, CODEVELOCE_NPM_LAUNCHER: __filename, CODEVELOCE_NPM_PACKAGE: NAME };
const result = spawnSync(binPath, process.argv.slice(2), { stdio: "inherit", windowsHide: true, env });
if (result.error) {
  console.error(`${NAME}: ${result.error.message}`);
  process.exit(1);
}
if (result.signal) {
  process.kill(process.pid, result.signal);
}
process.exit(result.status ?? 1);
