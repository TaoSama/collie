import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { execFileSync, spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

import {
  collectReleaseEntries,
  dedupeTopics,
  isDateReleaseTag,
  main,
  parseConventionalSubject,
  parseDateTag,
  renderReleaseNotes,
  resolvePreviousTag,
} from "../release-notes.mjs";

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const notesCli = path.join(repoRoot, "scripts/release-notes.mjs");
const releaseSh = path.join(repoRoot, "scripts/release.sh");

function makeTempRoot(t, prefix = "collie-release-notes-") {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  return root;
}

function git(args, cwd) {
  return execFileSync("git", args, { cwd, encoding: "utf8" });
}

function initRepo(dir) {
  fs.mkdirSync(dir, { recursive: true });
  git(["init", "-q"], dir);
  git(["config", "user.email", "test@example.com"], dir);
  git(["config", "user.name", "Test"], dir);
  return git(["symbolic-ref", "--short", "HEAD"], dir).trim();
}

function makeCommit(repo, message, nextSeq) {
  const seq = nextSeq();
  // A distinct file per commit keeps branch merges conflict-free.
  fs.writeFileSync(path.join(repo, `change-${seq}.txt`), `change ${seq}\n`);
  git(["add", "."], repo);
  git(["commit", "-q", "-m", message], repo);
}

function tag(repo, name) {
  git(["tag", name], repo);
}

function runCli(args, cwd) {
  return spawnSync(process.execPath, [notesCli, ...args], {
    cwd,
    encoding: "utf8",
  });
}

test("parseDateTag accepts only vYYYY.MMDD.N and rejects other tag families", () => {
  assert.deepEqual(parseDateTag("v2026.1210.9"), {
    year: 2026, month: 12, day: 10, sequence: 9,
  });
  assert.equal(isDateReleaseTag("v2026.1210.10"), true);
  assert.equal(parseDateTag("v0.1.0"), null);
  assert.equal(parseDateTag("v0.2.12"), null);
  assert.equal(parseDateTag("android-v0.1.13"), null);
  assert.equal(parseDateTag("v2026.1210"), null);
  assert.equal(parseDateTag("v2026.1210.9-rc1"), null);
  assert.equal(parseDateTag("v2026.1301.1"), null); // bad month
  assert.equal(parseDateTag("v2026.0230.1"), null); // bad day
  assert.equal(parseDateTag("v2026.0229.1"), null); // 2026 is not a leap year
});

test("parseConventionalSubject strips type, scope and breaking marker", () => {
  assert.deepEqual(parseConventionalSubject("feat(collie): tune workers"), {
    type: "feat", description: "tune workers",
  });
  assert.deepEqual(parseConventionalSubject("fix: crash on startup"), {
    type: "fix", description: "crash on startup",
  });
  assert.deepEqual(parseConventionalSubject("feat!: redesign config"), {
    type: "feat", description: "redesign config",
  });
  assert.deepEqual(
    parseConventionalSubject("fix(api)!: bang after scope"),
    { type: "fix", description: "bang after scope" },
  );
  assert.equal(parseConventionalSubject("FEAT(Web): case-insensitive type").type, "feat");
  assert.equal(parseConventionalSubject("chore: tidy"), null);
  assert.equal(parseConventionalSubject("merge: send drafts"), null);
  assert.equal(parseConventionalSubject("not a conventional commit"), null);
  assert.equal(parseConventionalSubject("feat:   "), null);
});

test("dedupeTopics keeps the first case-insensitive topic across scopes", () => {
  const entries = [
    { type: "feat", description: "Add widget" },
    { type: "feat", description: "add widget" },
    { type: "feat", description: "Add widget" },
    { type: "fix", description: "other fix" },
  ];
  const deduped = dedupeTopics(entries);
  assert.equal(deduped.length, 2);
  assert.equal(deduped[0].description, "Add widget");
});

test("renderReleaseNotes groups sections and returns empty string without matches", () => {
  assert.equal(renderReleaseNotes([]), "");
  const md = renderReleaseNotes([
    { type: "fix", description: "second fix" },
    { type: "feat", description: "first feature" },
    { type: "feat", description: "big change" },
  ]);
  assert.match(md, /^## 新功能\n\n- first feature\n- big change\n\n## 修复\n\n- second fix\n$/);
  // No empty headings are ever emitted.
  assert.doesNotMatch(md, /^## .+$\n\n## /m);
});

test("temp git repo: tags, merges, scope, duplicates and categorization", async (t) => {
  const root = makeTempRoot(t, "collie-rn-git-");
  const repo = path.join(root, "repo");
  const base = initRepo(repo);
  let n = 0;
  const next = () => ++n;

  makeCommit(repo, "chore: initial import", next);
  tag(repo, "v2026.1201.1");
  makeCommit(repo, "feat: base feature", next);
  tag(repo, "v2026.1210.9");

  makeCommit(repo, "feat(web): add widget", next);
  makeCommit(repo, "fix(server): correct retry", next);
  makeCommit(repo, "feat!: redesign config", next);
  makeCommit(repo, "feat(app): add widget", next); // duplicate after stripping scope
  makeCommit(repo, "chore: tidy logs", next);

  // A real merge commit plus a branch-only conventional commit.
  git(["checkout", "-q", "-b", "topic"], repo);
  makeCommit(repo, "feat: branch-only feature", next);
  git(["checkout", "-q", base], repo);
  makeCommit(repo, "fix(ui): mainline tweak", next);
  git(["merge", "--no-ff", "-q", "-m", "feat: merge commit subject should be excluded", "topic"], repo);
  tag(repo, "v2026.1210.10");

  makeCommit(repo, "fix: duplicate fix topic", next);
  makeCommit(repo, "fix(ui): duplicate fix topic", next);
  makeCommit(repo, "docs: update readme", next);
  tag(repo, "v2026.1210.11");
  tag(repo, "android-v1.0.0");
  tag(repo, "v0.9.0");

  // Previous tag selection excludes the current version even when it exists.
  assert.equal(await resolvePreviousTag({ repo, current: "v2026.1210.11" }), "v2026.1210.10");
  assert.equal(await resolvePreviousTag({ repo, current: "v2026.1210.12" }), "v2026.1210.11");
  assert.equal(await resolvePreviousTag({ repo, current: "v2026.1210.10" }), "v2026.1210.9");
  await assert.rejects(resolvePreviousTag({ repo, current: "v0.9.0" }), /正式日期 tag/);

  const firstEntries = await collectReleaseEntries({ repo, from: "v2026.1210.9", to: "v2026.1210.10" });
  const md = renderReleaseNotes(firstEntries);

  assert.ok(md.indexOf("## 新功能") < md.indexOf("## 修复"));
  assert.equal((md.match(/- add widget/g) || []).length, 1, "cross-scope duplicate collapsed");
  assert.match(md, /- redesign config/);
  assert.match(md, /- branch-only feature/);
  assert.match(md, /- correct retry/);
  assert.match(md, /- mainline tweak/);
  assert.doesNotMatch(md, /merge commit subject should be excluded/);
  assert.doesNotMatch(md, /tidy logs/);
  assert.doesNotMatch(md, /\(web\)/);
  assert.doesNotMatch(md, /\(server\)/);

  // Second range: only duplicate fixes + a docs commit -> one fix bullet, no feature heading.
  const secondEntries = await collectReleaseEntries({ repo, from: "v2026.1210.10", to: "v2026.1210.11" });
  const secondMd = renderReleaseNotes(secondEntries);
  assert.equal((secondMd.match(/- duplicate fix topic/g) || []).length, 1);
  assert.match(secondMd, /## 修复/);
  assert.doesNotMatch(secondMd, /## 新功能/);
  assert.doesNotMatch(secondMd, /update readme/);
});

test("temp git repo: range with no conventional commits renders empty", async (t) => {
  const root = makeTempRoot(t, "collie-rn-empty-");
  const repo = path.join(root, "repo");
  initRepo(repo);
  let n = 0;
  const next = () => ++n;
  makeCommit(repo, "chore: first", next);
  tag(repo, "v2026.1210.1");
  makeCommit(repo, "chore: second", next);
  makeCommit(repo, "docs: readme", next);

  const entries = await collectReleaseEntries({ repo, from: "v2026.1210.1", to: "HEAD" });
  assert.deepEqual(entries, []);
  assert.equal(renderReleaseNotes(entries), "");
  assert.equal(
    await resolvePreviousTag({ repo, current: "v2026.1210.2" }),
    "v2026.1210.1",
  );
});

test("CLI: help, missing params, bad range and missing previous tag fail correctly", async (t) => {
  const root = makeTempRoot(t, "collie-rn-cli-");
  const repo = path.join(root, "repo");
  initRepo(repo);
  let n = 0;
  makeCommit(repo, "chore: init", () => ++n);

  const help = runCli(["--help"]);
  assert.equal(help.status, 0, help.stderr);
  assert.match(help.stdout, /--from/);
  assert.match(help.stdout, /--to/);
  assert.match(help.stdout, /--resolve-previous/);

  const shortHelp = runCli(["-h"]);
  assert.equal(shortHelp.status, 0);

  assert.notEqual(runCli([]).status, 0);
  assert.notEqual(runCli(["--from", "v2026.1210.1"]).status, 0);
  assert.notEqual(runCli(["--to", "HEAD"]).status, 0);

  const badRange = runCli(["--repo", repo, "--from", "does-not-exist", "--to", "HEAD"]);
  assert.notEqual(badRange.status, 0);
  assert.match(badRange.stderr, /失败/);

  const noPrev = runCli(["--repo", repo, "--resolve-previous", "--current", "v2026.1210.99"]);
  assert.notEqual(noPrev.status, 0);
  assert.match(noPrev.stderr, /previous|之前/);

  const missingCurrent = runCli(["--repo", repo, "--resolve-previous"]);
  assert.notEqual(missingCurrent.status, 0);
});

test("main() returns usage code 2 for unknown flags and 0 for help", async () => {
  let out = "";
  let err = "";
  const code = await main(["--bogus"], {
    stdout: { write: (s) => { out += s; } },
    stderr: { write: (s) => { err += s; } },
  });
  assert.equal(code, 2);
  assert.match(err, /参数错误/);

  out = "";
  const helpCode = await main(["-h"], {
    stdout: { write: (s) => { out += s; } },
    stderr: { write: () => {} },
  });
  assert.equal(helpCode, 0);
  assert.match(out, /新功能/);
});

test("release.sh statically resolves previous tag before tagging and feeds gh notes", () => {
  const src = fs.readFileSync(releaseSh, "utf8");
  assert.match(src, /release-notes\.mjs/);
  assert.match(src, /--resolve-previous --current "\$version"/);
  assert.match(src, /git fetch origin --tags --quiet \|\| fail/);
  assert.ok(src.indexOf("git fetch origin --tags") < src.indexOf("previous_tag=$(node"));
  assert.match(src, /--from "\$previous_tag" --to "\$revision"/);
  // The previous-tag resolution must precede creation of the current tag.
  assert.ok(src.indexOf("previous_tag=$(node") < src.indexOf("git tag -a"));
  assert.ok(src.indexOf("notes_generator=") > src.indexOf('[ "$mode" = dry ] && exit 0'));
  // gh still receives the composed notes through --notes and keeps the install line.
  assert.match(src, /--notes "\$release_notes"/);
  assert.match(src, /https:\/\/collie\.taoai\.site\/install\.sh/);
  // Generator failures must abort the release, not degrade into an empty summary.
  assert.match(src, /\|\| fail "failed to resolve the previous date release tag/);
  assert.match(src, /\|\| fail "failed to generate release notes/);

  const syntax = spawnSync("sh", ["-n", releaseSh], { encoding: "utf8" });
  assert.equal(syntax.status, 0, syntax.stderr);
});

function writeExecutable(filePath, content) {
  fs.writeFileSync(filePath, content, { mode: 0o755 });
}

// Build a --publish fixture with stubbed go/codesign/gh so the real release.sh
// notes wiring runs end to end without building binaries or touching network.
function setupPublishFixture(t, { withDateTags = true, withGenerator = true } = {}) {
  const root = makeTempRoot(t, "collie-rn-sh-");
  const repo = path.join(root, "repo");
  const bin = path.join(root, "bin");
  const origin = path.join(root, "origin.git");
  const ghLog = path.join(root, "gh-args.log");
  fs.mkdirSync(path.join(repo, "scripts"), { recursive: true });
  fs.mkdirSync(bin, { recursive: true });
  fs.copyFileSync(releaseSh, path.join(repo, "scripts/release.sh"));
  if (withGenerator) fs.copyFileSync(notesCli, path.join(repo, "scripts/release-notes.mjs"));
  fs.writeFileSync(path.join(repo, ".gitignore"), "dist/\n");
  fs.writeFileSync(path.join(repo, "LICENSE"), "Test License\n");

  const base = initRepo(repo);
  let n = 0;
  const next = () => ++n;
  git(["add", ".gitignore", "LICENSE", "scripts"], repo);
  git(["commit", "-q", "-m", "init release fixture"], repo);

  if (withDateTags) {
    makeCommit(repo, "feat(web): shell feature one", next);
    makeCommit(repo, "fix(server): shell fix one", next);
    tag(repo, "v2026.1210.10");
    makeCommit(repo, "feat(web): shell feature two", next);
    makeCommit(repo, "fix(ui): shell fix two", next);
  }

  execFileSync("git", ["init", "--bare", "-q", origin]);
  git(["remote", "add", "origin", origin], repo);

  const version = "v2026.1210.11";
  const revision = git(["rev-parse", "HEAD"], repo).trim();
  const assets = [
    "collie-darwin-amd64",
    "collie-darwin-arm64",
    "collie-linux-amd64",
    "collie-linux-arm64",
  ];
  fs.mkdirSync(path.join(repo, "dist"), { recursive: true });
  for (const asset of assets) {
    const [, target] = asset.split("collie-");
    const os = target.split("-")[0];
    const arch = target.split("-")[1];
    fs.writeFileSync(path.join(repo, "dist", asset), `bin:${os}/${arch}\n`);
  }
  fs.copyFileSync(path.join(repo, "LICENSE"), path.join(repo, "dist/LICENSE"));
  fs.writeFileSync(path.join(repo, "dist/release.txt"), `${version}\n${revision}\n`);
  execFileSync("sh", ["-c", `cd dist && shasum -a 256 ${assets.join(" ")} > checksums.txt`], {
    cwd: repo,
  });

  writeExecutable(path.join(bin, "uname"), `#!/bin/sh
if [ "$1" = "-s" ]; then echo Darwin; exit 0; fi
exec /usr/bin/uname "$@"
`);
  writeExecutable(path.join(bin, "codesign"), `#!/bin/sh
case "$1" in
  --verify) exit 0 ;;
  -dvv)
    printf 'Identifier=%s\\nAuthority=%s\\n' "io.github.taosama.collie" "Collie Code Signing" >&2
    exit 0 ;;
  -dr)
    printf 'designated => identifier "%s" and certificate leaf = H"%s"\\n' \
      "io.github.taosama.collie" "32e2de5b44691296a57169e4e94f319cc616c9cc"
    exit 0 ;;
esac
exit 1
`);
  writeExecutable(path.join(bin, "go"), `#!/bin/sh
if [ "$1" = version ] && [ "$2" = -m ]; then
  line=$(cat "$3")
  target=\${line#bin:}
  printf '\\tbuild\\tvcs.revision=%s\\n\\tbuild\\tvcs.modified=false\\n\\tbuild\\tGOOS=%s\\n\\tbuild\\tGOARCH=%s\\n' \
    ${JSON.stringify(revision)} "\${target%/*}" "\${target#*/}"
  exit 0
fi
exec /usr/bin/go "$@"
`);
  writeExecutable(path.join(bin, "gh"), `#!/bin/sh
log=${JSON.stringify(ghLog)}
: > "$log"
for arg in "$@"; do printf '%s\\0' "$arg" >> "$log"; done
`);

  const env = { ...process.env, PATH: `${bin}:${process.env.PATH}` };
  return { root, repo, env, ghLog, version, revision, base };
}

test("release.sh --publish composes summary before install notes via the real generator", (t) => {
  const fx = setupPublishFixture(t);
  const result = spawnSync("sh", ["scripts/release.sh", fx.version, "--publish"], {
    cwd: fx.repo,
    env: fx.env,
    encoding: "utf8",
  });
  assert.equal(result.status, 0, result.stderr);
  assert.ok(fs.existsSync(fx.ghLog), "gh release create must run");
  const args = fs.readFileSync(fx.ghLog, "utf8").split("\0").filter(Boolean);
  assert.equal(args[0], "release");
  assert.equal(args[1], "create");
  assert.equal(args[2], fx.version);
  const notesIndex = args.indexOf("--notes");
  assert.notEqual(notesIndex, -1);
  const notes = args[notesIndex + 1];

  assert.ok(notes.indexOf("## 新功能") < notes.indexOf("## 修复"));
  assert.ok(notes.indexOf("## 修复") < notes.indexOf("https://collie.taoai.site/install.sh"));
  assert.match(notes, /shell feature two/);
  assert.match(notes, /shell fix two/);
  assert.doesNotMatch(notes, /shell feature one/);
  assert.doesNotMatch(notes, /shell fix one/);
  assert.match(notes, /安装：/);
  // The current tag must have been created and pushed.
  assert.equal(git(["rev-parse", "--verify", `${fx.version}^{commit}`], fx.repo).trim(), fx.revision);
});

test("release.sh --publish resolves a previous tag that only exists on origin", (t) => {
  const fx = setupPublishFixture(t);
  git(["push", "-q", "origin", "HEAD~1:refs/tags/v2026.1210.10"], fx.repo);
  git(["tag", "-d", "v2026.1210.10"], fx.repo);
  const result = spawnSync("sh", ["scripts/release.sh", fx.version, "--publish"], {
    cwd: fx.repo,
    env: fx.env,
    encoding: "utf8",
  });
  assert.equal(result.status, 0, result.stderr);
  const args = fs.readFileSync(fx.ghLog, "utf8").split("\0").filter(Boolean);
  const notes = args[args.indexOf("--notes") + 1];
  assert.match(notes, /shell fix two/);
  assert.doesNotMatch(notes, /shell feature two/);
  assert.equal(git(["rev-parse", "v2026.1210.10^{commit}"], fx.repo).trim(), git(["rev-parse", "HEAD~1"], fx.repo).trim());
});

test("release.sh --publish fails instead of publishing when no previous tag exists", (t) => {
  const fx = setupPublishFixture(t, { withDateTags: false });
  const result = spawnSync("sh", ["scripts/release.sh", fx.version, "--publish"], {
    cwd: fx.repo,
    env: fx.env,
    encoding: "utf8",
  });
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /previous date release tag|resolve the previous/);
  assert.equal(fs.existsSync(fx.ghLog), false, "gh must not run when notes resolution fails");
});

test("release.sh --publish fails instead of publishing when the generator is missing", (t) => {
  const fx = setupPublishFixture(t, { withGenerator: false });
  const result = spawnSync("sh", ["scripts/release.sh", fx.version, "--publish"], {
    cwd: fx.repo,
    env: fx.env,
    encoding: "utf8",
  });
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /release notes generator is missing/);
  assert.equal(fs.existsSync(fx.ghLog), false, "gh must not run without the notes generator");
});
