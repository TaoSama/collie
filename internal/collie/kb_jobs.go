package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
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
	kbJobPending      = "pending"
	kbJobRunning      = "running"
	kbJobDone         = "done"
	kbJobFailed       = "failed"
	kbJobMaxAttempts  = 5
	kbJobLeaseSeconds = 120
	kbJobInputMaxBytes = 24 << 10
)

// kbJob is one unit of model-driven work with a frozen input fingerprint.
type kbJob struct {
	ID         string
	Lane       string
	ObjectID   string
	DedupeKey  string
	Status     string
	Attempt    int
	NextRunAt  int64
	LeaseUntil int64
	InputHash  string
	LastError  string
}

// enqueueJob inserts a job unless an identical live job (same lane, object
// and frozen input hash) is already pending or running. Terminal jobs never
// block a new input.
func (in *kbIngest) enqueueJob(lane, objectID, inputHash string) error {
	if !in.engine.sp.kbOn() {
		return errKBOff
	}
	now := time.Now().Unix()
	id := lane + "-" + kbSafeID(objectID) + "-" + randomToken()[:8]
	_, err := in.engine.sp.db.Exec(`INSERT OR IGNORE INTO kb_jobs
		(job_id,lane,object_id,dedupe_key,status,attempt,next_run_at,lease_until,input_hash,last_error,created_at,updated_at)
		VALUES(?,?,?,?,?,0,0,0,?,'',?,?)`,
		id, lane, objectID, lane+":"+objectID+":"+inputHash, kbJobPending, inputHash, now, now)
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
	// A worker that died while holding a lease has no one to release it;
	// expire the lease so the job becomes schedulable again.
	if _, err := in.engine.sp.db.Exec(`UPDATE kb_jobs SET status=?, lease_until=0 WHERE status=? AND lease_until>0 AND lease_until<?`,
		kbJobPending, kbJobRunning, now); err != nil {
		return err
	}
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
		// Atomic claim: the status guard makes sure only one worker can win,
		// even if two schedulers selected the same row.
		res, err := in.engine.sp.db.Exec(`UPDATE kb_jobs SET status=?, lease_until=?, updated_at=? WHERE job_id=? AND status=?`,
			kbJobRunning, now+kbJobLeaseSeconds, now, j.ID, kbJobPending)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		j.Status = kbJobRunning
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
	if obj.InputHash != "" && j.InputHash != "" && obj.InputHash != j.InputHash {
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
			// Release the lease without consuming an attempt, but park the row
			// on a cooldown so an unbound executor is not re-claimed every
			// scheduler tick.
			in.deferJob(j.ID, kbUnboundBackoff)
			return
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

// kbPromptKind maps an archive object kind to the compress prompt's kind set.
func kbPromptKind(kind string) string {
	switch kind {
	case kbKindChat:
		return "dm"
	case kbKindDoc:
		return "pr"
	default:
		return kind
	}
}

// renderLane builds the bounded prompt pair through the stage-0 templates.
func (in *kbIngest) renderLane(lane string, obj *kbObject) (system, user string, maxTokens int, err error) {
	switch lane {
	case kbLaneCompress:
		const language = kbLangChinese
		system, err = RenderKBCompressSystem(language)
		if err != nil {
			return "", "", 0, err
		}
		news, err := in.objectBody(obj)
		if err != nil {
			return "", "", 0, err
		}
		user, err = RenderKBCompressInput(KBCompressInput{
			Language: language,
			Name:     obj.Title,
			Kind:     kbPromptKind(obj.Kind),
			News:     news,
		})
		return system, user, 800, err
	default:
		return "", "", 0, errors.New("unknown kb lane " + lane)
	}
}

// objectBody loads the conversation aggregate as the bounded lane input. A
// database error surfaces instead of being swallowed, and the body is capped
// so the prompt size is always bounded.
func (in *kbIngest) objectBody(obj *kbObject) (string, error) {
	var body string
	err := in.engine.sp.db.QueryRow(`SELECT body FROM search_docs WHERE doc_id=?`, "kb:"+obj.Kind+":"+obj.ID).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return truncateUTF8Bytes(body, kbJobInputMaxBytes), nil
}

// kbCompressResult matches the three-language compress prompt contract:
// importance is a P0–P3 label and relevance is a 0–100 integer.
type kbCompressResult struct {
	Summary    string   `json:"summary"`
	OneLine    string   `json:"one_line"`
	Importance string   `json:"importance"`
	Relevance  int      `json:"relevance"`
	Tags       []string `json:"tags"`
}

var kbAllowedImportance = []string{"P0", "P1", "P2", "P3"}

func (in *kbIngest) applyLaneResult(j kbJob, obj *kbObject, raw json.RawMessage) error {
	var result kbCompressResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if strings.TrimSpace(result.Summary) == "" {
		return errors.New("compress result missing summary")
	}
	if !slices.Contains(kbAllowedImportance, result.Importance) {
		return errors.New("importance must be one of P0, P1, P2, P3")
	}
	if result.Relevance < 0 || result.Relevance > 100 {
		return errors.New("relevance must be between 0 and 100")
	}
	// Re-read under the same hash guard before the final write.
	fresh, err := (&kbObjectStore{db: in.engine.sp.db}).get(obj.ID)
	if err != nil {
		return err
	}
	if fresh.InputHash != "" && j.InputHash != "" && fresh.InputHash != j.InputHash {
		return errors.New("stale input at commit")
	}
	// Write the summary file first: if it fails the object is untouched and
	// the job backs off to retry. A crash between the file write and the DB
	// commit leaves a rewriteable file, which the next successful run replaces
	// with identical content before advancing the object revision — so the two
	// stores can never report divergent generations for long.
	summaryPath := summaryPathFor(fresh)
	if err := in.engine.store.writeText(summaryPath, result.Summary); err != nil {
		return err
	}
	// Guarded, field-targeted commit: only the generation fields advance, and
	// only while the input hash still matches and the object was not trashed
	// concurrently. A zero-row update means a human edit (trash/private/
	// parent/pin) won the race, so the job backs off instead of overwriting
	// that edit with the stale full-row snapshot.
	res, err := in.engine.sp.db.Exec(`UPDATE kb_objects
		SET output_hash=?, revision=revision+1, updated_at=?
		WHERE object_id=? AND input_hash=? AND status<>?`,
		kbHash(string(raw)), time.Now().Unix(), obj.ID, j.InputHash, kbObjectTrashed)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("object changed before lane commit; backing off")
	}
	return nil
}

// summaryPathFor keeps the generation output next to its source material
// instead of forcing every kind under projects/.
func summaryPathFor(obj *kbObject) string {
	switch obj.Kind {
	case kbKindChat, kbKindDoc:
		if strings.HasSuffix(obj.Path, "/messages.md") {
			return strings.TrimSuffix(obj.Path, "messages.md") + "summary.md"
		}
		return strings.TrimSuffix(obj.Path, ".md") + "-summary.md"
	default:
		return "projects/" + kbSafeID(obj.ID) + "/summary.md"
	}
}

func (in *kbIngest) finishJob(id, status, lastErr string) {
	now := time.Now().Unix()
	if _, err := in.engine.sp.db.Exec(`UPDATE kb_jobs SET status=?, last_error=?, lease_until=0, updated_at=? WHERE job_id=?`,
		status, clip(lastErr, 300), now, id); err != nil {
		log.Printf("knowledge-base: finish job %s: %v", id, err)
	}
}

// kbUnboundBackoff spaces out re-claims while no model is configured.
const kbUnboundBackoff = 60 * time.Second

// deferJob parks a running job back into the pending queue with a cooldown.
func (in *kbIngest) deferJob(id string, d time.Duration) {
	next := time.Now().Add(d).Unix()
	if _, err := in.engine.sp.db.Exec(`UPDATE kb_jobs SET status=?, lease_until=0, next_run_at=? WHERE job_id=?`,
		kbJobPending, next, id); err != nil {
		log.Printf("knowledge-base: defer job %s: %v", id, err)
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
		log.Printf("knowledge-base: backoff job %s: %v", j.ID, err)
	}
}
