package collie

import (
	"fmt"
	"net/http"
	"slices"
	"time"
)

type routerSelection struct {
	Kind, Machine, Alias, Model, Effort string
	Args                                []string
}

type routerSwitchRequest struct {
	Kind    string  `json:"kind"`
	Machine *string `json:"machine"`
	Confirm bool    `json:"confirm"`
	Alias   *string `json:"alias"` // nil inherits the current alias for the same kind
	Model   *string `json:"model"`
	Effort  *string `json:"effort"`
}

func (s *Server) superSwitchAgent(w http.ResponseWriter, r *http.Request) {
	var req routerSwitchRequest
	if !decode(w, r, &req) {
		return
	}
	kind := kinds[req.Kind]
	if (kind != "claude" && kind != "codex" && kind != "agy") || !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择并确认新的 Agent"})
		return
	}
	if !modelNameRe.MatchString(deref(req.Model)) || !modelNameRe.MatchString(deref(req.Effort)) ||
		(req.Alias != nil && *req.Alias != "" && !aliasNameRe.MatchString(*req.Alias)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "启动选项无效"})
		return
	}
	sp := s.sup
	live, confirmed := sp.liveAgents(r.Context())
	if !confirmed {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "暂时无法确认 Collie 的运行状态，请先检查设备连接"})
		return
	}
	sp.mu.Lock()
	a, alive := live[routerName]
	selection := sp.routerSelectionLocked(req, alive, a.Kind)
	sp.mu.Unlock()
	if req.Machine != nil && *req.Machine != selection.Machine {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "运行电脑的设置刚改过，请重新选择 Agent"})
		return
	}
	if err := s.agentMissing(selection.Machine, kind); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	if selection.Alias != "" {
		if _, err := s.aliasOn(r.Context(), selection.Machine, selection.Alias, kind); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}

	sp.mu.Lock()
	switch {
	case sp.routerSwitch != nil || sp.handover != nil || sp.routerLaunching || sp.dream != nil || sp.st.Settings.Paused:
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Collie 正在启动、交接或已暂停，请恢复或稍后再试"})
	case selection.Machine != sp.routerMachineLocked() || (alive && selection.Machine != sp.routerOnLocked()):
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "运行电脑的设置刚改过，请先确认在哪台电脑运行 Collie"})
	case alive && (a.Session == "" || (a.Status != "idle" && a.Status != "done") || !sp.routerAskedAt.IsZero()):
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "当前会话还不能安全交接，请等它处理完再试"})
	case alive && kinds[a.Kind] == kind && sp.sameRouterSelectionLocked(selection):
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Collie 已在使用这套启动选项"})
	case !alive && sp.routerOnLocked() != "":
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "无法确认远端会话已退出，请先到设备页检查连接"})
	case alive:
		sp.routerSwitch = &selection
		sp.changed()
		sp.mu.Unlock()
		writeJSON(w, http.StatusAccepted, map[string]bool{"handover": true})
	default:
		sp.selectAgentLocked(selection)
		sp.routerLaunchAt = time.Time{}
		sp.mu.Unlock()
		sp.ensureRouter(r.Context())
		writeJSON(w, http.StatusAccepted, map[string]bool{"handover": false})
	}
}

func (sp *Super) routerSelectionLocked(req routerSwitchRequest, alive bool, liveKind string) routerSelection {
	st := sp.st.Settings
	target := routerSelection{Kind: req.Kind, Machine: sp.routerMachineLocked()}
	sameSettingsKind := kinds[st.RouterKind] == kinds[req.Kind]
	sameLiveKind := alive && kinds[liveKind] == kinds[req.Kind]
	switch {
	case req.Alias != nil:
		target.Alias = *req.Alias
	case sameLiveKind:
		target.Alias = sp.routerLaunchLocked().Alias
		if run := sp.routerRunLocked(); run != nil {
			target.Model, target.Effort = run[0], run[1]
		}
	case !alive && sameSettingsKind:
		target.Alias, target.Model, target.Effort = st.RouterAlias, st.RouterModel, st.RouterEffort
	}
	if req.Model != nil {
		target.Model = *req.Model
	}
	if req.Effort != nil {
		target.Effort = *req.Effort
	}
	if target.Alias != "" {
		target.Model = ""
	} else if sameSettingsKind && st.RouterAlias == "" {
		target.Args = slices.Clone(st.RouterArgs)
	}
	return target
}

func (sp *Super) sameRouterSelectionLocked(target routerSelection) bool {
	run := sp.routerRunLocked()
	return sp.routerLaunchLocked().Alias == target.Alias &&
		(run == nil || *run == [2]string{target.Model, target.Effort})
}

func (sp *Super) selectAgentLocked(target routerSelection) {
	st := &sp.st.Settings
	st.RouterKind, st.RouterAlias = target.Kind, target.Alias
	st.RouterModel, st.RouterEffort, st.RouterArgs = target.Model, target.Effort, target.Args
	st.aliasesOwnModels()
	sp.routerProblem = ""
	sp.changed()
}

func (sp *Super) cancelAgentSwitchLocked(reason string) {
	sp.handover = nil
	sp.routerSwitch = nil
	sp.routerProblem = reason
	sp.addEntryLocked("event", mainThread, fmt.Sprintf("未切换 Agent。%s", reason), routerName, "error")
}
