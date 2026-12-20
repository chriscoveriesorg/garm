package sql

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/cloudbase/garm/internal/fleetevents"
	"github.com/cloudbase/garm/params"
)

func observedTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	utc := value.UTC()
	return &utc
}

// AppendScaleSetJobEvents persists the observed batch before the listener
// processes or acknowledges it. These rows have no dependency on the live
// scale set job row or its retention window.
func (s *sqlDatabase) AppendScaleSetJobEvents(ctx context.Context, set params.ScaleSet, messageID int64, jobs []params.ScaleSetJobMessage) error {
	events := make([]fleetevents.Event, 0, len(jobs))
	if jobs == nil {
		// Record the source address and the kind of loss, never the malformed
		// body or an error string that may contain its bytes.
		events = append(events, fleetevents.Event{
			Kind:      "job_message_gap",
			SetID:     set.ID,
			SetName:   set.Name,
			Provider:  set.ProviderName,
			MessageID: messageID,
		})
	}
	for index, job := range jobs {
		var kind string
		switch job.MessageType {
		case params.MessageTypeJobAvailable:
			kind = "job_available"
		case params.MessageTypeJobAssigned:
			kind = "job_assigned"
		case params.MessageTypeJobStarted:
			kind = "job_started"
		case params.MessageTypeJobCompleted:
			kind = "job_completed"
		default:
			continue
		}
		event := fleetevents.Event{
			Kind:          kind,
			SetID:         set.ID,
			SetName:       set.Name,
			Provider:      set.ProviderName,
			JobID:         job.JobID,
			MessageID:     messageID,
			MessageIndex:  index,
			RunID:         job.WorkflowRunID,
			RequestID:     job.RunnerRequestID,
			Labels:        job.RequestLabels,
			RunnerID:      job.RunnerID,
			RunnerName:    job.RunnerName,
			QueuedAt:      observedTime(job.QueueTime),
			AssignedAt:    observedTime(job.ScaleSetAssignTime),
			RunnerStartAt: observedTime(job.RunnerAssignTime),
			FinishedAt:    observedTime(job.FinishTime),
			Result:        job.Result,
		}
		if job.OwnerName != "" && job.RepositoryName != "" {
			event.Repository = job.OwnerName + "/" + job.RepositoryName
		}
		events = append(events, event)
	}
	if len(events) == 0 {
		return nil
	}
	return s.conn.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fleetevents.Append(tx, events...)
	})
}

func appendRunnerEvent(tx *gorm.DB, instance Instance, kind string) error {
	event := fleetevents.Event{
		Kind:         kind,
		InstanceID:   instance.ID.String(),
		RunnerName:   instance.Name,
		Status:       string(instance.Status),
		RunnerStatus: string(instance.RunnerStatus),
	}
	switch {
	case instance.ScaleSetFkID != nil:
		event.SetID = *instance.ScaleSetFkID
		event.SetName = instance.ScaleSet.Name
		event.Provider = instance.ScaleSet.ProviderName
	case instance.PoolID != nil:
		event.PoolID = instance.PoolID.String()
		event.Provider = instance.Pool.ProviderName
	}
	return fleetevents.Append(tx, event)
}
