package collie

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const workspaceSearchLimit = 256

// workspaceFiles finds a requested relative path under immediate Git worktrees.
// The normal preview handler still reads the selected file.
func (s *Server) workspaceFiles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	workspace, rel := strings.TrimSpace(q.Get("workspace")), strings.TrimSpace(q.Get("rel"))
	if workspace == "" || !fs.ValidPath(rel) || rel == "." || strings.Contains(rel, "\\") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "工作区或文件相对路径无效"})
		return
	}
	base := s.expand(workspace)
	root, err := os.OpenRoot(base)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "打不开这个工作区"})
		return
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "打不开这个工作区"})
		return
	}
	defer dir.Close()
	entries, err := dir.ReadDir(workspaceSearchLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "读取工作区失败"})
		return
	}
	if len(entries) > workspaceSearchLimit {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "工作区目录过多，请从更具体的目录打开文件"})
		return
	}

	matches := []string{}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if _, err := root.Lstat(filepath.Join(entry.Name(), ".git")); err != nil {
			continue
		}
		path := filepath.Join(entry.Name(), rel)
		if info, err := root.Stat(path); err == nil && info.Mode().IsRegular() {
			matches = append(matches, s.tilde(filepath.Join(base, path)))
		}
	}
	slices.Sort(matches)
	writeJSON(w, http.StatusOK, map[string]any{"candidates": matches})
}
