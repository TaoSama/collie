package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const nodeTaskDeliveryPath = "/api/task-delivery"
const taskDeliveryTimeout = 15 * time.Second

type taskDelivery struct {
	Status string        `json:"status"`
	PR     *deliveryPull `json:"pr,omitempty"`
}

type taskDeliveryRequest struct {
	PR      string    `json:"pr,omitempty"`
	Cwd     string    `json:"cwd,omitempty"`
	Session string    `json:"session,omitempty"`
	Kind    string    `json:"kind,omitempty"`
	Since   time.Time `json:"since,omitzero"`
}

func (s *Server) nodeTaskDelivery(w http.ResponseWriter, r *http.Request) {
	var req taskDeliveryRequest
	if decode(w, r, &req) {
		result, err := s.readTaskDelivery(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "暂时无法读取 GitHub PR"})
			return
		}
		writeJSON(w, http.StatusOK, result)
	}
}

func (s *Server) taskDeliveryOn(ctx context.Context, machine string, req taskDeliveryRequest) (taskDelivery, error) {
	if machine == "" {
		return s.readTaskDelivery(ctx, req)
	}
	var out taskDelivery
	client, err := s.herdr.Client(machine)
	if err == nil {
		err = nodeJSON(ctx, client, http.MethodPost, nodeTaskDeliveryPath, req, &out)
	}
	return out, err
}

type deliveryBinding struct {
	URL     string `json:"url"`
	Machine string `json:"machine"`
}

// Resolve task and worker on the hub. The browser supplies neither a directory
// nor a node address. A manually linked PR stays with the task on reassignment.
func (s *Server) superTaskDelivery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if master, device := s.identity(r); !master && (device == nil || device.Kind != "browser") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "请在 Collie 网页中查看交付"})
		return
	}
	path := r.URL.Query().Get("path")
	var manual string
	if r.Method == http.MethodPost {
		var form struct {
			URL string `json:"url"`
		}
		if !decode(w, r, &form) {
			return
		}
		manual = parseDeliveryPR(form.URL).URL()
		if manual == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请粘贴 GitHub PR 链接"})
			return
		}
	}

	sp := s.sup
	if !validTaskPath(path) || !deliveryTaskExists(sp, path) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到任务"})
		return
	}
	task, worker, binding, err := sp.taskDeliverySnapshot(path)
	if errors.Is(err, errTaskMissing) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到任务"})
		return
	}
	if err != nil {
		queuedWriteError(w, err)
		return
	}
	var req taskDeliveryRequest
	var machine string
	if worker != nil {
		machine = worker.Machine
		req = taskDeliveryRequest{Cwd: worker.Cwd, Session: worker.Session, Kind: worker.Kind, Since: task.DeliverySince}
	}
	if manual != "" {
		req = taskDeliveryRequest{PR: manual}
	} else if binding.URL != "" {
		req = taskDeliveryRequest{PR: binding.URL}
		machine = binding.Machine
	}

	ctx, cancel := context.WithTimeout(r.Context(), taskDeliveryTimeout)
	defer cancel()
	result, err := s.taskDeliveryOn(ctx, machine, req)
	// The worker's node may hold access to a private repository. Try the
	// hub's credentials too when checking a URL someone explicitly supplied.
	if err != nil && machine != "" && req.PR != "" {
		machine = ""
		result, err = s.taskDeliveryOn(ctx, machine, req)
	}
	if err != nil && manual != "" {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "无法读取此 PR，请检查链接及 GitHub 访问权限"})
		return
	}
	if err != nil {
		result = taskDelivery{Status: "unknown"}
	}
	if manual != "" {
		if err := sp.saveDeliveryBinding(path, binding, deliveryBinding{URL: manual, Machine: machine}); err != nil {
			switch {
			case errors.Is(err, errTaskMissing):
				writeJSON(w, http.StatusConflict, map[string]string{"error": "任务已关闭"})
			case errors.Is(err, errTaskConflict):
				writeJSON(w, http.StatusConflict, map[string]string{"error": "PR 绑定已有更新，请重新打开交付"})
			default:
				queuedWriteError(w, err)
			}
			return
		}
	} else if req.PR == "" {
		// An explicit binding or worker reassignment can win while the node
		// is querying GitHub. Discard the stale discovery in that case.
		current, currentWorker, bound, err := sp.taskDeliverySnapshot(path)
		if err != nil || bound.URL != "" || !current.DeliverySince.Equal(task.DeliverySince) ||
			worker != nil && (currentWorker == nil || *currentWorker != *worker) {
			result = taskDelivery{Status: "unknown"}
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func deliveryTaskExists(sp *Super, path string) bool {
	info, err := os.Stat(filepath.Join(sp.memDir(), path))
	return err == nil && info.Mode().IsRegular()
}

type deliveryWorker struct {
	Machine, Cwd, Session, Kind string
}

func (sp *Super) taskDeliverySnapshot(path string) (TaskFollowup, *deliveryWorker, deliveryBinding, error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	var task TaskFollowup
	var worker *deliveryWorker
	if t := sp.st.TaskFollowups[path]; t != nil {
		if !t.ClosedAt.IsZero() {
			return task, nil, deliveryBinding{}, errTaskMissing
		}
		task = *t
		if w := sp.taskWorkerLocked(t); w != nil && !w.Restricted && w.Conv == "" {
			worker = &deliveryWorker{w.Machine, w.Cwd, w.Session, w.Kind}
		}
	}
	var raw string
	var binding deliveryBinding
	err := sp.db.QueryRow("SELECT v FROM kv WHERE k=?", "task-delivery:"+path).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	} else if err == nil {
		err = json.Unmarshal([]byte(raw), &binding)
	}
	return task, worker, binding, err
}

func (sp *Super) saveDeliveryBinding(path string, before, binding deliveryBinding) error {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if !deliveryTaskExists(sp, path) {
		return errTaskMissing
	}
	if t := sp.st.TaskFollowups[path]; t != nil && !t.ClosedAt.IsZero() {
		return errTaskMissing
	}
	raw, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	key := "task-delivery:" + path
	var written sql.Result
	if before.URL == "" {
		written, err = sp.db.Exec("INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO NOTHING", key, string(raw))
	} else {
		previous, err := json.Marshal(before)
		if err != nil {
			return err
		}
		written, err = sp.db.Exec("UPDATE kv SET v=? WHERE k=? AND v=?", string(raw), key, string(previous))
		if err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	rows, err := written.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return errTaskConflict
	}
	return nil
}
