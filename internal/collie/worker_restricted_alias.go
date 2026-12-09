package collie

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

// Restricted bot workers may launch through a configured shell alias, but
// never through the alias itself: a launcher alias commonly carries bypass
// switches and permission env that a restricted group chat must not inherit.
// Instead the alias is resolved on the machine that owns it and only its
// gateway/model environment and model flags survive an explicit allowlist.

// restrictedAliasEnvAllowlist names the only environment variables a
// restricted launch may take from a launcher alias.
var restrictedAliasEnvAllowlist = map[string]struct{}{
	"ANTHROPIC_BASE_URL":              {},
	"ANTHROPIC_AUTH_TOKEN":            {},
	"ANTHROPIC_DEFAULT_OPUS_MODEL":    {},
	"ANTHROPIC_DEFAULT_SONNET_MODEL":  {},
	"ANTHROPIC_DEFAULT_HAIKU_MODEL":   {},
	"CLAUDE_CODE_SUBAGENT_MODEL":      {},
	"CLAUDE_CODE_AUTO_COMPACT_WINDOW": {},
	"CLAUDE_AUTOCOMPACT_PCT_OVERRIDE": {},
}

const restrictedBypassEnv = "CLAUDE_CODE_EVEN_MORE_DANGEROUSLY_SKIP_PERMISSIONS"

// restrictedDeniedFlags must never appear in a restricted launch line, even
// when Collie's own args are assembled wrong.
var restrictedDeniedFlags = []string{
	"--dangerously-skip-permissions",
	"--dangerously-bypass-approvals-and-sandbox",
}

// restrictedReadOnlyTools locks the group bot agent down to read-only tools.
const restrictedReadOnlyTools = "Edit,Write,NotebookEdit"

var (
	restrictedEnvRefRe     = regexp.MustCompile(`^\$\{?[A-Za-z_][A-Za-z0-9_]*\}?`)
	restrictedEnvLiteralRe = regexp.MustCompile(`^[A-Za-z0-9 _./:?&=%@,+\[\]-]*$`)
	restrictedAliasNameRe   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	errRestrictedAliasValue = errors.New("restricted alias carries an unsafe environment value")
)

// restrictedEnvAssignment rebuilds one NAME=value word for a shell line.
// Literal segments are single-quoted; $VAR and ${VAR} references stay bare so
// the interactive shell expands them and token values never leave the machine.
func restrictedEnvAssignment(name, value string) (string, bool) {
	if name == restrictedBypassEnv {
		return "", false
	}
	if _, ok := restrictedAliasEnvAllowlist[name]; !ok || value == "" {
		return "", false
	}
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('=')
	for i := 0; i < len(value); {
		if value[i] == '$' {
			ref := restrictedEnvRefRe.FindString(value[i:])
			if ref == "" {
				return "", false
			}
			b.WriteString(ref)
			i += len(ref)
			continue
		}
		j := i
		for j < len(value) && value[j] != '$' {
			j++
		}
		literal := value[i:j]
		if !restrictedEnvLiteralRe.MatchString(literal) {
			return "", false
		}
		b.WriteString(shellQuote(literal))
		i = j
	}
	return b.String(), true
}

// restrictedAliasFlags keeps only the model and effort the alias pins.
// Everything else in its raw args is dropped, including permission and
// settings overrides.
func restrictedAliasFlags(a *LauncherAlias) []string {
	return modelArgs(a.Kind, a.Model, a.Effort)
}

// restrictedAliasLine builds the shell line that starts the agent inside a
// restricted bot worker. The alias name is never typed: its command word is
// replaced by the agent binary, with only allowlisted environment and flags.
func restrictedAliasLine(a *LauncherAlias, extraArgs []string) (string, error) {
	if a == nil || !aliasNameRe.MatchString(a.Name) || !slices.Contains(agentKinds, a.Kind) {
		return "", fmt.Errorf("invalid launcher alias for restricted launch")
	}
	if len(a.rawEnv) == 0 {
		return "", fmt.Errorf("alias %q is missing its local environment; resolve it on the machine that defines it", a.Name)
	}
	words := make([]string, 0, len(a.Env)+len(extraArgs)+3)
	for _, name := range a.Env {
		value, ok := a.rawEnv[name]
		if !ok {
			continue
		}
		assignment, ok := restrictedEnvAssignment(name, value)
		if !ok {
			continue // not on the allowlist or an unsafe value: fail shut for this variable
		}
		words = append(words, assignment)
	}
	words = append(words, a.Kind)
	words = append(words, restrictedAliasFlags(a)...)
	words = append(words, extraArgs...)
	for _, w := range words {
		if slices.Contains(restrictedDeniedFlags, w) || strings.HasPrefix(w, "--dangerously") {
			return "", fmt.Errorf("restricted launch line contains a bypass flag: %s", w)
		}
		if assign, _, ok := strings.Cut(w, "="); ok && assign == restrictedBypassEnv {
			return "", fmt.Errorf("restricted launch line contains the bypass environment switch")
		}
	}
	line, err := shellLine(words)
	if err != nil {
		return "", err
	}
	if a.Via != "" {
		line, err = shellLine([]string{a.Via, "-ic", line})
	}
	return line, err
}

type restrictedAliasLineRequest struct {
	Name string   `json:"name"`
	Kind string   `json:"kind"`
	Args []string `json:"args"`
}

type restrictedAliasLineResult struct {
	Line string `json:"line"`
}

// restrictedAliasLineHandler is the node side: the alias's unredacted
// environment exists only on the machine whose shell defines it, so the safe
// line is built there and no token value crosses the tunnel.
func (s *Server) restrictedAliasLineHandler(w http.ResponseWriter, r *http.Request) {
	var req restrictedAliasLineRequest
	if !decode(w, r, &req) || !aliasNameRe.MatchString(req.Name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid alias name"})
		return
	}
	rep, err := discoverAliases(r.Context(), s.home)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	var alias *LauncherAlias
	for i := range rep.Aliases {
		if rep.Aliases[i].Name == req.Name {
			alias = &rep.Aliases[i]
			break
		}
	}
	if alias == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "alias not found on this machine"})
		return
	}
	if req.Kind != "" && alias.Kind != req.Kind {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "alias launches a different agent kind"})
		return
	}
	line, err := restrictedAliasLine(alias, req.Args)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, restrictedAliasLineResult{Line: line})
}

// restrictedAliasLineOn resolves the safe launch line on the machine the
// worker runs on. Local aliases carry their raw environment in-process;
// remote machines build the line themselves through the node endpoint.
func (s *Server) restrictedAliasLineOn(ctx context.Context, m *Machine, a *LauncherAlias, extraArgs []string) (string, error) {
	args := slices.Clone(extraArgs)
	if m.Local {
		local := a
		if local == nil || len(local.rawEnv) == 0 {
			if a == nil {
				return "", fmt.Errorf("restricted launch requires a launcher alias")
			}
			rep, err := discoverAliases(ctx, s.home)
			if err != nil {
				return "", err
			}
			for i := range rep.Aliases {
				if rep.Aliases[i].Name == a.Name {
					local = &rep.Aliases[i]
					break
				}
			}
			if local == nil || len(local.rawEnv) == 0 {
				return "", fmt.Errorf("alias %q is not defined on this machine", a.Name)
			}
		}
		return restrictedAliasLine(local, args)
	}
	client, err := s.herdr.Client(m.ID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, aliasAskTimeout)
	defer cancel()
	var out restrictedAliasLineResult
	if err := nodeJSON(ctx, client, http.MethodPost, "/api/aliases/restricted-line",
		restrictedAliasLineRequest{Name: a.Name, Kind: a.Kind, Args: args}, &out); err != nil {
		return "", err
	}
	return out.Line, nil
}

// startRestrictedBotAgent creates the sandbox workspace and types the safe
// restricted alias line. No trust pre-write happens: the line never carries
// bypass permissions, so the agent starts with its ordinary approval dialogs.
func (s *Server) startRestrictedBotAgent(ctx context.Context, m *Machine, herdrKind, name, cwd, label string,
	a *LauncherAlias, line string) (paneID, wsID string, err error) {
	if err := s.agentMissing(m.ID, herdrKind); err != nil {
		return "", "", err
	}
	wsID, paneID, err = s.herdr.createWorkspace(ctx, m.ID, cwd, label, nil)
	if err != nil {
		return "", "", err
	}
	notifyWorkspaceCreated(ctx, paneID, wsID)
	if ctx.Err() != nil {
		return paneID, wsID, ctx.Err()
	}
	before, err := s.waitPrompt(ctx, paneID)
	if err != nil {
		return paneID, wsID, err
	}
	if err := s.herdr.Type(ctx, paneID, line); err != nil {
		return paneID, wsID, err
	}
	err = s.awaitAgent(ctx, paneID, name, herdrKind, before)
	s.noteStarted(paneID, name, err)
	return paneID, wsID, err
}
