import test from 'node:test';
import assert from 'node:assert/strict';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync, spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const releaseScriptSrc = path.join(repoRoot, 'scripts/release.sh');

function writeExec(filePath, content) {
  fs.writeFileSync(filePath, content, { mode: 0o755 });
}

function sha256File(filePath) {
  return crypto.createHash('sha256').update(fs.readFileSync(filePath)).digest('hex');
}

function setupFixture(t, opts = {}) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'collie-release-test-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));

  const repo = path.join(root, 'repo');
  const binDir = path.join(root, 'bin');
  const logFile = path.join(root, 'calls.log');
  const tmpDir = path.join(root, 'tmp');
  fs.mkdirSync(path.join(repo, 'scripts'), { recursive: true });
  fs.mkdirSync(binDir, { recursive: true });
  fs.mkdirSync(tmpDir, { recursive: true });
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
# Minimal shasum -a 256 stub via node so tests work identically on Linux and macOS.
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

  writeExec(path.join(binDir, 'op'), `#!/bin/sh
printf 'op %s\\n' "$*" >> ${JSON.stringify(logFile)}
if [ "\${1:-}" = "read" ]; then
  shift
  out=""
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --out-file) out=$2; shift 2 ;;
      --force|-n) shift ;;
      *) ref=$1; shift ;;
    esac
  done
  if [ -n "$out" ]; then
    printf 'dummy-p12-bytes' > "$out"
    printf '%s\\n' "$out"
  else
    printf 'dummy-p12-pass'
  fi
  exit 0
fi
exit 1
`);

  writeExec(path.join(binDir, 'security'), `#!/bin/sh
printf 'security %s\\n' "$*" >> ${JSON.stringify(logFile)}
sub=\${1:-}
shift || true
case "$sub" in
  list-keychains)
    for arg do
      if [ "$arg" = "-s" ]; then exit 0; fi
    done
    printf '    "/Users/test/Library/Keychains/login.keychain-db"\\n'
    printf '    "/Users/test/Library/Keychains/My Space.keychain-db"\\n'
    ;;
  create-keychain)
    # Last arg is keychain path
    for arg do kc=$arg; done
    : > "$kc"
    ;;
  delete-keychain)
    rm -f -- "$1"
    ;;
  set-keychain-settings|unlock-keychain|import|set-key-partition-list)
    ;;
  *)
    exit 1
    ;;
esac
`);

  const signMode = opts.signMode ?? 'ok';
  const verifyMode = opts.verifyMode ?? 'ok';
  writeExec(path.join(binDir, 'codesign'), `#!/bin/sh
printf 'codesign %s\\n' "$*" >> ${JSON.stringify(logFile)}
case " $* " in
  *" --sign "*)
    if [ ${JSON.stringify(signMode)} = "fail" ]; then
      echo "simulated codesign failure" >&2
      exit 1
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
    exit 0
    ;;
  *" -dvv "*)
    case ${JSON.stringify(verifyMode)} in
      adhoc)
        printf 'Identifier=io.github.taosama.collie\\nAuthority=Collie Code Signing\\nSignature=adhoc\\n' >&2
        ;;
      wrong-id)
        printf 'Identifier=a.out\\nAuthority=Collie Code Signing\\nSignature size=2113\\n' >&2
        ;;
      wrong-cert)
        printf 'Identifier=io.github.taosama.collie\\nAuthority=Other Cert\\nSignature size=2113\\n' >&2
        ;;
      *)
        printf 'Identifier=io.github.taosama.collie\\nAuthority=Collie Code Signing\\nSignature size=2113\\n' >&2
        ;;
    esac
    exit 0
    ;;
  *" -dr "*)
    if [ ${JSON.stringify(verifyMode)} = "cdhash-dr" ]; then
      printf '# designated => cdhash H"deadbeef"\\n'
    else
      printf 'designated => identifier "io.github.taosama.collie" and certificate leaf = H"32e2de5b44691296a57169e4e94f319cc616c9cc"\\n'
    fi
    exit 0
    ;;
esac
exit 1
`);

  const runRelease = (args, extraEnv = {}) =>
    spawnSync('sh', ['scripts/release.sh', ...args], {
      cwd: repo,
      encoding: 'utf8',
      env: {
        ...process.env,
        PATH: `${binDir}:${process.env.PATH}`,
        TMPDIR: tmpDir,
        COLLIE_DARWIN_CODESIGN_OP_VAULT: '',
        COLLIE_DARWIN_CODESIGN_OP_ITEM: '',
        COLLIE_DARWIN_CODESIGN_P12: '',
        COLLIE_DARWIN_CODESIGN_P12_PASSWORD: '',
        COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE: '',
        ...extraEnv,
      },
    });

  return { root, repo, binDir, logFile, tmpDir, rev, runRelease };
}

test('release.sh --dry signs darwin assets via 1Password temp keychain before checksums and cleans up', (t) => {
  const fx = setupFixture(t);
  const res = fx.runRelease(['v2026.1207.1', '--dry'], {
    COLLIE_DARWIN_CODESIGN_OP_VAULT: 'TEST-VAULT',
    COLLIE_DARWIN_CODESIGN_OP_ITEM: 'Collie macOS Code Signing',
  });
  assert.equal(res.status, 0, res.stderr);

  const calls = fs.readFileSync(fx.logFile, 'utf8').trim().split('\n');
  const signCalls = calls.filter((l) => l.startsWith('codesign --force '));
  assert.equal(signCalls.length, 2);
  assert.match(signCalls[0], /--sign Collie Code Signing --identifier io\.github\.taosama\.collie dist\/collie-darwin-amd64$/);
  assert.match(signCalls[1], /--sign Collie Code Signing --identifier io\.github\.taosama\.collie dist\/collie-darwin-arm64$/);
  assert.equal(calls.some((l) => l.includes('codesign') && l.includes('collie-linux-')), false);

  // Keychain search list restored (including path with spaces) and temp keychain deleted.
  const listSetCalls = calls.filter((l) => l.startsWith('security list-keychains -d user -s '));
  assert.equal(listSetCalls.length, 2);
  assert.equal(
    listSetCalls[1],
    'security list-keychains -d user -s /Users/test/Library/Keychains/login.keychain-db /Users/test/Library/Keychains/My Space.keychain-db',
  );
  assert.equal(calls.filter((l) => l.startsWith('security delete-keychain ')).length, 1);
  assert.deepEqual(fs.readdirSync(fx.tmpDir), []);

  // Darwin binaries were mutated by signing and checksums.txt matches post-signing bytes.
  const darwinArm = path.join(fx.repo, 'dist/collie-darwin-arm64');
  assert.match(fs.readFileSync(darwinArm, 'utf8'), /signed:io\.github\.taosama\.collie:Collie Code Signing/);
  const checksums = fs.readFileSync(path.join(fx.repo, 'dist/checksums.txt'), 'utf8');
  assert.match(checksums, new RegExp(`${sha256File(darwinArm)}  collie-darwin-arm64`));
});

test('release.sh cleans up temp keychain and restores search list when codesign fails', (t) => {
  const fx = setupFixture(t, { signMode: 'fail' });
  const res = fx.runRelease(['v2026.1207.1', '--dry'], {
    COLLIE_DARWIN_CODESIGN_OP_VAULT: 'TEST-VAULT',
    COLLIE_DARWIN_CODESIGN_OP_ITEM: 'Collie macOS Code Signing',
  });
  assert.notEqual(res.status, 0);

  const calls = fs.readFileSync(fx.logFile, 'utf8').trim().split('\n');
  const listSetCalls = calls.filter((l) => l.startsWith('security list-keychains -d user -s '));
  assert.equal(listSetCalls.length, 2);
  assert.equal(
    listSetCalls[1],
    'security list-keychains -d user -s /Users/test/Library/Keychains/login.keychain-db /Users/test/Library/Keychains/My Space.keychain-db',
  );
  assert.equal(calls.filter((l) => l.startsWith('security delete-keychain ')).length, 1);
  assert.deepEqual(fs.readdirSync(fx.tmpDir), []);
});

for (const badMode of ['adhoc', 'wrong-id', 'wrong-cert', 'cdhash-dr']) {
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

test('release.sh --dry fails fast on Linux without building', (t) => {
  const fx = setupFixture(t, { unameOS: 'Linux' });
  const res = fx.runRelease(['v2026.1207.1', '--dry'], {
    COLLIE_DARWIN_CODESIGN_OP_VAULT: 'TEST-VAULT',
    COLLIE_DARWIN_CODESIGN_OP_ITEM: 'Collie macOS Code Signing',
  });
  assert.notEqual(res.status, 0);
  assert.match(res.stderr, /requires macOS/);
  assert.equal(fs.existsSync(fx.logFile), false);
});

test('release.sh --dry fails fast when signing credentials are missing', (t) => {
  const fx = setupFixture(t);
  const res = fx.runRelease(['v2026.1207.1', '--dry']);
  assert.notEqual(res.status, 0);
  assert.match(res.stderr, /credentials not configured/);
  assert.equal(fs.existsSync(fx.logFile), false);
});

test('release.sh --publish re-verifies darwin signatures before tagging', (t) => {
  const fx = setupFixture(t);
  const p12File = path.join(fx.root, 'local.p12');
  fs.writeFileSync(p12File, 'p12');
  const dryRes = fx.runRelease(['v2026.1207.1', '--dry'], {
    COLLIE_DARWIN_CODESIGN_P12: p12File,
    COLLIE_DARWIN_CODESIGN_P12_PASSWORD: 'secret',
  });
  assert.equal(dryRes.status, 0, dryRes.stderr);

  // Switch codesign stub to report adhoc during --publish; release.sh must fail before git push / gh.
  writeExec(path.join(fx.binDir, 'codesign'), `#!/bin/sh
case " $* " in
  *" --verify "*) exit 0 ;;
  *" -dvv "*) printf 'Identifier=a.out\\nSignature=adhoc\\n' >&2; exit 0 ;;
esac
exit 1
`);
  const pubRes = fx.runRelease(['v2026.1207.1', '--publish']);
  assert.notEqual(pubRes.status, 0);
  assert.match(pubRes.stderr, /non-adhoc/);
});
