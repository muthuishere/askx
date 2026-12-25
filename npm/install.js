#!/usr/bin/env node
"use strict";

const crypto = require("crypto");
const { execFileSync } = require("child_process");
const fs = require("fs");
const https = require("https");
const os = require("os");
const path = require("path");

const pkg = require("./package.json");
const VERSION = `v${pkg.version}`;
const REPO = "muthuishere/askx";

function mapPlatform() {
  const platMap = { darwin: "darwin", linux: "linux", win32: "windows" };
  const archMap = { x64: "amd64", arm64: "arm64" };
  const goos = platMap[process.platform];
  const goarch = archMap[process.arch];
  if (!goos || !goarch) {
    throw new Error(`Unsupported platform: ${process.platform}/${process.arch}`);
  }
  if (goos === "windows" && goarch === "arm64") {
    return { goos: "windows", goarch: "amd64", ext: "zip" };
  }
  return { goos, goarch, ext: goos === "windows" ? "zip" : "tar.gz" };
}

function download(url, dest) {
  return new Promise((resolve, reject) => {
    const req = https.get(url, { headers: { "User-Agent": "@muthuishere/askx" } }, (res) => {
      if (res.statusCode >= 300 && res.statusCode < 400 && res.headers.location) {
        res.resume();
        return download(res.headers.location, dest).then(resolve, reject);
      }
      if (res.statusCode !== 200) {
        res.resume();
        return reject(new Error(`HTTP ${res.statusCode} downloading ${url}`));
      }
      const out = fs.createWriteStream(dest);
      res.pipe(out);
      out.on("finish", () => out.close(resolve));
      out.on("error", reject);
    });
    req.on("error", reject);
  });
}

function sha256File(filePath) {
  const hash = crypto.createHash("sha256");
  hash.update(fs.readFileSync(filePath));
  return hash.digest("hex");
}

async function main() {
  if (process.env.ASKX_SKIP_DOWNLOAD === "1") {
    return;
  }
  const { goos, goarch, ext } = mapPlatform();
  const asset = `askx_${pkg.version}_${goos}_${goarch}.${ext}`;
  const base = `https://github.com/${REPO}/releases/download/${VERSION}`;

  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "askx-npm-"));
  try {
    const archivePath = path.join(tmp, asset);
    const sumPath = path.join(tmp, "checksums.txt");
    await download(`${base}/${asset}`, archivePath);
    await download(`${base}/checksums.txt`, sumPath);

    const sums = fs.readFileSync(sumPath, "utf8").split(/\r?\n/);
    const line = sums.find((l) => l.trim().endsWith(` ${asset}`));
    if (!line) {
      throw new Error(`Checksum for ${asset} not found in checksums.txt`);
    }
    const expected = line.trim().split(/\s+/)[0].toLowerCase();
    const actual = sha256File(archivePath).toLowerCase();
    if (actual !== expected) {
      throw new Error(`Checksum mismatch for ${asset} (expected ${expected}, got ${actual})`);
    }

    const binDir = path.join(__dirname, "bin");
    fs.mkdirSync(binDir, { recursive: true });
    const binName = goos === "windows" ? "askx.exe" : "askx";
    if (ext === "zip") {
      execFileSync("tar", ["-xf", archivePath, "-C", tmp], { stdio: "inherit" });
    } else {
      execFileSync("tar", ["-xzf", archivePath, "-C", tmp], { stdio: "inherit" });
    }
    const dst = path.join(binDir, binName);
    fs.copyFileSync(path.join(tmp, binName), dst);
    if (goos !== "windows") {
      fs.chmodSync(dst, 0o755);
    }
    if (!process.env.ASKX_NO_HOSTS) {
      // the skill and the agents, for the coding agents on this machine; askx works without it
      try {
        execFileSync(dst, ["install"], { stdio: ["ignore", "inherit", "inherit"] });
      } catch (err) {
        console.error("The askx skill was not added to your coding agents. Try again with: askx install");
      }
    }
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
}

main().catch((err) => {
  console.error("@muthuishere/askx postinstall failed:", err.message);
  process.exit(1);
});
