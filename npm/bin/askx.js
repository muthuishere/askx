#!/usr/bin/env node
"use strict";

const { spawnSync } = require("child_process");
const fs = require("fs");
const path = require("path");

const binName = process.platform === "win32" ? "askx.exe" : "askx";
const binPath = path.join(__dirname, binName);

if (!fs.existsSync(binPath)) {
  console.error(
    `askx binary not found at ${binPath}.\nRun: npm rebuild @muthuishere/askx`
  );
  process.exit(1);
}

const res = spawnSync(binPath, process.argv.slice(2), {
  stdio: "inherit",
});

if (res.error) {
  console.error("askx:", res.error.message);
  process.exit(1);
}
process.exit(res.status === null ? 1 : res.status);
