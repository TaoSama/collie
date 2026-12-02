package collie

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------- recall

// Show renders any object by id with links to related ids (chain of recall).
func (sp *Super) Show(id string, before int64) (string, bool) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	var b strings.Builder
	t := sp.st.trigger(id)
	if t == nil && sp.db != nil {
		var err error
		if t, err = triggerByID(sp.db, id); err != nil {
			log.Printf("show %s: %v", id, err)
		}
	}
	if t != nil {
		if isLarkSource(t.Source) {
			fmt.Fprintf(&b, "trigger %s · 飞书请求资料（每行缩进）\nthread: %s\n", t.ID, t.Thread)
			writeInboxHref(&b, t.Thread)
			b.WriteString(indent(larkPromptData(t.Text), "  ") + "\n")
			return b.String(), true
		}
		fmt.Fprintf(&b, "trigger %s\nsource: %s  thread: %s  from: %s  at: %s  status: %s  action: %s\n", t.ID, t.Source, t.Thread, t.From, t.At.Format(time.RFC3339), t.Status, t.Action)
		if t.Ref != "" {
			fmt.Fprintf(&b, "ref: %s\n", t.Ref)
		}
		if t.LarkRequestTrigger != "" {
			fmt.Fprintf(&b, "original Feishu request: #%s\n", t.LarkRequestTrigger)
		}
		writeInboxHref(&b, t.Thread)
		fmt.Fprintf(&b, "\n%s\n", t.Text)
		return b.String(), true
	}
	if out, ok := sp.showThreadLocked(id, before); ok {
		return out, true
	}
	if w := sp.st.Workers[id]; w != nil {
		fmt.Fprintf(&b, "worker %s (%s)\nstatus: %s  thread: %s  pane: %s  cwd: %s\ncreated: %s by %s\n", w.Name, w.Kind, w.Status, w.Thread, w.PaneID, w.Cwd, w.CreatedAt.Format("01-02 15:04"), w.CreatedBy)
		if w.LarkRequestTrigger != "" {
			fmt.Fprintf(&b, "original Feishu request: #%s\n", w.LarkRequestTrigger)
		}
		fmt.Fprintf(&b, "\ntask:\n%s\n", w.Task)
		if w.LastReport != "" {
			fmt.Fprintf(&b, "\nlast report (%s):\n%s\n", w.ReportAt.Format("01-02 15:04"), w.LastReport)
		}
		if w.Note != "" {
			fmt.Fprintf(&b, "\nnote: %s\n", w.Note)
		}
		if w.PaneID != "" {
			pane, _ := split(w.PaneID)
			fmt.Fprintf(&b, "\nterminal: herdr pane read %s --source recent-unwrapped --lines 80 (on the worker’s computer)\n", pane)
		}
		return b.String(), true
	}
	return "", false
}

func (sp *Super) List() string {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	var b strings.Builder
	b.WriteString("machines (pass the name to `collie spawn -machine`):\n")
	for _, m := range sp.s.herdr.Machines() {
		state := "online"
		if !m.Local && !m.Online {
			state = "offline"
		}
		id := m.ID
		if m.Local {
			id = "hub"
		}
		fmt.Fprintf(&b, "  %-14s %-8s %s  home=%s\n", id, state, m.Name, m.Home)
	}
	b.WriteString("workers:\n")
	names := make([]string, 0, len(sp.st.Workers))
	for n := range sp.st.Workers {
		names = append(names, n)
	}
	sort.Strings(names)
	any := false
	for _, n := range names {
		w := sp.st.Workers[n]
		if w.Ended && time.Since(w.CreatedAt) > 24*time.Hour {
			continue
		}
		any = true
		fmt.Fprintf(&b, "  %-14s %-8s %-8s thread=%s  %s\n", w.Name, w.Kind, w.Status, w.Thread, clip(firstLine(w.Task), 70))
	}
	if !any {
		b.WriteString("  (none)\n")
	}
	b.WriteString("threads:\n")
	ths := make([]*Thread, 0, len(sp.st.Threads))
	for _, th := range sp.st.Threads {
		ths = append(ths, th)
	}
	sort.Slice(ths, func(i, j int) bool { return ths[i].LastAt.After(ths[j].LastAt) })
	for i, th := range ths {
		if i >= 12 {
			break
		}
		fmt.Fprintf(&b, "  %-28s last=%s subscribers=%s\n", th.ID, th.LastAt.Format("01-02 15:04"), strings.Join(th.Subscribers, ","))
	}
	b.WriteString("timers:\n")
	for _, t := range sp.st.Timers {
		if t.Enabled {
			fmt.Fprintf(&b, "  %s %q next=%s → %s\n", t.ID, t.Spec, t.NextRun.Format("01-02 15:04"), clip(t.Text, 60))
		}
	}
	return b.String()
}

// stableBin returns a path to this binary that agents can keep calling. A
// `go run` build lives in a temp dir that vanishes on restart, so in that case
// copy the executable to ~/.collie/bin/collie and hand out that path instead.
