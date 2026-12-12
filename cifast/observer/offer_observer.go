// Optional isolated canary only. This file is copied into workers/scaleset
// by the PR check, never by the release series.
package scaleset

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"sync/atomic"
	"time"

	"github.com/cloudbase/garm/params"
)

const (
	maxDeliveries     = 32
	maxItems          = 8
	observationWindow = 5 * time.Minute
)

var (
	observedSession atomic.Bool
	jobUUID         = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
)

type offerObservation struct {
	local uint
	forge int
	start time.Time
	count int
}

// Called once per successful session creation. Never reacquire a spent
// observation on reconnect. No timer, additional listener or API calls.
func observeSession(set params.ScaleSet, target string, spent *atomic.Bool) *offerObservation {
	if set.ID == 0 || set.ScaleSetID <= 0 || target != fmt.Sprintf("%d:%d", set.ID, set.ScaleSetID) || !spent.CompareAndSwap(false, true) {
		return nil
	}
	return &offerObservation{local: set.ID, forge: set.ScaleSetID, start: time.Now()}
}

type observedJob struct {
	Kind    string `json:"kind"`
	Job     string `json:"job"`
	Request int64  `json:"request"`
}

type observedDelivery struct {
	Local        uint          `json:"local"`
	Forge        int           `json:"forge"`
	Session      int64         `json:"session_ns"`
	Sequence     int           `json:"sequence"`
	Message      int64         `json:"message"`
	Received     int64         `json:"received_ns"`
	Finished     int64         `json:"finished_ns"`
	Jobs         []observedJob `json:"jobs"`
	Call         int64         `json:"call_ns"`
	Proposed     []int64       `json:"proposed"`
	Result       int64         `json:"result_ns"`
	Returned     []int64       `json:"returned"`
	Before       int64         `json:"cursor_before"`
	After        int64         `json:"cursor_after"`
	AcquireError bool          `json:"acquire_error"`
	AckAttempt   bool          `json:"ack_attempted"`
	Cursor       bool          `json:"cursor_saved"`
	Ack          bool          `json:"acknowledged"`
	Gap          bool          `json:"gap"`
	deadline     time.Time
}

// The listener holds mux for the full delivery, including failed attempts.
func (s *offerObservation) begin(id int64) *observedDelivery {
	if s == nil || s.count >= maxDeliveries || time.Since(s.start) >= observationWindow {
		return nil
	}
	s.count++
	return &observedDelivery{Local: s.local, Forge: s.forge, Session: s.start.UnixNano(), Sequence: s.count, Message: id, Received: time.Now().UnixNano(), deadline: s.start.Add(observationWindow), Gap: true}
}

func (d *observedDelivery) project(body []params.ScaleSetJobMessage, err error) {
	if d == nil || err != nil || len(body) == 0 || len(body) > maxItems {
		return
	}
	for _, j := range body {
		switch j.MessageType {
		case params.MessageTypeJobAvailable, params.MessageTypeJobAssigned, params.MessageTypeJobStarted, params.MessageTypeJobCompleted:
		default:
			return
		}
		if !jobUUID.MatchString(j.JobID) || j.RunnerRequestID < 0 || (j.MessageType == params.MessageTypeJobAvailable && j.RunnerRequestID == 0) {
			return
		}
		d.Jobs = append(d.Jobs, observedJob{Kind: j.MessageType, Job: j.JobID, Request: j.RunnerRequestID})
	}
	d.Gap = false
}

func (d *observedDelivery) propose(ids []int64) {
	if d == nil {
		return
	}
	if len(ids) == 0 || len(ids) > maxItems {
		d.Gap = true
		return
	}
	d.Proposed = append([]int64{}, ids...)
	d.Call = time.Now().UnixNano()
}

func (d *observedDelivery) result(ids []int64, err error) {
	if d == nil {
		return
	}
	d.Result = time.Now().UnixNano()
	d.AcquireError = err != nil
	if err != nil || ids == nil || len(ids) > maxItems {
		d.Gap = true
		return
	}
	d.Returned = append([]int64{}, ids...)
}

func (d *observedDelivery) encode() []byte {
	d.Finished = time.Now().UnixNano()
	if d.Message <= 0 || d.After != d.Message || !d.AckAttempt || !d.Ack || !d.Cursor || time.Now().After(d.deadline) || d.Finished < d.Received {
		d.Gap = true
	}
	offered := make(map[int64]bool)
	for _, job := range d.Jobs {
		if job.Kind != params.MessageTypeJobAvailable {
			continue
		}
		if offered[job.Request] || len(offered) >= len(d.Proposed) || d.Proposed[len(offered)] != job.Request {
			d.Gap = true
		}
		offered[job.Request] = true
	}
	if len(offered) != len(d.Proposed) || (len(offered) > 0 && (d.Call < d.Received || d.Result < d.Call || d.Result > d.Finished || d.Returned == nil)) {
		d.Gap = true
	}
	for _, id := range d.Returned {
		if !offered[id] {
			d.Gap = true
		}
		delete(offered, id)
	}
	data, err := json.Marshal(d)
	if err != nil || len(data) > 2048 {
		return []byte(`{"gap":true}`)
	}
	return data
}

func (d *observedDelivery) finish() {
	if d != nil {
		slog.Info("cifast offer observation", "v1", string(d.encode()))
	}
}
