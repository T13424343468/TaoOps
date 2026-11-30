// Batch implements FR-B4-5: multi-file upload queue state management on
// top of the B4-1 chunk protocol (chunk_b64 + finish). The queue tracks
// per-file status: queued / running / done / failed.
package files

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"taoops/agent/internal/modules/registry"
)

// BatchStatus is the state of one queued file.
type BatchStatus string

const (
	BatchQueued  BatchStatus = "queued"
	BatchRunning BatchStatus = "running"
	BatchDone    BatchStatus = "done"
	BatchFailed  BatchStatus = "failed"
)

// BatchItem is one file in a batch queue.
type BatchItem struct {
	BatchID    string      `json:"batch_id"`
	Index      int         `json:"index"`
	Name       string      `json:"name"`
	UploadID   string      `json:"upload_id"`
	DestPath   string      `json:"dest_path"`
	Status     BatchStatus `json:"status"`
	Error      string      `json:"error,omitempty"`
	Received   int64       `json:"received_chunks"`
	Total      int64       `json:"total_chunks"`
	FinishedAt int64       `json:"finished_at,omitempty"`
}

// BatchQueue manages batch upload state (in-memory; queue is per agent
// process lifetime, matching the assembler's session semantics).
type BatchQueue struct {
	mu      sync.Mutex
	batches map[string][]*BatchItem
	seq     int
}

// NewBatchQueue builds an empty queue.
func NewBatchQueue() *BatchQueue {
	return &BatchQueue{batches: map[string][]*BatchItem{}}
}

// Create registers a new batch with the given (name, destPath, totalChunks) triples.
func (q *BatchQueue) Create(entries []struct {
	Name        string
	DestPath    string
	TotalChunks int64
}) (string, error) {
	if len(entries) == 0 {
		return "", fmt.Errorf("files: batch requires at least one file")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.seq++
	batchID := fmt.Sprintf("b%d-%d", time.Now().UnixNano(), q.seq)
	items := make([]*BatchItem, 0, len(entries))
	for i, e := range entries {
		if e.Name == "" || e.DestPath == "" {
			return "", fmt.Errorf("files: batch item %d missing name or dest", i)
		}
		items = append(items, &BatchItem{
			BatchID:  batchID,
			Index:    i,
			Name:     e.Name,
			UploadID: fmt.Sprintf("%s-%d", batchID, i),
			DestPath: e.DestPath,
			Status:   BatchQueued,
			Total:    e.TotalChunks,
		})
	}
	q.batches[batchID] = items
	return batchID, nil
}

// Start marks one item running and returns its upload id.
func (q *BatchQueue) Start(batchID string, index int64) (string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	items, ok := q.batches[batchID]
	if !ok {
		return "", fmt.Errorf("files: batch %s not found", batchID)
	}
	if index < 0 || index >= int64(len(items)) {
		return "", fmt.Errorf("files: batch index %d out of range", index)
	}
	it := items[index]
	if it.Status != BatchQueued && it.Status != BatchFailed {
		return "", fmt.Errorf("files: item %d not startable (status %s)", index, it.Status)
	}
	it.Status = BatchRunning
	return it.UploadID, nil
}

// Progress records chunk progress for a running item.
func (q *BatchQueue) Progress(batchID string, index, received int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	items, ok := q.batches[batchID]
	if !ok || index < 0 || index >= int64(len(items)) {
		return fmt.Errorf("files: batch item not found")
	}
	items[index].Received = received
	return nil
}

// Complete marks an item done.
func (q *BatchQueue) Complete(batchID string, index int64) error {
	return q.transition(batchID, index, BatchDone, "")
}

// Fail marks an item failed with a reason.
func (q *BatchQueue) Fail(batchID string, index int64, reason string) error {
	return q.transition(batchID, index, BatchFailed, reason)
}

func (q *BatchQueue) transition(batchID string, index int64, st BatchStatus, errMsg string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	items, ok := q.batches[batchID]
	if !ok || index < 0 || index >= int64(len(items)) {
		return fmt.Errorf("files: batch item not found")
	}
	items[index].Status = st
	items[index].Error = errMsg
	items[index].FinishedAt = time.Now().Unix()
	return nil
}

// Status returns a snapshot of the batch.
func (q *BatchQueue) Status(batchID string) ([]BatchItem, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	items, ok := q.batches[batchID]
	if !ok {
		return nil, fmt.Errorf("files: batch %s not found", batchID)
	}
	out := make([]BatchItem, len(items))
	for i, it := range items {
		out[i] = *it
	}
	return out, nil
}

// EncodeBatch wraps a status snapshot into bridge output JSON.
func EncodeBatch(items []BatchItem) string {
	b, _ := json.Marshal(map[string]any{"batch": items})
	return string(b)
}

// BatchHandler returns the files.batch handler (op=batch_create/start/progress/complete/fail/status).
func BatchHandler(q *BatchQueue) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "batch_create":
			var entries []struct {
				Name        string
				DestPath    string
				TotalChunks int64
			}
			raw, _ := args["files"].(string)
			if err := json.Unmarshal([]byte(raw), &entries); err != nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("files: batch files payload invalid: %w", err)
			}
			batchID, err := q.Create(entries)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: batchID, Data: map[string]any{"batch_id": batchID}}, nil
		case "batch_start":
			batchID, _ := args["batch_id"].(string)
			idx, _ := toInt64(args["index"])
			uploadID, err := q.Start(batchID, idx)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: uploadID, Data: map[string]any{"upload_id": uploadID}}, nil
		case "batch_progress":
			batchID, _ := args["batch_id"].(string)
			idx, _ := toInt64(args["index"])
			received, _ := toInt64(args["received"])
			if err := q.Progress(batchID, idx, received); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "ok"}, nil
		case "batch_complete":
			batchID, _ := args["batch_id"].(string)
			idx, _ := toInt64(args["index"])
			if err := q.Complete(batchID, idx); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "done"}, nil
		case "batch_fail":
			batchID, _ := args["batch_id"].(string)
			idx, _ := toInt64(args["index"])
			reason, _ := args["reason"].(string)
			if err := q.Fail(batchID, idx, reason); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "failed"}, nil
		case "batch_status":
			batchID, _ := args["batch_id"].(string)
			items, err := q.Status(batchID)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: EncodeBatch(items), Data: map[string]any{"count": len(items)}}, nil
		default:
			return registry.Result{ExitCode: 1}, fmt.Errorf("files: unknown batch op %q", op)
		}
	}
}

// RegisterBatch registers files.batch into the registry.
func RegisterBatch(r *registry.Registry, q *BatchQueue) error {
	return r.Register("files.batch", BatchHandler(q))
}
