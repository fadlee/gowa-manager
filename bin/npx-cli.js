#!/usr/bin/env node
const fs = require('fs');
const path = require('path');
const https = require('https');
const crypto = require('crypto');
const { pipeline } = require('stream/promises');
const { spawn } = require('child_process');
const os = require('os');

const REPO = 'fadlee/gowa-manager';
const CACHE_DIR = process.env.LOCALAPPDATA 
  ? path.join(process.env.LOCALAPPDATA, 'gowa-manager') 
  : path.join(os.homedir(), '.cache', 'gowa-manager');

const VERSION_FILE = path.join(CACHE_DIR, 'version.txt');

// Map platform to binary name
const getBinaryName = () => {
  const platform = process.platform;
  const arch = process.arch;

  if (platform === 'linux') {
    if (arch === 'x64') return 'gowa-manager-linux-amd64';
    if (arch === 'arm64') return 'gowa-manager-linux-arm64';
  } else if (platform === 'darwin') {
    if (arch === 'x64') return 'gowa-manager-macos-amd64';
    if (arch === 'arm64') return 'gowa-manager-macos-arm64';
  } else if (platform === 'win32') {
    if (arch === 'x64') return 'gowa-manager-windows-amd64.exe';
  }
  
  throw new Error(`Unsupported platform: ${platform} ${arch}`);
};

const BINARY_NAME = getBinaryName();
const BINARY_PATH = path.join(CACHE_DIR, BINARY_NAME);

function getLatestVersion() {
  return new Promise((resolve, reject) => {
    const options = {
      hostname: 'github.com',
      path: `/${REPO}/releases/latest`,
      method: 'HEAD',
      headers: { 'User-Agent': 'Node.js' }
    };

    const req = https.request(options, (res) => {
      if (res.statusCode === 302) {
        const location = res.headers.location;
        const version = location.split('/').pop();
        resolve(version);
      } else {
        reject(new Error(`Failed to get latest version: ${res.statusCode}`));
      }
    });

    req.on('error', reject);
    req.end();
  });
}

// Requests url, following the redirect GitHub answers release downloads with.
function get(url, redirects = 3) {
  return new Promise((resolve, reject) => {
    https.get(url, (res) => {
      if (res.statusCode >= 300 && res.statusCode < 400 && res.headers.location && redirects > 0) {
        res.resume();
        get(res.headers.location, redirects - 1).then(resolve, reject);
      } else if (res.statusCode !== 200) {
        res.resume();
        reject(new Error(`Failed to download ${url}: ${res.statusCode}`));
      } else {
        resolve(res);
      }
    }).on('error', reject);
  });
}

// Returns the SHA-256 the release lists for this platform's binary.
async function expectedChecksum(releaseUrl) {
  let text = '';
  for await (const chunk of await get(`${releaseUrl}/checksums-go.txt`)) text += chunk;
  for (const line of text.split('\n')) {
    const [hash, name] = line.trim().split(/\s+/);
    if (name === BINARY_NAME) return hash;
  }
  throw new Error(`Release has no checksum for ${BINARY_NAME}`);
}

async function downloadBinary(version) {
  console.log(`Downloading ${BINARY_NAME} (${version})...`);
  fs.mkdirSync(CACHE_DIR, { recursive: true });

  const releaseUrl = `https://github.com/${REPO}/releases/download/${version}`;
  const expected = await expectedChecksum(releaseUrl);

  // Download next to the cached binary and replace it only when the new one is
  // complete and verified, so a failed update leaves a working version behind.
  const tempPath = `${BINARY_PATH}.${process.pid}.tmp`;
  try {
    const res = await get(`${releaseUrl}/${BINARY_NAME}`);
    const totalLength = parseInt(res.headers['content-length'], 10);
    const hash = crypto.createHash('sha256');
    let downloaded = 0;
    let lastLogged = 0;
    res.on('data', (chunk) => {
      hash.update(chunk);
      downloaded += chunk.length;
      // Update only if changed significantly to avoid console spam
      if (Date.now() - lastLogged > 100 || downloaded === totalLength) {
        const megabytes = (downloaded / 1024 / 1024).toFixed(2);
        process.stdout.write(isNaN(totalLength)
          ? `\rDownloaded: ${megabytes} MB`
          : `\rProgress: ${((downloaded / totalLength) * 100).toFixed(1)}% (${megabytes} MB)`);
        lastLogged = Date.now();
      }
    });
    await pipeline(res, fs.createWriteStream(tempPath, { mode: 0o755 }));
    process.stdout.write('\n'); // New line after progress
    if (hash.digest('hex') !== expected) {
      throw new Error(`Checksum of ${BINARY_NAME} does not match the release`);
    }
    fs.renameSync(tempPath, BINARY_PATH);
  } finally {
    fs.rmSync(tempPath, { force: true });
  }
  fs.writeFileSync(VERSION_FILE, version);
  console.log('Download complete.');
}

async function main() {
  try {
    // 1. Check latest version
    let latestVersion;
    try {
      latestVersion = await getLatestVersion();
    } catch (e) {
      // If check fails (offline?), try to use cached version if available
      console.warn('Could not check for updates:', e.message);
      if (fs.existsSync(BINARY_PATH)) {
        console.log('Using cached binary.');
        runBinary();
        return;
      }
      throw e;
    }

    // 2. Check local version
    let localVersion = null;
    if (fs.existsSync(VERSION_FILE)) {
      localVersion = fs.readFileSync(VERSION_FILE, 'utf8').trim();
    }

    // 3. Download if needed
    if (!fs.existsSync(BINARY_PATH) || localVersion !== latestVersion) {
      if (localVersion && localVersion !== latestVersion) {
        console.log(`New version available: ${latestVersion} (current: ${localVersion})`);
      }
      await downloadBinary(latestVersion);
    }

    // 4. Run
    runBinary();

  } catch (error) {
    console.error('Error:', error.message);
    process.exit(1);
  }
}

function runBinary() {
  const args = process.argv.slice(2);
  // On POSIX the manager gets its own process group, so a Ctrl+C or a signal to
  // the group reaches only this wrapper, which passes it on once.
  const ownGroup = process.platform !== 'win32';
  const child = spawn(BINARY_PATH, args, { stdio: 'inherit', detached: ownGroup });
  
  // Let the manager finish stopping its instances. A second signal forces it to
  // stop at once, so drop the copy that npx sends along with the terminal's.
  let lastSignal = 0;
  const forward = (signal) => {
    const now = Date.now();
    if (now - lastSignal < 200) return; // the copy arrives within milliseconds
    lastSignal = now;
    child.kill(signal);
  };
  if (ownGroup) {
    process.on('SIGINT', () => forward('SIGINT'));
    process.on('SIGHUP', () => forward('SIGTERM'));
  } else {
    process.on('SIGINT', () => {}); // the console sends it to the manager too
  }
  process.on('SIGTERM', () => forward('SIGTERM'));

  child.on('close', (code) => {
    process.exit(code);
  });
  
  child.on('error', (err) => {
    console.error('Failed to start subprocess:', err);
    process.exit(1);
  });
}

main();
