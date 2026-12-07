import test from 'node:test';
import assert from 'node:assert/strict';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync, spawn, spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const releaseScriptSrc = path.join(repoRoot, 'scripts/release.sh');
const DEFAULT_LEAF_SHA1 = '32e2de5b44691296a57169e4e94f319cc616c9cc';

function writeExec(filePath, content) {
  fs.writeFileSync(filePath, content, { mode: 0o755 });
}

function sha256File(filePath) {
  return crypto.createHash('sha256').update(fs.readFileSync(filePath)).digest('hex');
}

function cleanBaseEnv(extra) {
  const env = {};
  for (const [k, v] of Object.entries(process.env)) {
    if (k.startsWith('COLLIE_DARWIN_CODESIGN_')) continue;
    env[k] = v;
  }
  return { ...env, ...extra };
}

function setupFixture(t, opts = {}) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'collie-release-test-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));

  const repo = path.join(root, 'repo');
  const binDir = path.join(root, 'bin');
  const logFile = path.join(root, 'calls.log');
  const secStdinLog = path.join(root, 'security-stdin.log');
  const tmpDir = path.join(root, 'tmp');
  const realHome = path.join(root, 'real-home');
  const blockReady = path.join(root, 'codesign-blocked.ready');
  const blockChildPid = path.join(root, 'codesign-blocked.pid');
  fs.mkdirSync(path.join(repo, 'scripts'), { recursive: true });
  fs.mkdirSync(binDir, { recursive: true });
  fs.mkdirSync(tmpDir, { recursive: true });
  fs.mkdirSync(realHome, { recursive: true });
  fs.copyFileSync(releaseScriptSrc, path.join(repo, 'scripts/release.sh'));
  fs.chmodSync(path.join(repo, 'scripts/release.sh'), 0o755);
  fs.writeFileSync(path.join(repo, '.gitignore'), 'dist/\n');

  execFileSync('git', ['init', '-q'], { cwd: repo });
  execFileSync('git', ['config', 'user.email', 'test@example.com'], { cwd: repo });
  execFileSync('git', ['config', 'user.name', 'Test'], { cwd: repo });
  execFileSync('git', ['add', '.gitignore', 'scripts/release.sh'], { cwd: repo });
  execFileSync('git', ['commit', '-q', '-m', 'init'], { cwd: repo });
  const rev = execFileSync('git', ['rev-parse', 'HEAD'], { cwd: repo, encoding: 'utf8' }).trim();

  const unameOS = opts.unameOS ?? 'Darwin';
  writeExec(path.join(binDir, 'uname'), `#!/bin/sh
if [ "\${1:-}" = "-s" ]; then
  printf '%s\\n' ${JSON.stringify(unameOS)}
  exit 0
fi
exec /usr/bin/uname "$@"
`);

  writeExec(path.join(binDir, 'openssl'), `#!/bin/sh
if [ "\${1:-}" = "rand" ]; then
  printf '0123456789abcdef0123456789abcdef\\n'
  exit 0
fi
exit 1
`);

  writeExec(path.join(binDir, 'shasum'), `#!/bin/sh
shift 2
node -e '
  const fs = require("fs"), crypto = require("crypto");
  for (const f of process.argv.slice(1)) {
    const h = crypto.createHash("sha256").update(fs.readFileSync(f)).digest("hex");
    process.stdout.write(h + "  " + f + "\\n");
  }
' "$@"
`);

  writeExec(path.join(binDir, 'go'), `#!/bin/sh
printf 'go %s\\n' "$*" >> ${JSON.stringify(logFile)}
if [ "\${1:-}" = "build" ]; then
  out=""
  while [ "$#" -gt 0 ]; do
    if [ "$1" = "-o" ]; then out=$2; shift 2; continue; fi
    shift
  done
  printf 'unsigned:%s:%s\\n' "$GOOS" "$GOARCH" > "$out"
  exit 0
fi
if [ "\${1:-}" = "version" ] && [ "\${2:-}" = "-m" ]; then
  bin=$3
  base=$(basename "$bin")
  target=\${base#collie-}
  os=\${target%-*}
  arch=\${target##*-}
  printf '\\tbuild\\tvcs.revision=%s\\n' ${JSON.stringify(rev)}
  printf '\\tbuild\\tvcs.modified=false\\n'
  printf '\\tbuild\\tGOOS=%s\\n' "$os"
  printf '\\tbuild\\tGOARCH=%s\\n' "$arch"
  exit 0
fi
exit 1
`);

  const opPassword = opts.opPassword ?? 'SENTINEL_P12_SECRET_XYZ';
  writeExec(path.join(binDir, 'op'), `#!/bin/sh
printf 'op %s\\n' "$*" >> ${JSON.stringify(logFile)}
if [ "\${1:-}" = "read" ]; then
  shift
  out=""
  ref=""
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --out-file) out=$2; shift 2 ;;
      --force|-n) shift ;;
      *) ref=$1; shift ;;
    esac
  done
  [ -n "$out" ] || exit 2
  case "$ref" in
    *p12_password|*pass*)
      printf '%s' ${JSON.stringify(opPassword)} > "$out"
      ;;
    *)
      printf 'dummy-p12-bytes' > "$out"
      ;;
  esac
  chmod 600 "$out"
  printf '%s\\n' "$out"
  exit 0
fi
exit 1
`);

  const deleteFail = opts.deleteKeychainFail === true;
  writeExec(path.join(binDir, 'security'), `#!/bin/sh
printf 'security HOME=%s ARGV=%s\\n' "$HOME" "$*" >> ${JSON.stringify(logFile)}
if [ "\${1:-}" = "-i" ]; then
  while IFS= read -r line; do
    printf '%s\\n' "$line" >> ${JSON.stringify(secStdinLog)}
    case "$line" in
      create-keychain*)
        kc=$(printf '%s' "$line" | sed 's/.* "\\([^"]*\\)"$/\\1/')
        mkdir -p "$(dirname "$kc")"
        : > "$kc"
        ;;
    esac
  done
  exit 0
fi
if [ "\${1:-}" = "delete-keychain" ]; then
  if [ ${JSON.stringify(deleteFail ? '1' : '0')} = "1" ]; then
    echo "simulated delete-keychain failure" >&2
    exit 1
  fi
  rm -f -- "$2"
  exit 0
fi
exit 1
`);

  const signMode = opts.signMode ?? 'ok';
  const verifyMode = opts.verifyMode ?? 'ok';
  const idOut = opts.verifyId ?? 'io.github.taosama.collie';
  const certOut = opts.verifyCert ?? 'Collie Code Signing';
  const leafOut = opts.verifyLeaf ?? DEFAULT_LEAF_SHA1;

  writeExec(path.join(binDir, 'codesign'), `#!/bin/sh
printf 'codesign HOME=%s ARGV=%s\\n' "$HOME" "$*" >> ${JSON.stringify(logFile)}
case " $* " in
  *" --sign "*)
    if [ ${JSON.stringify(signMode)} = "fail" ]; then
      echo "simulated codesign failure" >&2
      exit 1
    fi
    if [ ${JSON.stringify(signMode)} = "block" ]; then
      printf '%s\\n' "$$" > ${JSON.stringify(blockChildPid)}
      : > ${JSON.stringify(blockReady)}
      exec sleep 30
    fi
    id=""
    cert=""
    bin=""
    while [ "$#" -gt 0 ]; do
      case "$1" in
        --identifier) id=$2; shift 2 ;;
        --sign) cert=$2; shift 2 ;;
        --keychain) shift 2 ;;
        --force|--timestamp=*) shift ;;
        *) bin=$1; shift ;;
      esac
    done
    printf 'signed:%s:%s\\n' "$id" "$cert" >> "$bin"
    exit 0
    ;;
  *" --verify "*)
    if [ ${JSON.stringify(verifyMode)} = "wrong-leaf-req" ]; then
      echo "test-requirement: code failed to satisfy specified code requirement(s)" >&2
      exit 3
    fi
    req=""
    for arg do
      case "$arg" in
        -R=*) req=\${arg#-R=} ;;
      esac
    done
    want='identifier "'"${idOut}"'" and certificate leaf = H"'"${leafOut}"'"'
    if [ -n "$req" ] && [ "$req" != "$want" ]; then
      echo "test-requirement: code failed to satisfy specified code requirement(s)" >&2
      exit 3
    fi
    exit 0
    ;;
  *" -dvv "*)
    case ${JSON.stringify(verifyMode)} in
      adhoc)
        printf 'Identifier=%s\\nAuthority=%s\\nSignature=adhoc\\n' ${JSON.stringify(idOut)} ${JSON.stringify(certOut)} >&2
        ;;
      wrong-id)
        printf 'Identifier=a.out\\nAuthority=%s\\nSignature size=2113\\n' ${JSON.stringify(certOut)} >&2
        ;;
      wrong-cert)
        printf 'Identifier=%s\\nAuthority=Other Cert\\nSignature size=2113\\n' ${JSON.stringify(idOut)} >&2
        ;;
      *)
        printf 'Identifier=%s\\nAuthority=%s\\nSignature size=2113\\n' ${JSON.stringify(idOut)} ${JSON.stringify(certOut)} >&2
        ;;
    esac
    exit 0
    ;;
  *" -dr "*)
    case ${JSON.stringify(verifyMode)} in
      cdhash-dr)
        printf '# designated => cdhash H"deadbeef"\\n'
        ;;
      wrong-leaf-dr)
        printf 'designated => identifier "%s" and certificate leaf = H"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"\\n' ${JSON.stringify(idOut)}
        ;;
      trailing-dr)
        printf 'designated => identifier "%s" and certificate leaf = H"%s" or always\\n' ${JSON.stringify(idOut)} ${JSON.stringify(leafOut)}
        ;;
      *)
        printf 'designated => identifier "%s" and certificate leaf = H"%s"\\n' ${JSON.stringify(idOut)} ${JSON.stringify(leafOut)}
        ;;
    esac
    exit 0
    ;;
esac
exit 1
`);

  const buildEnv = (extraEnv = {}) =>
    cleanBaseEnv({
      PATH: `${binDir}:${process.env.PATH}`,
      HOME: realHome,
      TMPDIR: tmpDir,
      ...extraEnv,
    });

  const runRelease = (args, extraEnv = {}, shFlags = []) =>
    spawnSync('sh', [...shFlags, 'scripts/release.sh', ...args], {
      cwd: repo,
      encoding: 'utf8',
      env: buildEnv(extraEnv),
    });

  return {
    root,
    repo,
    binDir,
    logFile,
    secStdinLog,
    tmpDir,
    realHome,
    blockReady,
    blockChildPid,
    rev,
    buildEnv,
    runRelease,
  };
}

test('release.sh --dry signs darwin assets in isolated HOME via security -i and cleans up', (t) => {
  const fx = setupFixture(t);
  const res = fx.runRelease(['v2026.1207.1', '--dry'], {
    COLLIE_DARWIN_CODESIGN_OP_VAULT: 'TEST-VAULT',
    COLLIE_DARWIN_CODESIGN_OP_ITEM: 'Collie macOS Code Signing',
  });
  assert.equal(res.status, 0, res.stderr);

  const calls = fs.readFileSync(fx.logFile, 'utf8').trim().split('\n');
  const secCalls = calls.filter((l) => l.startsWith('security '));
  assert.equal(secCalls.length, 2);
  // Real user's HOME is never touched by security or codesign signing.
  for (const line of secCalls) {
    assert.equal(line.includes(`HOME=${fx.realHome} `), false, `security touched real HOME: ${line}`);
    assert.equal(line.includes('SENTINEL_P12_SECRET_XYZ'), false, 'password leaked into security argv');
  }
  assert.match(secCalls[0], /ARGV=-i$/);
  assert.match(secCalls[1], /ARGV=delete-keychain /);

  const signCalls = calls.filter((l) => l.startsWith('codesign ') && l.includes('--force '));
  assert.equal(signCalls.length, 2);
  assert.match(signCalls[0], new RegExp(`--sign ${DEFAULT_LEAF_SHA1} --identifier io\\.github\\.taosama\\.collie dist/collie-darwin-amd64$`));
  assert.match(signCalls[1], new RegExp(`--sign ${DEFAULT_LEAF_SHA1} --identifier io\\.github\\.taosama\\.collie dist/collie-darwin-arm64$`));
  assert.equal(calls.some((l) => l.includes('codesign') && l.includes('collie-linux-')), false);

  const secStdin = fs.readFileSync(fx.secStdinLog, 'utf8');
  assert.match(secStdin, /^create-keychain -p "0123456789abcdef0123456789abcdef" /m);
  assert.match(secStdin, /^import ".*cert\.p12" -k ".*" -P "SENTINEL_P12_SECRET_XYZ"/m);
  assert.match(secStdin, /^list-keychains -d user -s /m);

  assert.deepEqual(fs.readdirSync(fx.tmpDir), []);

  const darwinArm = path.join(fx.repo, 'dist/collie-darwin-arm64');
  assert.match(fs.readFileSync(darwinArm, 'utf8'), new RegExp(`signed:io\\.github\\.taosama\\.collie:${DEFAULT_LEAF_SHA1}`));
  const checksums = fs.readFileSync(path.join(fx.repo, 'dist/checksums.txt'), 'utf8');
  assert.match(checksums, new RegExp(`${sha256File(darwinArm)}  collie-darwin-arm64`));
});

test('sh -x never leaks signing passwords to stderr, stdout, or process argv', (t) => {
  const sentinel = 'ULTRA_SECRET_P12_TRACE_CHECK_99';
  const fx = setupFixture(t, { opPassword: sentinel });
  const res = fx.runRelease(
    ['v2026.1207.1', '--dry'],
    {
      COLLIE_DARWIN_CODESIGN_OP_VAULT: 'TEST-VAULT',
      COLLIE_DARWIN_CODESIGN_OP_ITEM: 'Collie macOS Code Signing',
    },
    ['-x'],
  );
  assert.equal(res.status, 0, res.stderr);
  assert.equal(res.stdout.includes(sentinel), false, 'secret leaked to stdout');
  assert.equal(res.stderr.includes(sentinel), false, 'secret leaked to stderr under sh -x');
  assert.equal(fs.readFileSync(fx.logFile, 'utf8').includes(sentinel), false, 'secret leaked to argv');
});

test('release.sh rejects plaintext COLLIE_DARWIN_CODESIGN_P12_PASSWORD env var', (t) => {
  const fx = setupFixture(t);
  const p12File = path.join(fx.root, 'local.p12');
  fs.writeFileSync(p12File, 'p12');
  const res = fx.runRelease(['v2026.1207.1', '--dry'], {
    COLLIE_DARWIN_CODESIGN_P12: p12File,
    COLLIE_DARWIN_CODESIGN_P12_PASSWORD: 'do-not-accept-env-password',
  });
  assert.notEqual(res.status, 0);
  assert.match(res.stderr, /COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE/);
  assert.equal(fs.existsSync(fx.logFile), false);
});

test('release.sh propagates temporary keychain cleanup failure', (t) => {
  const fx = setupFixture(t, { deleteKeychainFail: true });
  const res = fx.runRelease(['v2026.1207.1', '--dry'], {
    COLLIE_DARWIN_CODESIGN_OP_VAULT: 'TEST-VAULT',
    COLLIE_DARWIN_CODESIGN_OP_ITEM: 'Collie macOS Code Signing',
  });
  assert.notEqual(res.status, 0);
  assert.match(res.stderr, /clean up temporary signing keychain/);
  assert.equal(fs.existsSync(path.join(fx.repo, 'dist/checksums.txt')), false);
});

for (const badMode of ['adhoc', 'wrong-id', 'wrong-cert', 'cdhash-dr', 'wrong-leaf-req', 'wrong-leaf-dr', 'trailing-dr']) {
  test(`release.sh --dry rejects invalid darwin signature (${badMode})`, (t) => {
    const fx = setupFixture(t, { verifyMode: badMode });
    const res = fx.runRelease(['v2026.1207.1', '--dry'], {
      COLLIE_DARWIN_CODESIGN_OP_VAULT: 'TEST-VAULT',
      COLLIE_DARWIN_CODESIGN_OP_ITEM: 'Collie macOS Code Signing',
    });
    assert.notEqual(res.status, 0);
    assert.equal(fs.existsSync(path.join(fx.repo, 'dist/checksums.txt')), false);
  });
}

test('release.sh --dry supports unsigned local cross-build on Linux and macOS without credentials, but --publish blocks it', (t) => {
  for (const osName of ['Linux', 'Darwin']) {
    const fx = setupFixture(t, { unameOS: osName, verifyMode: 'adhoc' });
    const dryRes = fx.runRelease(['v2026.1207.1', '--dry']);
    assert.equal(dryRes.status, 0, `${osName} unsigned --dry failed: ${dryRes.stderr}`);
    assert.match(dryRes.stderr, /not signed/);
    assert.equal(fs.existsSync(path.join(fx.repo, 'dist/checksums.txt')), true);

    const pubRes = fx.runRelease(['v2026.1207.1', '--publish']);
    assert.notEqual(pubRes.status, 0, `${osName} --publish must reject unsigned/adhoc darwin assets`);
  }
});

test('release.sh fails fast when signing is required or configured on Linux or with incomplete credentials', (t) => {
  const fxLinux = setupFixture(t, { unameOS: 'Linux' });
  const r1 = fxLinux.runRelease(['v2026.1207.1', '--dry'], { COLLIE_DARWIN_CODESIGN_REQUIRED: '1' });
  assert.notEqual(r1.status, 0);
  assert.match(r1.stderr, /requires macOS/);
  assert.equal(fs.existsSync(fxLinux.logFile), false);

  const fxPartial = setupFixture(t);
  const r2 = fxPartial.runRelease(['v2026.1207.1', '--dry'], { COLLIE_DARWIN_CODESIGN_OP_VAULT: 'ONLY-VAULT' });
  assert.notEqual(r2.status, 0);
  assert.match(r2.stderr, /credentials not configured/);
  assert.equal(fs.existsSync(fxPartial.logFile), false);

  const fxDefault = setupFixture(t);
  const r3 = fxDefault.runRelease(['v2026.1207.1']);
  assert.notEqual(r3.status, 0);
  assert.match(r3.stderr, /credentials not configured/);
  assert.equal(fs.existsSync(fxDefault.logFile), false);
});

test('release.sh respects explicit COLLIE_DARWIN_CODESIGN_* overrides and isolates from inherited env', (t) => {
  const customLeaf = '1111111111111111111111111111111111111111';
  const fx = setupFixture(t, {
    verifyId: 'io.example.custom',
    verifyCert: 'Custom Signer',
    verifyLeaf: customLeaf,
  });
  const p12File = path.join(fx.root, 'custom.p12');
  const passFile = path.join(fx.root, 'custom.pass');
  fs.writeFileSync(p12File, 'p12', { mode: 0o600 });
  fs.writeFileSync(passFile, 'custom-secret', { mode: 0o600 });

  const res = fx.runRelease(['v2026.1207.1', '--dry'], {
    COLLIE_DARWIN_CODESIGN_P12: p12File,
    COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE: passFile,
    COLLIE_DARWIN_CODESIGN_ID: 'io.example.custom',
    COLLIE_DARWIN_CODESIGN_CERT: 'Custom Signer',
    COLLIE_DARWIN_CODESIGN_CERT_SHA1: customLeaf.toUpperCase(),
  });
  assert.equal(res.status, 0, res.stderr);
  assert.deepEqual(fs.readdirSync(fx.tmpDir), []);
});

for (const signalTarget of ['pid', 'pgid']) {
  test(`SIGTERM to ${signalTarget} terminates blocked signing child and cleans temp files before exit`, async (t) => {
    const fx = setupFixture(t, { signMode: 'block' });
    const child = spawn('sh', ['scripts/release.sh', 'v2026.1207.1', '--dry'], {
      cwd: fx.repo,
      detached: signalTarget === 'pgid',
      stdio: ['ignore', 'pipe', 'pipe'],
      env: fx.buildEnv({
        COLLIE_DARWIN_CODESIGN_OP_VAULT: 'TEST-VAULT',
        COLLIE_DARWIN_CODESIGN_OP_ITEM: 'Collie macOS Code Signing',
      }),
    });

    const deadline = Date.now() + 5000;
    while (!fs.existsSync(fx.blockReady)) {
      if (Date.now() > deadline) {
        child.kill('SIGKILL');
        assert.fail('timed out waiting for codesign stub to block');
      }
      await new Promise((r) => setTimeout(r, 25));
    }

    const blockedPid = Number(fs.readFileSync(fx.blockChildPid, 'utf8').trim());
    assert.ok(blockedPid > 0);
    // Confirm temp dir currently exists with staged secrets before TERM.
    assert.equal(fs.readdirSync(fx.tmpDir).length, 1);

    const exitPromise = new Promise((resolve) => child.once('exit', (code, signal) => resolve({ code, signal })));
    process.kill(signalTarget === 'pgid' ? -child.pid : child.pid, 'SIGTERM');

    const outcome = await Promise.race([
      exitPromise,
      new Promise((_, reject) => setTimeout(() => reject(new Error('release.sh did not exit after SIGTERM')), 5000)),
    ]);

    assert.notEqual(outcome.code, 0);
    // Temp dir (including .p12 and password file) must already be gone on exit.
    assert.deepEqual(fs.readdirSync(fx.tmpDir), []);
    // Blocked child must no longer be alive.
    assert.throws(() => process.kill(blockedPid, 0));
  });
}
