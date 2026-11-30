package collie

import (
	"fmt"
	"net/http"
	"time"
)

func (s *Server) superSwitchAgent(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind    string `json:"kind"`
		Confirm bool   `json:"confirm"`
	}
	if !decode(w, r, &req) {
		return
	}
	kind := kinds[req.Kind]
	if (kind != "claude" && kind != "codex" && kind != "agy") || !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择并确认新的 Agent"})
		return
	}
	sp := s.sup
	live, confirmed := sp.liveAgents(r.Context())
	if !confirmed {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "暂时无法确认 Collie 的运行状态，请先检查设备连接"})
		return
	}
	sp.mu.Lock()
	machine := sp.routerMachineLocked()
	sp.mu.Unlock()
	if err := s.agentMissing(machine, kind); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	sp.mu.Lock()
	a, alive := live[routerName]
	switch {
	case sp.routerSwitch != "" || sp.handover != nil || sp.routerLaunching || sp.dream != nil || sp.st.Settings.Paused:
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Collie 正在启动、交接或已暂停，请恢复或稍后再试"})
	case machine != sp.routerMachineLocked() || (alive && machine != sp.routerOnLocked()):
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "运行电脑的设置刚改过，请先确认在哪台电脑运行 Collie"})
	case alive && (a.Session == "" || (a.Status != "idle" && a.Status != "done") || !sp.routerAskedAt.IsZero()):
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "当前会话还不能安全交接，请等它处理完再试"})
	case alive && kinds[a.Kind] == kind:
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Collie 已在使用这个 Agent"})
	case !alive && sp.routerOnLocked() != "":
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "无法确认远端会话已退出，请先到设备页检查连接"})
	case alive:
		sp.routerSwitch = req.Kind
		sp.changed()
		sp.mu.Unlock()
		writeJSON(w, http.StatusAccepted, map[string]bool{"handover": true})
	default:
		sp.selectAgentLocked(req.Kind)
		sp.routerLaunchAt = time.Time{}
		sp.mu.Unlock()
		sp.ensureRouter(r.Context())
		writeJSON(w, http.StatusAccepted, map[string]bool{"handover": false})
	}
}

func (sp *Super) selectAgentLocked(kind string) {
	st := &sp.st.Settings
	if kinds[st.RouterKind] != kinds[kind] {
		st.RouterKind = kind
		st.RouterAlias, st.RouterModel, st.RouterEffort = "", "", ""
		st.RouterArgs = nil
	}
	sp.routerProblem = ""
	sp.changed()
}

func (sp *Super) cancelAgentSwitchLocked(reason string) {
	sp.handover = nil
	sp.routerSwitch = ""
	sp.routerProblem = reason
	sp.addEntryLocked("event", mainThread, fmt.Sprintf("未切换 Agent。%s", reason), routerName, "error")
}
