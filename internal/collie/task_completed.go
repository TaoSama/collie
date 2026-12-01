package collie

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type completedTask struct {
	Path     string        `json:"path"`
	Title    string        `json:"title"`
	At       time.Time     `json:"at"`
	Projects []taskProject `json:"projects,omitempty"`
}

func (s *Server) superCompletedTasks(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	from, errFrom := time.Parse(time.RFC3339, query.Get("from"))
	to, errTo := time.Parse(time.RFC3339, query.Get("to"))
	if errFrom != nil || errTo != nil || !from.Before(to) || to.Sub(from) > 28*time.Hour {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "provide one local day's from and to as RFC3339 timestamps"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"tasks": s.sup.completedTasks(from, to)})
}

func (sp *Super) completedTasks(from, to time.Time) []completedTask {
	sp.mu.Lock()
	var closures []TaskFollowup
	for _, task := range sp.st.TaskFollowups {
		if task.Outcome == taskOutcomeDone && !task.ClosedAt.Before(from) && task.ClosedAt.Before(to) {
			closures = append(closures, *task)
		}
	}
	sp.mu.Unlock()
	tasks := make([]completedTask, 0, len(closures))
	dir := sp.memDir()
	for _, task := range closures {
		// An archive only counts once its source is gone. A task moved back
		// into the open folder no longer belongs in the completed list.
		if _, err := os.Lstat(filepath.Join(dir, task.Path)); !os.IsNotExist(err) {
			continue
		}
		path := taskArchivePath(task.Path)
		archive := filepath.Join(dir, path)
		info, err := os.Lstat(archive)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		body, err := os.ReadFile(archive)
		if err != nil {
			continue
		}
		tasks = append(tasks, completedTask{Path: path, Title: completedTaskTitle(path, string(body)), At: task.ClosedAt, Projects: task.Projects})
	}
	slices.SortFunc(tasks, func(a, b completedTask) int {
		if byTime := b.At.Compare(a.At); byTime != 0 {
			return byTime
		}
		return strings.Compare(a.Path, b.Path)
	})
	return tasks
}

func taskArchivePath(path string) string { return "tasks/done/" + filepath.Base(path) }

var completedTaskRef = regexp.MustCompile(`[（(][^（）()]*#?\bt[0-9]+\b[^（）()]*[）)]|#t[0-9]+\b`)
var completedTaskMarkup = strings.NewReplacer("`", "", "**", "")

func completedTaskTitle(path, text string) string {
	slug := strings.TrimSuffix(filepath.Base(path), ".md")
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if title, ok := strings.CutPrefix(line, "# "); ok && title != "" {
			if rest, found := strings.CutPrefix(title, slug); found {
				title = strings.TrimLeft(rest, " ·:：—-|")
			}
			title = strings.Join(strings.Fields(completedTaskMarkup.Replace(completedTaskRef.ReplaceAllString(title, ""))), " ")
			if title != "" {
				return title
			}
			break
		}
	}
	return slug
}
