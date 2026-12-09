package collie

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Read-only public knowledge mirrors for restricted external-turn sandboxes.
//
// A machine may place clean public checkouts under
// <collie data>/knowledge-mirrors/<mount>/. When a restricted sandbox is
// created, every mirror is copied as real read-only files into
// ext-sandbox/<key>/<mount>/, never as a symlink, with private and
// credential-bearing names refused. The worker prompt's working-directory
// limit then still reaches the public sources, because they live inside it.

const (
	restrictedKnowledgeRoot     = "knowledge-mirrors"
	restrictedKnowledgeMaxBytes = 512 << 20
	restrictedKnowledgeFileMode = 0o444
	restrictedKnowledgeDirMode  = 0o555
)

var knowledgeMountNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// knowledgeNameDenied names content that must never be copied into a sandbox:
// private instructions, VCS metadata, credential stores, private keys and
// client certificate bundles. Matched by basename at any depth, so a nested
// .ssh/id_rsa is refused just like a top-level one.
func knowledgeNameDenied(name string) bool {
	switch {
	case name == "CLAUDE.local.md", name == ".git", name == ".env":
		return true
	case strings.HasPrefix(name, ".env."):
		return true
	case name == ".ssh" || name == ".credentials" || name == ".aws" || name == ".gnupg" ||
		name == ".docker" || name == ".kube":
		return true
	case name == ".npmrc" || name == ".netrc" || name == ".pypirc" || name == ".envrc" ||
		name == ".git-credentials" || name == ".credentials.json" ||
		name == "credentials.json" || name == "service_account.json":
		return true
	case strings.HasPrefix(name, "service_account") && strings.HasSuffix(name, ".json"):
		return true
	case strings.HasPrefix(name, "id_") && !strings.Contains(name, ".pub"):
		return true // OpenSSH private keys: id_rsa, id_ed25519, id_ecdsa, id_dsa
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pem", ".key", ".p12", ".pfx", ".keystore", ".jks", ".kdbx", ".ppk":
		return true
	}
	return false
}

// mountRestrictedKnowledge copies every configured mirror into sandboxDir.
// A missing mirror root is a normal no-op; anything suspicious inside an
// existing mirror fails closed.
func mountRestrictedKnowledge(sandboxDir string) error {
	root := filepath.Join(collieDir(), restrictedKnowledgeRoot)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read knowledge mirrors: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || !knowledgeMountNameRe.MatchString(entry.Name()) {
			continue
		}
		target := filepath.Join(sandboxDir, entry.Name())
		if _, err := os.Lstat(target); err == nil {
			continue // populated on an earlier launch; never overwrite a live sandbox
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := copyKnowledgeMirror(filepath.Join(root, entry.Name()), target); err != nil {
			return fmt.Errorf("mount knowledge mirror %q: %w", entry.Name(), err)
		}
	}
	return nil
}

func copyKnowledgeMirror(source, target string) error {
	var copied int64
	var dirs []string
	walkErr := filepath.WalkDir(source, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		name := d.Name()
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlinks are not allowed in a knowledge mirror: %s", rel)
		}
		if knowledgeNameDenied(name) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		dest := target
		if rel != "." {
			dest = filepath.Join(target, rel)
		}
		if d.IsDir() {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
			dirs = append(dirs, dest)
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("only regular files are allowed: %s", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		copied += info.Size()
		if copied > restrictedKnowledgeMaxBytes {
			return fmt.Errorf("knowledge mirror exceeds %d bytes", restrictedKnowledgeMaxBytes)
		}
		return copyReadonlyFile(path, dest)
	})
	if walkErr != nil {
		os.RemoveAll(target)
		return walkErr
	}
	// Lock the tree only after every file is in place.
	for _, dir := range dirs {
		if err := os.Chmod(dir, restrictedKnowledgeDirMode); err != nil {
			os.RemoveAll(target)
			return err
		}
	}
	return os.Chmod(target, restrictedKnowledgeDirMode)
}

func copyReadonlyFile(source, dest string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, restrictedKnowledgeFileMode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
