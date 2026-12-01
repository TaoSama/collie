package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var deliveryPRPath = regexp.MustCompile(`^/([A-Za-z0-9-]+/[A-Za-z0-9_.-]+)/pull/([1-9][0-9]*)/?$`)
var deliveryRepoPath = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$`)

type deliveryPRRef struct {
	repo   string
	number int
}

func (p deliveryPRRef) URL() string {
	if p.number == 0 {
		return ""
	}
	return fmt.Sprintf("https://github.com/%s/pull/%d", p.repo, p.number)
}

func parseDeliveryPR(raw string) deliveryPRRef {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") || u.User != nil {
		return deliveryPRRef{}
	}
	parts := deliveryPRPath.FindStringSubmatch(u.Path)
	if parts == nil || !validDeliveryRepo(parts[1]) {
		return deliveryPRRef{}
	}
	n, err := strconv.Atoi(parts[2])
	if err != nil {
		return deliveryPRRef{}
	}
	return deliveryPRRef{parts[1], n}
}

func validDeliveryRepo(repo string) bool {
	name := filepath.Base(repo)
	return name != "." && name != ".." && deliveryRepoPath.MatchString(repo)
}

func deliveryGitHubRepo(remote string) string {
	remote = strings.TrimSpace(remote)
	if path, ok := strings.CutPrefix(remote, "git@github.com:"); ok {
		remote = "ssh://git@github.com/" + path
	} else if path, ok := strings.CutPrefix(remote, "github.com:"); ok {
		remote = "ssh://github.com/" + path
	}
	u, err := url.Parse(remote)
	if err != nil || !strings.EqualFold(u.Host, "github.com") || (u.Scheme != "https" && u.Scheme != "ssh") {
		return ""
	}
	repo := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	if !validDeliveryRepo(repo) {
		return ""
	}
	return strings.ToLower(repo)
}

type deliveryPull struct {
	URL        string `json:"url"`
	Title      string `json:"title"`
	Number     int    `json:"number"`
	Repository string `json:"repository"`
	Body       string `json:"body,omitempty"`
	Status     string `json:"status"`
	Head       string `json:"head"`
	Base       string `json:"base"`
	Additions  int    `json:"additions"`
	Deletions  int    `json:"deletions"`
	Files      int    `json:"files"`
}

type githubPull struct {
	Number int    `json:"number"`
	URL    string `json:"html_url"`
	Title  string `json:"title"`
	Body   string `json:"body_text"`
	State  string `json:"state"`
	Draft  bool   `json:"draft"`
	Merged bool   `json:"merged"`
	Head   struct {
		SHA  string `json:"sha"`
		Ref  string `json:"ref"`
		Repo struct {
			Name string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref  string `json:"ref"`
		Repo struct {
			Name string `json:"full_name"`
		} `json:"repo"`
	} `json:"base"`
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
	Files     int `json:"changed_files"`
}

func deliveryGit(ctx context.Context, cwd string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = cwd
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func deliveryGitHub(ctx context.Context, endpoint string, out any, params ...string) error {
	args := append([]string{"api", "--hostname", "github.com", "--method", "GET", endpoint}, params...)
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
	raw, err := cmd.Output()
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func readDeliveryPull(ctx context.Context, ref deliveryPRRef) (taskDelivery, error) {
	var pr githubPull
	err := deliveryGitHub(ctx, fmt.Sprintf("repos/%s/pulls/%d", ref.repo, ref.number), &pr, "-H", "Accept: application/vnd.github.text+json")
	if err != nil {
		return taskDelivery{}, err
	}
	got := parseDeliveryPR(pr.URL)
	if got.number != ref.number || pr.Number != ref.number || !strings.EqualFold(got.repo, ref.repo) {
		return taskDelivery{}, errors.New("GitHub returned a different PR")
	}
	status := pr.State
	if pr.Merged {
		status = "merged"
	} else if pr.Draft && status == "open" {
		status = "draft"
	}
	return taskDelivery{Status: "linked", PR: &deliveryPull{
		URL: got.URL(), Title: pr.Title, Repository: filepath.Base(got.repo), Number: got.number,
		Body: pr.Body, Status: status, Head: pr.Head.SHA, Base: pr.Base.Ref,
		Additions: pr.Additions, Deletions: pr.Deletions, Files: pr.Files,
	}}, nil
}

func (s *Server) readTaskDelivery(ctx context.Context, req taskDeliveryRequest) (taskDelivery, error) {
	if req.PR != "" {
		ref := parseDeliveryPR(req.PR)
		if ref.number == 0 {
			return taskDelivery{}, errors.New("invalid GitHub PR")
		}
		return readDeliveryPull(ctx, ref)
	}
	unknown := taskDelivery{Status: "unknown"}
	if req.Cwd == "" || s.isWorkbenchRouterDir(req.Cwd) {
		return unknown, nil
	}
	cwd := s.expand(req.Cwd)
	common, err := deliveryGit(ctx, cwd, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return unknown, nil
	}
	pushes := s.deliveryPushes(ctx, req, cwd)
	// A terminal command can use a linked worktree, while the pane keeps
	// the original checkout as its directory.
	seen := map[string]bool{cwd: true}
	for _, push := range slices.Backward(pushes) {
		if seen[push.Dir] {
			continue
		}
		seen[push.Dir] = true
		if other, err := deliveryGit(ctx, push.Dir, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil && other == common {
			if result, err := discoverDeliveryPull(ctx, push.Dir, pushes); err == nil && result.PR != nil {
				return result, nil
			}
		}
	}
	return discoverDeliveryPull(ctx, cwd, pushes)
}

func discoverDeliveryPull(ctx context.Context, cwd string, pushes []deliveryPush) (taskDelivery, error) {
	unknown := taskDelivery{Status: "unknown"}
	branch, err := deliveryGit(ctx, cwd, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return unknown, nil
	}
	head, err := deliveryGit(ctx, cwd, "rev-parse", "HEAD")
	if err != nil {
		return unknown, nil
	}
	remotes, err := deliveryGit(ctx, cwd, "remote", "-v")
	if err != nil {
		return unknown, nil
	}
	repos := map[string]string{} // repository → remote used for its tracking reflog
	for line := range strings.SplitSeq(remotes, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[2] != "(fetch)" {
			continue
		}
		if repo := deliveryGitHubRepo(fields[1]); repo != "" {
			repos[repo] = fields[0]
		}
	}
	if len(repos) == 0 {
		return unknown, nil
	}
	var match deliveryPRRef
	hasCandidate := false
	var queryErr error
	for base := range repos {
		for headRepo, remote := range repos {
			owner, _, _ := strings.Cut(headRepo, "/")
			var prs []githubPull
			endpoint := "repos/" + base + "/pulls"
			if err := deliveryGitHub(ctx, endpoint, &prs, "-f", "head="+owner+":"+branch, "-f", "state=all", "-f", "per_page=100"); err != nil {
				queryErr = err
				continue
			}
			if len(prs) == 100 {
				hasCandidate = true
			}
			for _, pr := range prs {
				if pr.Head.Ref != branch || !strings.EqualFold(pr.Head.Repo.Name, headRepo) || !strings.EqualFold(pr.Base.Repo.Name, base) {
					continue
				}
				hasCandidate = true
				if pr.Head.SHA != head || !pushedDeliveryHead(ctx, cwd, branch, head, headRepo, remote, pushes) {
					continue
				}
				ref := deliveryPRRef{base, pr.Number}
				if match.number != 0 && match != ref {
					return unknown, nil
				}
				match = ref
			}
		}
	}
	if queryErr != nil {
		return unknown, queryErr
	}
	if match.number != 0 {
		result, err := readDeliveryPull(ctx, match)
		// A push can race the separate details request.
		if err == nil && result.PR.Head != head {
			return unknown, nil
		}
		return result, err
	}
	if hasCandidate {
		return unknown, nil
	}
	return taskDelivery{Status: "none"}, nil
}

func pushedDeliveryHead(ctx context.Context, cwd, branch, head, repo, remote string, pushes []deliveryPush) bool {
	for _, p := range slices.Backward(pushes) {
		if p.Dir != cwd || p.Repo != repo || p.Branch != branch {
			continue
		}
		// An ordinary push prints its new object name. For a new branch Git
		// prints no SHA, so use the tracking ref's timestamped push entry.
		if p.Head != "" {
			if strings.HasPrefix(head, p.Head) {
				resolved, err := deliveryGit(ctx, cwd, "rev-parse", "--verify", p.Head+"^{commit}")
				if err == nil && resolved == head {
					return true
				}
			}
			continue
		}
		ref := "refs/remotes/" + remote + "/" + branch
		log, err := deliveryGit(ctx, cwd, "reflog", "show", "-20", "--date=unix", "--format=%H%x09%gD%x09%gs", ref)
		if err == nil && deliveryPushReflog(log, head, p.Started, p.Finished) {
			return true
		}
	}
	return false
}

func deliveryPushReflog(log, sha string, start, finish time.Time) bool {
	for line := range strings.SplitSeq(log, "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) != 3 || parts[0] != sha || parts[2] != "update by push" {
			continue
		}
		_, stamp, ok := strings.Cut(parts[1], "@{")
		sec, err := strconv.ParseInt(strings.TrimSuffix(stamp, "}"), 10, 64)
		if ok && err == nil && sec >= start.Unix() && sec <= finish.Unix() {
			return true
		}
	}
	return false
}
