import { execFileSync, spawnSync } from 'node:child_process';
import { createHash, randomBytes, timingSafeEqual } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export const DEFAULT_REPO = 'worklydev/workly';
export const DEFAULT_HOSTED_URL = 'https://api.workly.run';

const SEMVER_TAG_RE = /^v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)$/;
const MAJOR_TAG_RE = /^v(\d+)$/;
const VALID_COMMANDS = new Set(['deploy', 'plan', 'validate', 'setup']);
const VALID_COMMENT_MODES = new Set(['false', 'true', 'changes', 'deletes']);

/** Map Node's platform/arch to GoReleaser archive names. */
export function resolvePlatform(platform = process.platform, arch = process.arch) {
  let osName;
  let ext = 'tar.gz';
  let binaryName = 'workly';
  switch (platform) {
    case 'linux':
      osName = 'linux';
      break;
    case 'darwin':
      osName = 'darwin';
      break;
    case 'win32':
      osName = 'windows';
      ext = 'zip';
      binaryName = 'workly.exe';
      break;
    default:
      throw new Error(`Unsupported runner OS: ${platform}`);
  }

  let archName;
  switch (arch) {
    case 'x64':
      archName = 'amd64';
      break;
    case 'arm64':
      archName = 'arm64';
      break;
    default:
      throw new Error(`Unsupported runner architecture: ${arch}`);
  }

  return {
    os: osName,
    arch: archName,
    ext,
    binaryName,
    archiveName: `workly_${osName}_${archName}.${ext}`,
  };
}

/**
 * Determine which CLI version to install from the explicit `version` input or
 * the action's own ref (`GITHUB_ACTION_REF`).
 *
 * Returns one of:
 * - `{ kind: 'exact', tag: 'v0.5.1' }`
 * - `{ kind: 'major', major: 0, tag: 'v0' }`
 * - `{ kind: 'latest' }`
 */
export function resolveRequestedVersion(inputVersion, actionRef = '') {
  const raw = (inputVersion ?? '').trim();
  if (raw !== '') {
    if (raw === 'latest') return { kind: 'latest' };
    const m = SEMVER_TAG_RE.exec(raw);
    if (!m) {
      throw new Error(
        `Invalid version ${JSON.stringify(raw)}: expected 'latest' or a semantic version like 'v0.5.1'.`,
      );
    }
    return { kind: 'exact', tag: `v${m[1]}` };
  }

  const ref = (actionRef ?? '').trim();
  const exact = SEMVER_TAG_RE.exec(ref);
  if (exact) return { kind: 'exact', tag: `v${exact[1]}` };
  const major = MAJOR_TAG_RE.exec(ref);
  if (major) return { kind: 'major', major: Number(major[1]), tag: `v${major[1]}` };
  return { kind: 'latest' };
}

/** Parse a GoReleaser checksums.txt file and return the SHA-256 hex digest for filename. */
export function parseChecksum(checksumsText, filename) {
  for (const line of checksumsText.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const match = /^([0-9a-fA-F]{64})\s+\*?(.+)$/.exec(trimmed);
    if (match && match[2].trim() === filename) {
      return match[1].toLowerCase();
    }
  }
  return null;
}

/** Verify a file's SHA-256 digest in constant time. */
export function verifyChecksum(filePath, expectedHex) {
  const actualHex = createHash('sha256').update(fs.readFileSync(filePath)).digest('hex');
  const expected = Buffer.from(expectedHex.toLowerCase(), 'hex');
  const actual = Buffer.from(actualHex, 'hex');
  if (expected.length !== actual.length || !timingSafeEqual(expected, actual)) {
    throw new Error(`Checksum mismatch for ${path.basename(filePath)}: expected ${expectedHex}, got ${actualHex}`);
  }
  return actualHex;
}

async function fetchWithRetry(url, init = {}, { fetchImpl = fetch, retries = 3, retryDelayMs = 500 } = {}) {
  let lastErr;
  for (let attempt = 1; attempt <= retries; attempt++) {
    try {
      const res = await fetchImpl(url, init);
      if (res.status >= 500 && attempt < retries) {
        lastErr = new Error(`HTTP ${res.status} fetching ${url}`);
      } else {
        return res;
      }
    } catch (err) {
      lastErr = err;
      if (attempt === retries) throw err;
    }
    await new Promise((r) => setTimeout(r, retryDelayMs * attempt));
  }
  throw lastErr;
}

/**
 * Resolve a requested version to a concrete release tag (e.g. `v0.5.1`).
 * Uses GitHub's `/releases/latest` redirect first (zero API rate limit).
 */
export async function resolveConcreteVersion(
  requested,
  { repo = DEFAULT_REPO, githubToken = '', apiUrl = 'https://api.github.com', fetchImpl = fetch, downloadBaseUrl = '' } = {},
) {
  if (requested.kind === 'exact') return requested.tag;
  // When testing against a local/custom download directory (e.g. file://...), no release lookup is needed.
  if (downloadBaseUrl) return 'local';

  // Resolve latest release via redirect on github.com (no API quota used).
  const latestUrl = `https://github.com/${repo}/releases/latest`;
  const res = await fetchWithRetry(latestUrl, { redirect: 'manual' }, { fetchImpl });
  let latestTag = null;
  const loc = res.headers.get('location') ?? '';
  const tagMatch = /\/releases\/tag\/([^/?#]+)$/.exec(loc);
  if (tagMatch) {
    latestTag = decodeURIComponent(tagMatch[1]);
  } else if (res.ok && res.url) {
    const urlMatch = /\/releases\/tag\/([^/?#]+)$/.exec(res.url);
    if (urlMatch) latestTag = decodeURIComponent(urlMatch[1]);
  }

  if (requested.kind === 'latest') {
    if (latestTag) return latestTag;
    return 'latest';
  }

  // requested.kind === 'major': use latest if it's on the requested major version.
  if (latestTag && latestTag.startsWith(`v${requested.major}.`)) {
    return latestTag;
  }

  // Otherwise query GitHub Releases API to find the newest non-prerelease tag on that major version.
  const headers = {
    Accept: 'application/vnd.github+json',
    'User-Agent': 'workly-github-action',
  };
  if (githubToken) headers.Authorization = `Bearer ${githubToken}`;
  const apiRes = await fetchWithRetry(
    `${apiUrl.replace(/\/+$/, '')}/repos/${repo}/releases?per_page=100`,
    { headers },
    { fetchImpl },
  );
  if (apiRes.ok) {
    const releases = await apiRes.json();
    const prefix = `v${requested.major}.`;
    const found = releases.find(
      (r) => !r.draft && !r.prerelease && typeof r.tag_name === 'string' && r.tag_name.startsWith(prefix),
    );
    if (found) return found.tag_name;
  }

  if (latestTag) return latestTag;
  throw new Error(`Could not resolve a Workly release matching ${requested.tag}.`);
}

async function downloadToFile(url, destPath, { fetchImpl = fetch } = {}) {
  if (url.startsWith('file://')) {
    const src = fileURLToPath(url);
    fs.copyFileSync(src, destPath);
    return;
  }
  const res = await fetchWithRetry(url, { redirect: 'follow' }, { fetchImpl });
  if (!res.ok) {
    throw new Error(`Failed to download ${url}: HTTP ${res.status} ${res.statusText}`);
  }
  const buf = Buffer.from(await res.arrayBuffer());
  fs.writeFileSync(destPath, buf);
}

function extractBinary(archivePath, extractDir, info) {
  if (info.ext === 'tar.gz') {
    execFileSync('tar', ['-xzf', archivePath, '-C', extractDir, info.binaryName], { stdio: 'pipe' });
    return;
  }
  // Windows zip: bsdtar ships on Windows runners and extracts a single member safely; fall back to PowerShell.
  try {
    execFileSync('tar', ['-xf', archivePath, '-C', extractDir, info.binaryName], { stdio: 'pipe' });
  } catch {
    execFileSync(
      'powershell',
      [
        '-NoProfile',
        '-NonInteractive',
        '-Command',
        `Expand-Archive -LiteralPath '${archivePath.replaceAll("'", "''")}' -DestinationPath '${extractDir.replaceAll("'", "''")}' -Force`,
      ],
      { stdio: 'pipe' },
    );
  }
}

/**
 * Download (or load from runner tool cache), SHA-256 verify, and extract the
 * `workly` binary.
 */
export async function installWorkly({
  requestedVersion,
  repo = DEFAULT_REPO,
  githubToken = '',
  apiUrl = 'https://api.github.com',
  downloadBaseUrl = '',
  cacheRoot = process.env.RUNNER_TOOL_CACHE || process.env.RUNNER_TEMP || os.tmpdir(),
  platform = process.platform,
  arch = process.arch,
  fetchImpl = fetch,
  log = () => {},
}) {
  const info = resolvePlatform(platform, arch);
  const concreteVersion = await resolveConcreteVersion(requestedVersion, {
    repo,
    githubToken,
    apiUrl,
    fetchImpl,
    downloadBaseUrl,
  });

  const binDir = path.join(cacheRoot, 'workly', concreteVersion, `${info.os}_${info.arch}`);
  const binaryPath = path.join(binDir, info.binaryName);

  // Reuse cached binary for pinned/resolved versions (skip cache for 'local' snapshot tests and unpinned 'latest').
  if (concreteVersion !== 'local' && concreteVersion !== 'latest' && fs.existsSync(binaryPath)) {
    log(`Using cached Workly ${concreteVersion} from ${binaryPath}`);
    return { binaryPath, binDir, version: concreteVersion, cached: true };
  }

  let base = downloadBaseUrl.replace(/\/+$/, '');
  if (!base) {
    base =
      concreteVersion === 'latest'
        ? `https://github.com/${repo}/releases/latest/download`
        : `https://github.com/${repo}/releases/download/${concreteVersion}`;
  }

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'workly-action-'));
  try {
    const archivePath = path.join(tmpDir, info.archiveName);
    const checksumsPath = path.join(tmpDir, 'checksums.txt');

    log(`Downloading ${info.archiveName} (${concreteVersion})...`);
    await downloadToFile(`${base}/${info.archiveName}`, archivePath, { fetchImpl });
    await downloadToFile(`${base}/checksums.txt`, checksumsPath, { fetchImpl });

    const expected = parseChecksum(fs.readFileSync(checksumsPath, 'utf8'), info.archiveName);
    if (!expected) {
      throw new Error(`checksums.txt does not contain an entry for ${info.archiveName}`);
    }
    verifyChecksum(archivePath, expected);
    log(`Verified SHA-256 checksum for ${info.archiveName}`);

    const extractDir = path.join(tmpDir, 'extract');
    fs.mkdirSync(extractDir, { recursive: true });
    extractBinary(archivePath, extractDir, info);

    const extractedBin = path.join(extractDir, info.binaryName);
    if (!fs.existsSync(extractedBin)) {
      throw new Error(`Archive ${info.archiveName} did not contain ${info.binaryName}`);
    }

    fs.mkdirSync(binDir, { recursive: true });
    fs.copyFileSync(extractedBin, binaryPath);
    if (info.os !== 'windows') {
      fs.chmodSync(binaryPath, 0o755);
    }

    const installedVersion = readBinaryVersion(binaryPath, concreteVersion);
    log(`Installed Workly ${installedVersion} to ${binaryPath}`);
    return { binaryPath, binDir, version: installedVersion, cached: false };
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

function readBinaryVersion(binaryPath, fallback) {
  const res = spawnSync(binaryPath, ['version'], { encoding: 'utf8' });
  if (res.status === 0 && res.stdout) {
    const first = res.stdout.trim().split(/\r?\n/)[0] ?? '';
    const match = /\b(v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?|dev)\b/.exec(first);
    if (match) {
      const v = match[1];
      return v === 'dev' || v.startsWith('v') ? v : `v${v}`;
    }
  }
  return fallback;
}

/** Run the `workly` binary without a shell (immune to command injection). */
export function runWorkly(binaryPath, args, { cwd, env }) {
  const res = spawnSync(binaryPath, args, {
    cwd,
    env,
    encoding: 'utf8',
    maxBuffer: 20 * 1024 * 1024,
  });
  if (res.error) throw res.error;
  return {
    status: res.status ?? 1,
    stdout: res.stdout ?? '',
    stderr: res.stderr ?? '',
  };
}

/** GitHub Actions workflow-command & file-command helpers (zero dependencies). */
export function createIO(env = process.env, stdout = process.stdout, stderr = process.stderr) {
  const escapeCmd = (s) =>
    String(s).replaceAll('%', '%25').replaceAll('\r', '%0D').replaceAll('\n', '%0A');

  return {
    getInput(name, defaultValue = '') {
      // GitHub Actions converts input names like `api-key` to `INPUT_API-KEY` (keeping hyphens, uppercasing).
      const key = `INPUT_${name.replaceAll(' ', '_').toUpperCase()}`;
      const val = env[key];
      return val === undefined || val === '' ? defaultValue : val.trim();
    },
    getBoolInput(name, defaultValue = false) {
      const raw = this.getInput(name, defaultValue ? 'true' : 'false').toLowerCase();
      if (raw === 'true') return true;
      if (raw === 'false') return false;
      throw new Error(`Input ${name} must be 'true' or 'false', got ${JSON.stringify(raw)}`);
    },
    info(msg) {
      stdout.write(`${msg}\n`);
    },
    warning(msg) {
      stdout.write(`::warning::${escapeCmd(msg)}\n`);
    },
    error(msg) {
      stderr.write(`::error::${escapeCmd(msg)}\n`);
    },
    maskSecret(val) {
      if (val) stdout.write(`::add-mask::${escapeCmd(val)}\n`);
    },
    addPath(dir) {
      if (env.GITHUB_PATH) {
        fs.appendFileSync(env.GITHUB_PATH, `${dir}${os.EOL}`);
      }
    },
    setOutput(name, value) {
      if (!env.GITHUB_OUTPUT) return;
      const str = String(value);
      if (!str.includes('\n') && !str.includes('\r')) {
        fs.appendFileSync(env.GITHUB_OUTPUT, `${name}=${str}${os.EOL}`);
        return;
      }
      const delim = `ghadelimiter_${randomBytes(16).toString('hex')}`;
      fs.appendFileSync(env.GITHUB_OUTPUT, `${name}<<${delim}${os.EOL}${str}${os.EOL}${delim}${os.EOL}`);
    },
    writeSummary(markdown) {
      if (!env.GITHUB_STEP_SUMMARY) return;
      fs.appendFileSync(env.GITHUB_STEP_SUMMARY, `${markdown.trimEnd()}\n\n`);
    },
  };
}

/** Decide whether to create or update a sticky PR comment. */
export function shouldPostComment(mode, { changed, hasDeletes, hasExisting }) {
  if (mode === 'false') return false;
  if (mode === 'true') return true;
  if (mode === 'changes') return changed || hasExisting;
  if (mode === 'deletes') return hasDeletes || hasExisting;
  return false;
}

/** Extract the PR number from the GitHub Actions event payload, if this is a PR event. */
export function readPullRequestNumber(eventPath) {
  if (!eventPath || !fs.existsSync(eventPath)) return null;
  try {
    const payload = JSON.parse(fs.readFileSync(eventPath, 'utf8'));
    if (payload.pull_request && typeof payload.pull_request.number === 'number') {
      return payload.pull_request.number;
    }
    if (payload.issue?.pull_request && typeof payload.issue.number === 'number') {
      return payload.issue.number;
    }
  } catch {
    return null;
  }
  return null;
}

export function buildCommentMarker(workingDir, file) {
  const cleanDir = workingDir.replaceAll('\\', '/').replace(/^\.\/?/, '').replace(/\/+$/, '');
  const cleanFile = file.replaceAll('\\', '/').replace(/^\.\/+/, '');
  const key = cleanDir ? `${cleanDir}/${cleanFile}` : cleanFile;
  return `<!-- workly-plan:${key} -->`;
}

/** Upsert a sticky PR comment with the plan. Degrades gracefully to a warning on 403. */
export async function upsertPrComment({
  mode,
  changed,
  hasDeletes,
  markdown,
  marker,
  env = process.env,
  githubToken,
  io,
  fetchImpl = fetch,
}) {
  if (mode === 'false') return { action: 'skipped' };

  const prNumber = readPullRequestNumber(env.GITHUB_EVENT_PATH);
  if (!prNumber) return { action: 'skipped' };

  const repo = env.GITHUB_REPOSITORY;
  if (!repo || !repo.includes('/')) return { action: 'skipped' };
  if (!githubToken) {
    io.warning('Skipping pull request comment: no github-token provided.');
    return { action: 'skipped' };
  }

  const apiBase = (env.GITHUB_API_URL || 'https://api.github.com').replace(/\/+$/, '');
  const headers = {
    Accept: 'application/vnd.github+json',
    Authorization: `Bearer ${githubToken}`,
    'Content-Type': 'application/json',
    'User-Agent': 'workly-github-action',
  };

  // Find existing sticky comment across pages.
  let existingId = null;
  for (let page = 1; page <= 10; page++) {
    const listUrl = `${apiBase}/repos/${repo}/issues/${prNumber}/comments?per_page=100&page=${page}`;
    const res = await fetchWithRetry(listUrl, { headers }, { fetchImpl });
    if (res.status === 403) {
      io.warning(
        'Could not list pull request comments (HTTP 403). Add `pull-requests: write` permissions to enable PR plan comments.',
      );
      return { action: 'forbidden' };
    }
    if (!res.ok) {
      throw new Error(`Failed to list PR comments: HTTP ${res.status} ${await res.text()}`);
    }
    const comments = await res.json();
    const match = comments.find((c) => typeof c.body === 'string' && c.body.includes(marker));
    if (match) {
      existingId = match.id;
      break;
    }
    if (comments.length < 100) break;
  }

  if (!shouldPostComment(mode, { changed, hasDeletes, hasExisting: existingId !== null })) {
    return { action: 'skipped' };
  }

  const footerParts = [];
  if (env.GITHUB_SHA) footerParts.push(`Commit \`${env.GITHUB_SHA.slice(0, 7)}\``);
  if (env.GITHUB_SERVER_URL && env.GITHUB_RUN_ID) {
    footerParts.push(`[View workflow run](${env.GITHUB_SERVER_URL}/${repo}/actions/runs/${env.GITHUB_RUN_ID})`);
  }
  const footer = footerParts.length > 0 ? `\n\n<sub>${footerParts.join(' · ')}</sub>` : '';
  const body = `${marker}\n${markdown.trimEnd()}${footer}\n`;

  const url = existingId
    ? `${apiBase}/repos/${repo}/issues/comments/${existingId}`
    : `${apiBase}/repos/${repo}/issues/${prNumber}/comments`;
  const method = existingId ? 'PATCH' : 'POST';

  const res = await fetchWithRetry(url, { method, headers, body: JSON.stringify({ body }) }, { fetchImpl });
  if (res.status === 403) {
    io.warning(
      'Could not post pull request comment (HTTP 403). Add `pull-requests: write` permissions (or skip comments on fork PRs).',
    );
    return { action: 'forbidden' };
  }
  if (!res.ok) {
    throw new Error(`Failed to ${existingId ? 'update' : 'create'} PR comment: HTTP ${res.status} ${await res.text()}`);
  }
  return { action: existingId ? 'updated' : 'created', id: existingId };
}

export function formatDeploySummary(planMarkdown, applyOutput, changed) {
  const heading = planMarkdown.replace(/^### Workly plan\b/m, '### Workly deploy');
  if (!changed) return heading;
  const tail = applyOutput
    .split(/\r?\n/)
    .filter((l) => /^(Created|Updated|Deleted|Deployed) /.test(l))
    .join('\n')
    .trim();
  if (!tail) return heading;
  return `${heading.trimEnd()}\n\n<details><summary>Applied changes</summary>\n\n\`\`\`\n${tail}\n\`\`\`\n</details>\n`;
}

/** Main action orchestration, fully injectable for testing. */
export async function runAction({
  env = process.env,
  stdout = process.stdout,
  stderr = process.stderr,
  fetchImpl = fetch,
  platform = process.platform,
  arch = process.arch,
  binaryPathOverride = '',
} = {}) {
  const io = createIO(env, stdout, stderr);

  const command = io.getInput('command', 'deploy').toLowerCase();
  if (!VALID_COMMANDS.has(command)) {
    throw new Error(`Invalid command ${JSON.stringify(command)}: must be deploy, plan, validate, or setup.`);
  }
  const commentMode = io.getInput('comment', 'false').toLowerCase();
  if (!VALID_COMMENT_MODES.has(commentMode)) {
    throw new Error(`Invalid comment mode ${JSON.stringify(commentMode)}: must be false, true, changes, or deletes.`);
  }

  const file = io.getInput('file', 'workly.yaml');
  const workingDir = io.getInput('working-directory', '.');
  const inputUrl = io.getInput('url', '');
  const inputApiKey = io.getInput('api-key', '');
  const inputVersion = io.getInput('version', '');
  const failOnDeletes = io.getBoolInput('fail-on-deletes', false);
  const writeSummary = io.getBoolInput('summary', true);
  const githubToken = io.getInput('github-token', '');

  if (inputApiKey) io.maskSecret(inputApiKey);

  // 1. Install or reuse workly binary and expose it on GITHUB_PATH.
  let binaryPath;
  let installedVersion;
  if (binaryPathOverride) {
    binaryPath = binaryPathOverride;
    installedVersion = readBinaryVersion(binaryPath, 'local');
    io.addPath(path.dirname(binaryPath));
  } else {
    const requestedVersion = resolveRequestedVersion(inputVersion, env.GITHUB_ACTION_REF);
    const installed = await installWorkly({
      requestedVersion,
      repo: env.WORKLY_ACTION_REPO || DEFAULT_REPO,
      githubToken,
      apiUrl: env.GITHUB_API_URL || 'https://api.github.com',
      downloadBaseUrl: env.WORKLY_DOWNLOAD_URL || '',
      cacheRoot: env.RUNNER_TOOL_CACHE || env.RUNNER_TEMP || os.tmpdir(),
      platform,
      arch,
      fetchImpl,
      log: (m) => io.info(m),
    });
    binaryPath = installed.binaryPath;
    installedVersion = installed.version;
    io.addPath(installed.binDir);
  }
  io.setOutput('version', installedVersion);

  if (command === 'setup') {
    io.setOutput('exit-code', '0');
    return { exitCode: 0, version: installedVersion };
  }

  // Child process environment: pass url & api-key via env, never on argv.
  const childEnv = { ...env };
  if (command === 'plan' || command === 'deploy') {
    childEnv.WORKLY_URL = inputUrl || env.WORKLY_URL || DEFAULT_HOSTED_URL;
  } else if (inputUrl) {
    childEnv.WORKLY_URL = inputUrl;
  }
  if (inputApiKey) {
    childEnv.WORKLY_API_KEY = inputApiKey;
  }

  const cwd = path.resolve(workingDir);

  if (command === 'validate') {
    const res = runWorkly(binaryPath, ['validate', '--file', file], { cwd, env: childEnv });
    if (res.stdout) stdout.write(res.stdout);
    if (res.stderr) stderr.write(res.stderr);
    io.setOutput('exit-code', String(res.status));
    if (res.status !== 0) {
      throw new Error(`workly validate failed with exit code ${res.status}`);
    }
    if (writeSummary) {
      io.writeSummary(`### Workly validate\n\n\`\`\`\n${res.stdout.trim()}\n\`\`\``);
    }
    return { exitCode: 0, version: installedVersion };
  }

  // Both `plan` and `deploy` run `plan --format markdown --detailed-exitcode` first so we get
  // accurate outputs (`changed`, `has-deletes`, `plan`), job summaries, and `fail-on-deletes`
  // protection before applying anything.
  const planRes = runWorkly(
    binaryPath,
    ['plan', '--file', file, '--format', 'markdown', '--detailed-exitcode'],
    { cwd, env: childEnv },
  );
  if (planRes.stdout) stdout.write(planRes.stdout);
  if (planRes.stderr) stderr.write(planRes.stderr);

  if (planRes.status !== 0 && planRes.status !== 2 && planRes.status !== 3) {
    io.setOutput('exit-code', String(planRes.status));
    throw new Error(`workly plan failed with exit code ${planRes.status}`);
  }

  const changed = planRes.status === 2 || planRes.status === 3;
  const hasDeletes = planRes.status === 3;
  const planMarkdown = planRes.stdout;

  io.setOutput('exit-code', String(planRes.status));
  io.setOutput('changed', String(changed));
  io.setOutput('has-deletes', String(hasDeletes));
  io.setOutput('plan', planMarkdown);

  if (hasDeletes) {
    io.warning('This Workly plan deletes queues, workflows, or schedules. Review the plan carefully.');
  }

  if (command === 'plan') {
    if (writeSummary && planMarkdown.trim()) {
      io.writeSummary(planMarkdown);
    }
    await upsertPrComment({
      mode: commentMode,
      changed,
      hasDeletes,
      markdown: planMarkdown,
      marker: buildCommentMarker(workingDir, file),
      env,
      githubToken,
      io,
      fetchImpl,
    });
    if (hasDeletes && failOnDeletes) {
      throw new Error('Plan includes deletes and fail-on-deletes is enabled.');
    }
    return { exitCode: planRes.status, changed, hasDeletes, version: installedVersion };
  }

  // command === 'deploy'
  if (hasDeletes && failOnDeletes) {
    if (writeSummary && planMarkdown.trim()) {
      io.writeSummary(planMarkdown);
    }
    throw new Error('Refusing to deploy: plan includes deletes and fail-on-deletes is enabled.');
  }

  let deployStdout = '';
  if (changed) {
    const deployRes = runWorkly(binaryPath, ['deploy', '--file', file, '--yes'], { cwd, env: childEnv });
    deployStdout = deployRes.stdout;
    if (deployRes.stdout) stdout.write(deployRes.stdout);
    if (deployRes.stderr) stderr.write(deployRes.stderr);
    if (deployRes.status !== 0) {
      throw new Error(`workly deploy failed with exit code ${deployRes.status}`);
    }
  } else {
    io.info('No changes to apply; skipping deploy.');
  }

  if (writeSummary && planMarkdown.trim()) {
    io.writeSummary(formatDeploySummary(planMarkdown, deployStdout, changed));
  }
  return { exitCode: planRes.status, changed, hasDeletes, version: installedVersion };
}
