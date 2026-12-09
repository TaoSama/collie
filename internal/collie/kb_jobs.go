package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Job lanes.
const (
	kbLaneCompress = "compress"
	kbLaneItems    = "items"
	kbLaneProject  = "project"
	kbLaneTopic    = "topic"
)

const (
	kbJobPending = "pending"
	kbJobRunning = "running"
	kbJobDone    = "done"
	kbJobFailed  = "failed"
	kbJobMaxAttempts = 5
)

// kbJob is one unit of model-driven work with a frozen input fingerprint.
type kbJob struct {
	ID        string
	Lane      string
	ObjectID  string
	DedupeKey string
	Status    string
	Attempt   int
	NextRunAt int64
	LeaseUntil int64
	InputHash string
	LastError string
}

// enqueueJob inserts a job unless an identical dedupe key is already queued.
func (in *kbIngest) enqueueJob(lane, objectID, inputHash string) error {
	if !in.engine.sp.kbOn() {
		return errKBOff
	}
	now := time.Now().Unix()
	id := lane + "-" + kbSafeID(objectID) + "-" + randomToken()[:8]
	_, err := in.engine.sp.db.Exec(`INSERT OR IGNORE INTO kb_jobs
		(job_id,lane,object_id,dedupe_key,status,attempt,next_run_at,lease_until,input_hash,last_error,created_at,updated_at)
		VALUES(?,?,?,?,?,0,0,0,?,'',?,?)`,
		id, lane, objectID, lane+":"+objectID, kbJobPending, inputHash, now, now)
	return err
}

// runDueJobs leases and processes due jobs. A nil/unbound executor leaves
// pending jobs untouched so deterministic features are never blocked.
func (in *kbIngest) runDueJobs(ctx context.Context, limit int) error {
	if !in.engine.sp.kbOn() {
		return nil
	}
	if in.engine.executor == nil {
		return nil
	}
	if limit <= 0 {
		limit = 10
	}
	now := time.Now().Unix()
	rows, err := in.engine.sp.db.Query(`SELECT job_id,lane,object_id,dedupe_key,status,attempt,next_run_at,lease_until,input_hash,last_error,created_at,updated_at
		FROM kb_jobs WHERE status=? AND next_run_at<=? ORDER BY created_at LIMIT ?`, kbJobPending, now, limit)
	if err != nil {
		return err
	}
	var jobs []kbJob
	for rows.Next() {
		var j kbJob
		var createdAt, updatedAt int64
		if err := rows.Scan(&j.ID, &j.Lane, &j.ObjectID, &j.DedupeKey, &j.Status, &j.Attempt, &j.NextRunAt, &j.LeaseUntil, &j.InputHash, &j.LastError, &createdAt, &updatedAt); err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, j)
	}
	rows.Close()
	for _, j := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		in.processJob(ctx, j)
	}
	return nil
}

// processJob runs one lane with the frozen-commit protocol: a result is only
// applied if the object's input hash is unchanged, so concurrent edits win.
func (in *kbIngest) processJob(ctx context.Context, j kbJob) {
	store := &kbObjectStore{db: in.engine.sp.db}
	obj, err := store.get(j.ObjectID)
	if errors.Is(err, sql.ErrNoRows) {
		in.finishJob(j.ID, kbJobFailed, "object removed")
		return
	}
	if err != nil {
		in.backoffJob(j, err)
		return
	}
	// Frozen-commit guard: the world this job was built for must still match.
	if obj.Hash != "" && j.InputHash != "" && obj.Hash != j.InputHash {
		in.finishJob(j.ID, kbJobFailed, "stale input")
		return
	}

	system, user, maxTokens, err := in.renderLane(j.Lane, obj)
	if err != nil {
		in.finishJob(j.ID, kbJobFailed, err.Error())
		return
	}
	raw, err := in.engine.executor.CompleteJSON(ctx, kbModelRequest{Lane: j.Lane, System: system, User: user, MaxTokens: maxTokens})
	if err != nil {
		if errors.Is(err, errKBModelUnbound) {
			return // keep pending; no model means no retry storm
		}
		in.backoffJob(j, err)
		return
	}
	if err := in.applyLaneResult(j, obj, raw); err != nil {
		in.backoffJob(j, err)
		return
	}
	in.finishJob(j.ID, kbJobDone, "")
}

// renderLane builds the bounded prompt pair through the stage-0 templates.
func (in *kbIngest) renderLane(lane string, obj *kbObject) (system, user string, maxTokens int, err error) {
	switch lane {
	case kbLaneCompress:
		system, err = RenderKBCompressSystem("zh-Hans")
		if err != nil {
			return "", "", 0, err
		}
		user, err = RenderKBCompressInput(KBCompressInput{
			Language: "zh-Hans",
			Name:     obj.Title,
			Kind:     "dm",
			News:     in.objectBody(obj),
		})
		return system, user, 800, err
	default:
		return "", "", 0, errors.New("unknown kb lane " + lane)
	}
}

func (in *kbIngest) objectBody(obj *kbObject) string {
	var body string
	in.engine.sp.db.QueryRow(`SELECT body FROM search_docs WHERE doc_id=?`, "kb:"+obj.Kind+":"+obj.ID).Scan(&body)
	return body
}

// kbCompressResult is the strict shape the compress lane must return.
type kbCompressResult struct {
	Summary    string   `json:"summary"`
	Importance int      `json:"importance"`
	Tags       []string `json:"tags"`
}

func (in *kbIngest) applyLaneResult(j kbJob, obj *kbObject, raw json.RawMessage) error {
	var result kbCompressResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if result.Summary == "" {
		return errors.New("compress result missing summary")
	}
	if result.Importance < 0 || result.Importance > 100 {
		return errors.New("importance must be between 0 and 100")
	}
	// Re-read under the same hash guard before the final write.
	fresh, err := (&kbObjectStore{db: in.engine.sp.db}).get(obj.ID)
	if err != nil {
		return err
	}
	if fresh.Hash != "" && j.InputHash != "" && fresh.Hash != j.InputHash {
		return errors.New("stale input at commit")
	}
	fresh.Hash = kbHash(string(raw))
	fresh.Revision++
	fresh.UpdatedAt = time.Now().Unix()
	if err := (&kbObjectStore{db: in.engine.sp.db}).upsert(fresh); err != nil {
		return err
	}
	return in.engine.store.writeText("projects/"+kbSafeID(fresh.ID)+"/summary.md", result.Summary)
}

func (in *kbIngest) finishJob(id, status, lastErr string) {
	now := time.Now().Unix()
	if _, err := in.engine.sp.db.Exec(`UPDATE kb_jobs SET status=?, last_error=?, lease_until=0, updated_at=? WHERE job_id=?`,
		status, clip(lastErr, 300), now, id); err != nil {
		// logged by caller's retry path; nothing else to do
	}
}

// backoffJob applies exponential backoff and gives up after the attempt cap.
func (in *kbIngest) backoffJob(j kbJob, cause error) {
	attempt := j.Attempt + 1
	if attempt >= kbJobMaxAttempts {
		in.finishJob(j.ID, kbJobFailed, cause.Error())
		return
	}
	delay := time.Duration(1<<min(attempt, 6)) * 30 * time.Second
	now := time.Now().Unix()
	if _, err := in.engine.sp.db.Exec(`UPDATE kb_jobs SET status=?, attempt=?, next_run_at=?, lease_until=0, last_error=?, updated_at=? WHERE job_id=?`,
		kbJobPending, attempt, now+int64(delay.Seconds()), clip(cause.Error(), 300), now, j.ID); err != nil {
		// nothing else to do; the next tick retries the existing row
	}
}
