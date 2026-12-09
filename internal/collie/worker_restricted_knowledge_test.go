package collie

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func writeMirrorFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// allowTreeRemoval restores write permissions so the test TempDir cleanup can
// delete the deliberately read-only knowledge mount.
func allowTreeRemoval(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				_ = os.Chmod(path, 0o700)
			} else {
				_ = os.Chmod(path, 0o600)
			}
			return nil
		})
	})
}

func TestMountRestrictedKnowledgeNoMirrorRoot(t *testing.T) {
	collieHome := t.TempDir()
	t.Setenv("COLLIE_HOME", collieHome)
	sandbox := filepath.Join(collieHome, restrictedWorkerRoot, restrictedWorkerKey("conv-a"))
	if err := os.MkdirAll(sandbox, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := mountRestrictedKnowledge(sandbox); err != nil {
		t.Fatalf("a missing mirror root must be a no-op: %v", err)
	}
	entries, err := os.ReadDir(sandbox)
	if err != nil || len(entries) != 0 {
		t.Fatalf("sandbox changed without mirrors: %v %v", entries, err)
	}
}

func TestMountRestrictedKnowledgeCopiesCleanReadonlyTree(t *testing.T) {
	collieHome := t.TempDir()
	t.Setenv("COLLIE_HOME", collieHome)
	mirror := filepath.Join(collieHome, restrictedKnowledgeRoot, "duomu-public")
	writeMirrorFile(t, filepath.Join(mirror, "README.md"), "# duomu")
	writeMirrorFile(t, filepath.Join(mirror, "docs", "guide.md"), "guide")
	writeMirrorFile(t, filepath.Join(mirror, "CLAUDE.local.md"), "private")
	writeMirrorFile(t, filepath.Join(mirror, ".env"), "SECRET=x")
	writeMirrorFile(t, filepath.Join(mirror, ".env.production"), "SECRET=y")
	writeMirrorFile(t, filepath.Join(mirror, "deploy", "server.pem"), "key")
	writeMirrorFile(t, filepath.Join(mirror, "deploy", "service.key"), "key")
	if err := os.MkdirAll(filepath.Join(mirror, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeMirrorFile(t, filepath.Join(mirror, ".git", "config"), "[remote] token")

	sandbox := filepath.Join(collieHome, restrictedWorkerRoot, restrictedWorkerKey("conv-b"))
	if err := os.MkdirAll(sandbox, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := mountRestrictedKnowledge(sandbox); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(sandbox, "duomu-public")
	allowTreeRemoval(t, target)
	for _, denied := range []string{"CLAUDE.local.md", ".env", ".env.production", ".git", filepath.Join("deploy", "server.pem"), filepath.Join("deploy", "service.key")} {
		if _, err := os.Lstat(filepath.Join(target, denied)); !os.IsNotExist(err) {
			t.Fatalf("denied path %q was copied: %v", denied, err)
		}
	}
	for _, want := range []struct {
		rel, content string
	}{
		{"README.md", "# duomu"},
		{filepath.Join("docs", "guide.md"), "guide"},
	} {
		b, err := os.ReadFile(filepath.Join(target, want.rel))
		if err != nil || string(b) != want.content {
			t.Fatalf("public file %q missing or changed: %q %v", want.rel, b, err)
		}
	}
	// Real files, never symlinks, and the whole tree is read-only.
	err := filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			t.Fatalf("symlink reached the sandbox: %s", path)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			if info.Mode().Perm() != restrictedKnowledgeDirMode {
				t.Errorf("dir %s perm = %o", path, info.Mode().Perm())
			}
		} else if info.Mode().Perm() != restrictedKnowledgeFileMode {
			t.Errorf("file %s perm = %o", path, info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMountRestrictedKnowledgeRejectsSymlinks(t *testing.T) {
	collieHome := t.TempDir()
	t.Setenv("COLLIE_HOME", collieHome)
	mirror := filepath.Join(collieHome, restrictedKnowledgeRoot, "duomu-public")
	writeMirrorFile(t, filepath.Join(mirror, "README.md"), "ok")
	outside := filepath.Join(collieHome, "CLAUDE.local.md")
	writeMirrorFile(t, outside, "private")
	if err := os.Symlink(outside, filepath.Join(mirror, "sneaky.md")); err != nil {
		t.Fatal(err)
	}
	sandbox := filepath.Join(collieHome, restrictedWorkerRoot, restrictedWorkerKey("conv-c"))
	if err := os.MkdirAll(sandbox, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := mountRestrictedKnowledge(sandbox); err == nil {
		t.Fatal("a symlinked mirror entry must fail closed")
	}
	if _, err := os.Lstat(filepath.Join(sandbox, "duomu-public")); !os.IsNotExist(err) {
		t.Fatalf("partial copy must be removed on failure: %v", err)
	}
}

func TestMountRestrictedKnowledgeSkipsExistingTarget(t *testing.T) {
	collieHome := t.TempDir()
	t.Setenv("COLLIE_HOME", collieHome)
	mirror := filepath.Join(collieHome, restrictedKnowledgeRoot, "duomu-public")
	writeMirrorFile(t, filepath.Join(mirror, "README.md"), "new")
	sandbox := filepath.Join(collieHome, restrictedWorkerRoot, restrictedWorkerKey("conv-d"))
	if err := os.MkdirAll(filepath.Join(sandbox, "duomu-public"), 0o700); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(sandbox, "duomu-public", "kept.txt")
	writeMirrorFile(t, custom, "keep")
	if err := mountRestrictedKnowledge(sandbox); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(custom)
	if err != nil || string(b) != "keep" {
		t.Fatalf("existing mount was overwritten: %q %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(sandbox, "duomu-public", "README.md")); !os.IsNotExist(err) {
		t.Fatal("existing target should be left untouched, not merged")
	}
}

func TestMountRestrictedKnowledgeRejectsCommonCredentials(t *testing.T) {
	collieHome := t.TempDir()
	t.Setenv("COLLIE_HOME", collieHome)
	mirror := filepath.Join(collieHome, restrictedKnowledgeRoot, "duomu-public")
	denied := []string{
		filepath.Join(".ssh", "id_rsa"),
		filepath.Join(".ssh", "id_ed25519"),
		filepath.Join(".ssh", "config"),
		filepath.Join(".credentials", "token"),
		filepath.Join(".aws", "credentials"),
		filepath.Join(".gnupg", "secring.gpg"),
		filepath.Join(".docker", "config.json"),
		filepath.Join(".kube", "config"),
		filepath.Join(".claude", ".credentials.json"),
		filepath.Join("deploy", "service.p12"),
		filepath.Join("deploy", "bundle.pfx"),
		filepath.Join("deploy", "signing.keystore"),
		filepath.Join("deploy", "signing.jks"),
		"vault.kdbx",
		"putty.ppk",
		".npmrc",
		".netrc",
		".pypirc",
		".envrc",
		".git-credentials",
		".credentials.json",
		"credentials.json",
		"service_account.json",
		"service_account_prod.json",
	}
	for _, rel := range denied {
		writeMirrorFile(t, filepath.Join(mirror, rel), "secret")
	}
	// The whole .ssh directory is excluded, public keys included: a sandbox
	// never needs any SSH material to read public docs.
	writeMirrorFile(t, filepath.Join(mirror, "README.md"), "public")
	// .claude as a whole stays readable; only its credential basename is denied.
	writeMirrorFile(t, filepath.Join(mirror, ".claude", "settings.json"), "{}")
	writeMirrorFile(t, filepath.Join(mirror, ".claude", ".credentials.json"), "secret")

	sandbox := filepath.Join(collieHome, restrictedWorkerRoot, restrictedWorkerKey("conv-cred"))
	if err := os.MkdirAll(sandbox, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := mountRestrictedKnowledge(sandbox); err != nil {
		t.Fatalf("denied names are skipped, not fatal: %v", err)
	}
	target := filepath.Join(sandbox, "duomu-public")
	allowTreeRemoval(t, target)
	for _, rel := range denied {
		if _, err := os.Lstat(filepath.Join(target, rel)); !os.IsNotExist(err) {
			t.Fatalf("credential path %q reached the sandbox: %v", rel, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(target, ".ssh")); !os.IsNotExist(err) {
		t.Fatal("the .ssh directory must be excluded wholesale")
	}
	if _, err := os.Lstat(filepath.Join(target, ".claude", "settings.json")); err != nil {
		t.Fatalf("non-credential files under .claude must stay readable: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(target, ".claude", ".credentials.json")); !os.IsNotExist(err) {
		t.Fatal(".claude/.credentials.json must be refused")
	}
	if _, err := os.Lstat(filepath.Join(target, "README.md")); err != nil {
		t.Fatalf("public README was wrongly refused: %v", err)
	}
}

func TestRestrictedWorkerDirMountsKnowledge(t *testing.T) {
	collieHome := t.TempDir()
	t.Setenv("COLLIE_HOME", collieHome)
	mirror := filepath.Join(collieHome, restrictedKnowledgeRoot, "duomu-public")
	writeMirrorFile(t, filepath.Join(mirror, "README.md"), "# public")
	dir, err := makeRestrictedWorkerDir(restrictedWorkerKey("conv-e"))
	if err != nil {
		t.Fatal(err)
	}
	allowTreeRemoval(t, filepath.Join(dir, "duomu-public"))
	b, err := os.ReadFile(filepath.Join(dir, "duomu-public", "README.md"))
	if err != nil || string(b) != "# public" {
		t.Fatalf("sandbox missing mounted knowledge: %q %v", b, err)
	}
}
