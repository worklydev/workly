import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { Writable } from 'node:stream';

import {
  buildCommentMarker,
  installWorkly,
  parseChecksum,
  resolveConcreteVersion,
  resolvePlatform,
  resolveRequestedVersion,
  runAction,
  shouldPostComment,
  verifyChecksum,
} from './lib.mjs';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..', '..');

function makeBufferStream() {
  let buf = '';
  const stream = new Writable({
    write(chunk, _enc, cb) {
      buf += chunk.toString('utf8');
      cb();
    },
  });
  return { stream, text: () => buf };
}

function parseGitHubOutput(content) {
  const out = {};
  const lines = content.split(/\r?\n/);
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (!line) continue;
    const heredoc = /^([^=]+)<<(.+)$/.exec(line);
    if (heredoc) {
      const [, key, delim] = heredoc;
      const body = [];
      for (i++; i < lines.length && lines[i] !== delim; i++) {
        body.push(lines[i]);
      }
      out[key] = body.join('\n');
      continue;
    }
    const eq = line.indexOf('=');
    if (eq > 0) {
      out[line.slice(0, eq)] = line.slice(eq + 1);
    }
  }
  return out;
}

test('resolvePlatform maps supported OS/arch and rejects unsupported', () => {
  assert.deepEqual(resolvePlatform('linux', 'x64'), {
    os: 'linux',
    arch: 'amd64',
    ext: 'tar.gz',
    binaryName: 'workly',
    archiveName: 'workly_linux_amd64.tar.gz',
  });
  assert.deepEqual(resolvePlatform('darwin', 'arm64'), {
    os: 'darwin',
    arch: 'arm64',
    ext: 'tar.gz',
    binaryName: 'workly',
    archiveName: 'workly_darwin_arm64.tar.gz',
  });
  assert.deepEqual(resolvePlatform('win32', 'x64'), {
    os: 'windows',
    arch: 'amd64',
    ext: 'zip',
    binaryName: 'workly.exe',
    archiveName: 'workly_windows_amd64.zip',
  });
  assert.throws(() => resolvePlatform('freebsd', 'x64'), /Unsupported runner OS/);
  assert.throws(() => resolvePlatform('linux', 'ia32'), /Unsupported runner architecture/);
});

test('resolveRequestedVersion handles explicit versions, action refs, and rejects invalid input', () => {
  assert.deepEqual(resolveRequestedVersion('v0.5.1', 'main'), { kind: 'exact', tag: 'v0.5.1' });
  assert.deepEqual(resolveRequestedVersion('0.5.1', 'main'), { kind: 'exact', tag: 'v0.5.1' });
  assert.deepEqual(resolveRequestedVersion('v1.0.0-rc.1', ''), { kind: 'exact', tag: 'v1.0.0-rc.1' });
  assert.deepEqual(resolveRequestedVersion('latest', 'v0.5.1'), { kind: 'latest' });
  assert.deepEqual(resolveRequestedVersion('', 'v0.5.2'), { kind: 'exact', tag: 'v0.5.2' });
  assert.deepEqual(resolveRequestedVersion('', 'v0'), { kind: 'major', major: 0, tag: 'v0' });
  assert.deepEqual(resolveRequestedVersion('', 'v1'), { kind: 'major', major: 1, tag: 'v1' });
  assert.deepEqual(resolveRequestedVersion('', 'main'), { kind: 'latest' });
  assert.deepEqual(resolveRequestedVersion('', 'a5218f3ab1b3f03e95e14870ade14e51c23a66d2'), { kind: 'latest' });

  assert.throws(() => resolveRequestedVersion('../etc/passwd', ''), /Invalid version/);
  assert.throws(() => resolveRequestedVersion('v1; rm -rf /', ''), /Invalid version/);
});

test('resolveConcreteVersion resolves latest via redirect and major via API fallback', async () => {
  const redirectFetch = async (url) => {
    if (url.endsWith('/releases/latest')) {
      return new Response(null, {
        status: 302,
        headers: { location: 'https://github.com/worklydev/workly/releases/tag/v1.2.0' },
      });
    }
    if (url.includes('/repos/worklydev/workly/releases')) {
      return new Response(
        JSON.stringify([
          { tag_name: 'v1.2.0', draft: false, prerelease: false },
          { tag_name: 'v0.6.0-rc.1', draft: false, prerelease: true },
          { tag_name: 'v0.5.9', draft: false, prerelease: false },
        ]),
        { status: 200, headers: { 'content-type': 'application/json' } },
      );
    }
    throw new Error(`unexpected URL ${url}`);
  };

  assert.equal(await resolveConcreteVersion({ kind: 'exact', tag: 'v0.5.1' }, { fetchImpl: redirectFetch }), 'v0.5.1');
  assert.equal(await resolveConcreteVersion({ kind: 'latest' }, { fetchImpl: redirectFetch }), 'v1.2.0');
  assert.equal(
    await resolveConcreteVersion({ kind: 'major', major: 1, tag: 'v1' }, { fetchImpl: redirectFetch }),
    'v1.2.0',
  );
  // Major v0 falls back to releases API when latest is v1.x.
  assert.equal(
    await resolveConcreteVersion({ kind: 'major', major: 0, tag: 'v0' }, { fetchImpl: redirectFetch }),
    'v0.5.9',
  );
});

test('parseChecksum and verifyChecksum enforce SHA-256 integrity', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'workly-cs-'));
  try {
    const file = path.join(tmp, 'workly_linux_amd64.tar.gz');
    fs.writeFileSync(file, 'hello workly archive');
    const sha = createHash('sha256').update('hello workly archive').digest('hex');

    const manifest = `${sha}  workly_linux_amd64.tar.gz\n${'0'.repeat(64)}  other.tar.gz\n`;
    assert.equal(parseChecksum(manifest, 'workly_linux_amd64.tar.gz'), sha);
    assert.equal(parseChecksum(manifest, 'missing.tar.gz'), null);

    assert.equal(verifyChecksum(file, sha), sha);
    assert.throws(() => verifyChecksum(file, 'f'.repeat(64)), /Checksum mismatch/);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('shouldPostComment and buildCommentMarker', () => {
  assert.equal(shouldPostComment('false', { changed: true, hasDeletes: true, hasExisting: true }), false);
  assert.equal(shouldPostComment('true', { changed: false, hasDeletes: false, hasExisting: false }), true);
  assert.equal(shouldPostComment('changes', { changed: false, hasDeletes: false, hasExisting: false }), false);
  assert.equal(shouldPostComment('changes', { changed: true, hasDeletes: false, hasExisting: false }), true);
  // Updates existing comment when changes revert back to none.
  assert.equal(shouldPostComment('changes', { changed: false, hasDeletes: false, hasExisting: true }), true);
  assert.equal(shouldPostComment('deletes', { changed: true, hasDeletes: false, hasExisting: false }), false);
  assert.equal(shouldPostComment('deletes', { changed: true, hasDeletes: true, hasExisting: false }), true);
  assert.equal(shouldPostComment('deletes', { changed: false, hasDeletes: false, hasExisting: true }), true);

  assert.equal(buildCommentMarker('.', 'workly.yaml'), '<!-- workly-plan:workly.yaml -->');
  assert.equal(buildCommentMarker('./infra/', 'workly.prod.yaml'), '<!-- workly-plan:infra/workly.prod.yaml -->');
  assert.equal(buildCommentMarker('infra\\prod', 'workly.yaml'), '<!-- workly-plan:infra/prod/workly.yaml -->');
});

test('installWorkly downloads, verifies checksum, extracts, caches, and rejects tampered archives', async () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'workly-install-'));
  try {
    const info = resolvePlatform();
    const srcDir = path.join(tmp, 'src');
    const distDir = path.join(tmp, 'dist');
    const cacheDir = path.join(tmp, 'cache');
    fs.mkdirSync(srcDir, { recursive: true });
    fs.mkdirSync(distDir, { recursive: true });

    // Create a minimal executable fixture inside a real tar.gz / zip archive.
    const fakeBin = path.join(srcDir, info.binaryName);
    if (info.os === 'windows') {
      fs.writeFileSync(fakeBin, 'fake-windows-binary');
    } else {
      fs.writeFileSync(fakeBin, '#!/bin/sh\necho "workly v0.5.1"\n', { mode: 0o755 });
    }

    const archivePath = path.join(distDir, info.archiveName);
    if (info.ext === 'tar.gz') {
      execFileSync('tar', ['-czf', archivePath, '-C', srcDir, info.binaryName]);
    } else {
      execFileSync('tar', ['-a', '-cf', archivePath, '-C', srcDir, info.binaryName]);
    }

    const sha = createHash('sha256').update(fs.readFileSync(archivePath)).digest('hex');
    fs.writeFileSync(path.join(distDir, 'checksums.txt'), `${sha}  ${info.archiveName}\n`);

    // 1. Install via file:// URL (local snapshot mode).
    const first = await installWorkly({
      requestedVersion: { kind: 'exact', tag: 'v0.5.1' },
      downloadBaseUrl: pathToFileURL(distDir).href,
      cacheRoot: cacheDir,
    });
    assert.equal(first.cached, false);
    assert.equal(first.version, 'v0.5.1');
    assert.ok(fs.existsSync(first.binaryPath));

    // 2. Second install hits the cache without touching the source.
    fs.rmSync(archivePath);
    const second = await installWorkly({
      requestedVersion: { kind: 'exact', tag: 'v0.5.1' },
      downloadBaseUrl: pathToFileURL(distDir).href,
      cacheRoot: cacheDir,
    });
    assert.equal(second.cached, true);
    assert.equal(second.binaryPath, first.binaryPath);

    // 3. Tampered archive fails checksum verification before extraction.
    fs.writeFileSync(archivePath, 'tampered bytes');
    await assert.rejects(
      () =>
        installWorkly({
          requestedVersion: { kind: 'exact', tag: 'v0.5.2' },
          downloadBaseUrl: pathToFileURL(distDir).href,
          cacheRoot: cacheDir,
        }),
      /Checksum mismatch/,
    );
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

async function getFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.listen(0, '127.0.0.1', () => {
      const { port } = srv.address();
      srv.close(() => resolve(port));
    });
    srv.on('error', reject);
  });
}

async function waitForHealth(url, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${url}/healthz`);
      if (res.ok) return;
    } catch {
      // retry until server is listening
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`Workly server at ${url} did not become healthy within ${timeoutMs}ms`);
}

test('end-to-end action execution against a real workly binary and live dev server', async (t) => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'workly-e2e-action-'));
  const binName = process.platform === 'win32' ? 'workly.exe' : 'workly';
  const binaryPath = path.join(tmp, binName);

  // Build real `workly` binary from this checkout.
  execFileSync('go', ['build', '-o', binaryPath, './cmd/workly'], { cwd: repoRoot, stdio: 'pipe' });

  // Start a real `workly dev` server on a free port with an isolated SQLite DB.
  const port = await getFreePort();
  const serverUrl = `http://127.0.0.1:${port}`;
  const devProc = spawn(binaryPath, ['dev', '--port', String(port), '--database-url', 'sqlite://workly.db'], {
    cwd: tmp,
    stdio: 'pipe',
  });

  // Mock GitHub REST API for sticky PR comment tests.
  const prComments = [];
  let nextCommentId = 100;
  let forceForbidden = false;
  const ghServer = http.createServer(async (req, res) => {
    const chunks = [];
    for await (const c of req) chunks.push(c);
    const bodyText = Buffer.concat(chunks).toString('utf8');

    if (forceForbidden) {
      res.writeHead(403, { 'content-type': 'application/json' });
      res.end(JSON.stringify({ message: 'Resource not accessible by integration' }));
      return;
    }
    if (req.method === 'GET' && req.url.startsWith('/repos/acme/app/issues/42/comments')) {
      res.writeHead(200, { 'content-type': 'application/json' });
      res.end(JSON.stringify(prComments));
      return;
    }
    if (req.method === 'POST' && req.url === '/repos/acme/app/issues/42/comments') {
      const { body } = JSON.parse(bodyText);
      const item = { id: nextCommentId++, body };
      prComments.push(item);
      res.writeHead(201, { 'content-type': 'application/json' });
      res.end(JSON.stringify(item));
      return;
    }
    if (req.method === 'PATCH' && req.url.startsWith('/repos/acme/app/issues/comments/')) {
      const id = Number(req.url.split('/').pop());
      const { body } = JSON.parse(bodyText);
      const found = prComments.find((c) => c.id === id);
      if (!found) {
        res.writeHead(404);
        res.end();
        return;
      }
      found.body = body;
      res.writeHead(200, { 'content-type': 'application/json' });
      res.end(JSON.stringify(found));
      return;
    }
    res.writeHead(404);
    res.end();
  });
  await new Promise((r) => ghServer.listen(0, '127.0.0.1', r));
  const ghApiUrl = `http://127.0.0.1:${ghServer.address().port}`;

  t.after(async () => {
    devProc.kill();
    await new Promise((r) => ghServer.close(r));
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  await waitForHealth(serverUrl);

  const eventPath = path.join(tmp, 'event.json');
  fs.writeFileSync(eventPath, JSON.stringify({ pull_request: { number: 42 } }));

  const cfgDir = path.join(tmp, 'project');
  fs.mkdirSync(cfgDir, { recursive: true });
  const cfgPath = path.join(cfgDir, 'workly.yaml');
  fs.writeFileSync(
    cfgPath,
    `version: 1
prune: true
queues:
  emails:
    max_concurrency: 5
schedules:
  nightly:
    cron: "0 3 * * *"
    timezone: UTC
    url: https://example.com/nightly
`,
  );

  const invoke = async (inputs, extraEnv = {}) => {
    const outFile = path.join(tmp, `out-${Math.random().toString(16).slice(2)}`);
    const sumFile = path.join(tmp, `sum-${Math.random().toString(16).slice(2)}`);
    const pathFile = path.join(tmp, `path-${Math.random().toString(16).slice(2)}`);
    fs.writeFileSync(outFile, '');
    fs.writeFileSync(sumFile, '');
    fs.writeFileSync(pathFile, '');
    const stdout = makeBufferStream();
    const stderr = makeBufferStream();

    const env = {
      ...process.env,
      GITHUB_OUTPUT: outFile,
      GITHUB_STEP_SUMMARY: sumFile,
      GITHUB_PATH: pathFile,
      GITHUB_EVENT_PATH: eventPath,
      GITHUB_REPOSITORY: 'acme/app',
      GITHUB_API_URL: ghApiUrl,
      GITHUB_SHA: 'deadbeef1234567890',
      GITHUB_SERVER_URL: 'https://github.com',
      GITHUB_RUN_ID: '999',
      ...extraEnv,
    };
    for (const [k, v] of Object.entries(inputs)) {
      env[`INPUT_${k.toUpperCase()}`] = String(v);
    }

    const result = await runAction({
      env,
      stdout: stdout.stream,
      stderr: stderr.stream,
      binaryPathOverride: binaryPath,
    });
    return {
      result,
      outputs: parseGitHubOutput(fs.readFileSync(outFile, 'utf8')),
      summary: fs.readFileSync(sumFile, 'utf8'),
      addedPath: fs.readFileSync(pathFile, 'utf8').trim(),
      stdout: stdout.text(),
      stderr: stderr.text(),
    };
  };

  // 1. setup mode adds workly to GITHUB_PATH without contacting server.
  const setupRun = await invoke({ command: 'setup' });
  assert.equal(setupRun.outputs['exit-code'], '0');
  assert.equal(setupRun.addedPath, path.dirname(binaryPath));

  // 2. validate mode works offline and writes summary.
  const valRun = await invoke({ command: 'validate', 'working-directory': cfgDir });
  assert.equal(valRun.outputs['exit-code'], '0');
  assert.match(valRun.summary, /Workly validate/);
  assert.match(valRun.summary, /1 queue, 1 schedule/);

  // 3. plan mode detects creates, writes summary, and creates sticky PR comment.
  const plan1 = await invoke({
    command: 'plan',
    'working-directory': cfgDir,
    url: serverUrl,
    comment: 'changes',
    'github-token': 'tok',
  });
  assert.equal(plan1.outputs['exit-code'], '2');
  assert.equal(plan1.outputs.changed, 'true');
  assert.equal(plan1.outputs['has-deletes'], 'false');
  assert.match(plan1.outputs.plan, /create.*queue.*emails/i);
  assert.match(plan1.summary, /### Workly plan/);
  assert.equal(prComments.length, 1);
  assert.match(prComments[0].body, /<!-- workly-plan:/);
  assert.match(prComments[0].body, /Commit `deadbee`/);

  // 4. deploy mode applies changes and writes deploy summary.
  const dep1 = await invoke({
    command: 'deploy',
    'working-directory': cfgDir,
    url: serverUrl,
  });
  assert.equal(dep1.outputs['exit-code'], '2');
  assert.equal(dep1.outputs.changed, 'true');
  assert.match(dep1.summary, /### Workly deploy/);
  assert.match(dep1.summary, /Created queue emails/);

  // 5. Second deploy is a no-op.
  const dep2 = await invoke({
    command: 'deploy',
    'working-directory': cfgDir,
    url: serverUrl,
  });
  assert.equal(dep2.outputs['exit-code'], '0');
  assert.equal(dep2.outputs.changed, 'false');
  assert.match(dep2.stdout, /No changes to apply/);

  // 6. Plan with comment='changes' updates the existing sticky comment back to "No changes".
  const planNoChange = await invoke({
    command: 'plan',
    'working-directory': cfgDir,
    url: serverUrl,
    comment: 'changes',
    'github-token': 'tok',
  });
  assert.equal(planNoChange.outputs.changed, 'false');
  assert.equal(prComments.length, 1);
  assert.match(prComments[0].body, /No changes/);

  // 7. Remove schedule -> triggers delete warning; fail-on-deletes blocks deploy BEFORE deleting!
  fs.writeFileSync(
    cfgPath,
    `version: 1
prune: true
queues:
  emails:
    max_concurrency: 5
schedules: {}
`,
  );
  await assert.rejects(
    () =>
      invoke({
        command: 'deploy',
        'working-directory': cfgDir,
        url: serverUrl,
        'fail-on-deletes': 'true',
      }),
    /Refusing to deploy: plan includes deletes/,
  );

  // Confirm schedule still exists (deploy was blocked before applying!).
  const planAfterBlock = await invoke({
    command: 'plan',
    'working-directory': cfgDir,
    url: serverUrl,
  });
  assert.equal(planAfterBlock.outputs['exit-code'], '3');
  assert.equal(planAfterBlock.outputs['has-deletes'], 'true');
  assert.match(planAfterBlock.stdout, /::warning::/);

  // 8. 403 on PR comment degrades gracefully to a warning instead of failing the plan.
  forceForbidden = true;
  const planForbidden = await invoke({
    command: 'plan',
    'working-directory': cfgDir,
    url: serverUrl,
    comment: 'true',
    'github-token': 'tok',
  });
  assert.equal(planForbidden.outputs['exit-code'], '3');
  assert.match(planForbidden.stdout, /HTTP 403/);
});
