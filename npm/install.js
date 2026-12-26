"use strict";

// Gets the askx binary of this package's version from its GitHub release and checks its SHA-256.
// bin/askx.js calls it the first time askx runs. There is no install script: npm 12, pnpm and Bun
// do not run those unless they are told to, and askx was then left without its binary.

const crypto = require("crypto");
const { execFileSync } = require("child_process");
const fs = require("fs");
const https = require("https");
const os = require("os");
const path = require("path");

const pkg = require("./package.json");
const VERSION = `v${pkg.version}`;
const REPO = "muthuishere/askx";
const BIN = process.platform === "win32" ? "askx.exe" : "askx";

function mapPlatform() {
  const platMap = { darwin: "darwin", linux: "linux", win32: "windows" };
  const archMap = { x64: "amd64", arm64: "arm64" };
  const goos = platMap[process.platform];
  const goarch = archMap[process.arch];
  if (!goos || !goarch) {
    throw new Error(`unsupported platform: ${process.platform}/${process.arch}`);
  }
  if (goos === "windows") {
    return { goos, goarch: "amd64", ext: "zip" };
  }
  return { goos, goarch, ext: "tar.gz" };
}

// Where the binary can be: in the package, or in the cache of a person who cannot write there. Each
// system has its own folder: a node_modules or a home can be shared with a container or another machine.
function places() {
  const { goos, goarch } = mapPlatform();
  const system = `${goos}-${goarch}`;
  const cache =
    process.env.XDG_CACHE_HOME ||
    (process.platform === "win32" && process.env.LOCALAPPDATA) ||
    path.join(os.homedir(), ".cache");
  return [path.join(__dirname, "bin", system), path.join(cache, "askx", "npm", pkg.version, system)];
}

function findBinary() {
  return places()
    .map((dir) => path.join(dir, BIN))
    .find((p) => fs.existsSync(p));
}

function writableDir() {
  for (const dir of places()) {
    try {
      fs.mkdirSync(dir, { recursive: true });
      fs.rmSync(fs.mkdtempSync(path.join(dir, ".askx-")), { recursive: true, force: true });
      return dir;
    } catch (err) {
      // the next one
    }
  }
  throw new Error(`no folder to put the binary in: ${places().join(", ")}`);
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
      res.on("error", reject);
      res.pipe(out);
      out.on("finish", () => out.close(resolve));
      out.on("error", reject);
    });
    req.setTimeout(30000, () => req.destroy(new Error(`no answer from ${new URL(url).host}`)));
    req.on("error", reject);
  });
}

function sha256File(filePath) {
  return crypto.createHash("sha256").update(fs.readFileSync(filePath)).digest("hex");
}

// fetchBinary downloads the binary, checks it and returns its path. It prints on stderr only: stdout
// belongs to the askx call that is waiting for it.
async function fetchBinary() {
  const { goos, goarch, ext } = mapPlatform();
  const asset = `askx_${pkg.version}_${goos}_${goarch}.${ext}`;
  const base = `https://github.com/${REPO}/releases/download/${VERSION}`;
  const dir = writableDir();

  console.error(`askx: first run, downloading askx ${VERSION} (${goos}/${goarch})...`);
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "askx-npm-"));
  try {
    await download(`${base}/${asset}`, path.join(tmp, asset));
    await download(`${base}/checksums.txt`, path.join(tmp, "checksums.txt"));

    const sums = fs.readFileSync(path.join(tmp, "checksums.txt"), "utf8").split(/\r?\n/);
    const line = sums.find((l) => l.trim().endsWith(` ${asset}`));
    if (!line) {
      throw new Error(`checksum for ${asset} not found in checksums.txt`);
    }
    const expected = line.trim().split(/\s+/)[0].toLowerCase();
    const actual = sha256File(path.join(tmp, asset));
    if (actual !== expected) {
      throw new Error(`checksum mismatch for ${asset} (expected ${expected}, got ${actual})`);
    }

    // on Windows the tar of the system: the one that comes with Git cannot read a zip
    const tar = goos === "windows" ? path.join(process.env.SystemRoot || "C:\\Windows", "System32", "tar.exe") : "tar";
    execFileSync(tar, [ext === "zip" ? "-xf" : "-xzf", asset], { cwd: tmp, stdio: ["ignore", 2, 2] });

    // written beside its place and renamed, so that two first runs at once cannot see half a file
    const dst = path.join(dir, BIN);
    const part = `${dst}.${process.pid}`;
    fs.copyFileSync(path.join(tmp, BIN), part);
    fs.chmodSync(part, 0o755);
    try {
      fs.renameSync(part, dst);
    } catch (err) {
      fs.rmSync(part, { force: true });
      if (!fs.existsSync(dst)) throw err; // Windows: the other run has it open already
    }
    return dst;
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
}

module.exports = { findBinary, fetchBinary };
