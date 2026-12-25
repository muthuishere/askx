#!/usr/bin/env node
"use strict";

const { spawnSync } = require("child_process");
const { findBinary, fetchBinary } = require("../install.js");

async function main() {
  const args = process.argv.slice(2);
  let bin = findBinary();
  if (!bin) {
    bin = await fetchBinary();
    const npx = process.env.npm_command === "exec"; // askx is not on the PATH afterwards
    if (!npx && !process.env.ASKX_NO_HOSTS && args[0] !== "install" && args[0] !== "uninstall") {
      // the skill and the agents, for the coding agents on this machine; askx works without it
      const res = spawnSync(bin, ["install"], { stdio: ["ignore", 2, 2] });
      if (res.status !== 0) {
        console.error("The askx skill was not added to your coding agents. Try again with: askx install");
      }
    }
  }
  const res = spawnSync(bin, args, { stdio: "inherit" });
  if (res.error) throw res.error;
  process.exit(res.status === null ? 1 : res.status);
}

main().catch((err) => {
  console.error(`askx: ${err.message}`);
  console.error("Other ways to install: https://github.com/muthuishere/askx#install");
  process.exit(1);
});
