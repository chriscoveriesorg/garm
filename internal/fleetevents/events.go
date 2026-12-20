// Package fleetevents stores typed controller observations apart from GARM's
// expiring job and runner tables.
package fleetevents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Event is the v1 payload. The outbox admits only projected fields. In
// particular, the provider key identifies a route without retaining its
// configuration, and runner records have no metadata or bootstrap payload.
type Event struct {
	Version       int        `json:"version"`
	Kind          string     `json:"kind"`
	RecordedAt    *time.Time `json:"recorded_at,omitempty"`
	SetID         uint       `json:"set_id,omitempty"`
	SetName       string     `json:"set_name,omitempty"`
	PoolID        string     `json:"pool_id,omitempty"`
	Provider      string     `json:"provider,omitempty"`
	JobID         string     `json:"job_id,omitempty"`
	MessageID     int64      `json:"message_id,omitempty"`
	MessageIndex  int        `json:"message_index,omitempty"`
	RunID         int64      `json:"run_id,omitempty"`
	RequestID     int64      `json:"request_id,omitempty"`
	Repository    string     `json:"repository,omitempty"`
	Labels        []string   `json:"labels,omitempty"`
	RunnerID      int64      `json:"runner_id,omitempty"`
	InstanceID    string     `json:"instance_id,omitempty"`
	RunnerName    string     `json:"runner_name,omitempty"`
	RunnerStatus  string     `json:"runner_status,omitempty"`
	Status        string     `json:"status,omitempty"`
	QueuedAt      *time.Time `json:"queued_at,omitempty"`
	AssignedAt    *time.Time `json:"assigned_at,omitempty"`
	RunnerStartAt *time.Time `json:"runner_start_at,omitempty"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
	Result        string     `json:"result,omitempty"`
}

type cursor struct {
	ID       int    `gorm:"primaryKey;autoIncrement:false"`
	StreamID string `gorm:"not null"`
	Sequence int64  `gorm:"not null"`
}

func (cursor) TableName() string { return "fleet_event_cursor" }

type record struct {
	Sequence int64   `gorm:"primaryKey;autoIncrement:false"`
	EventKey *string `gorm:"uniqueIndex"`
	Payload  string  `gorm:"not null"`
}

func (record) TableName() string { return "fleet_events" }

// InitSchema is used by both the numbered migration and fresh installations.
func InitSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&cursor{}, &record{}); err != nil {
		return fmt.Errorf("creating fleet outbox tables: %w", err)
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&cursor{
		ID: 1, StreamID: uuid.NewString(),
	}).Error
}

// Append joins the caller's transaction. Serialize cursor allocation behind
// an UPDATE, which reserves the SQLite writer and locks the singleton row in
// PostgreSQL. Rollbacks and redelivered jobs consume no sequence numbers.
func Append(tx *gorm.DB, events ...Event) error {
	if len(events) == 0 {
		return nil
	}

	q := tx.Model(&cursor{}).Where("id = ?", 1)
	lock := q.Session(&gorm.Session{}).UpdateColumn("sequence", gorm.Expr("sequence"))
	if lock.Error != nil {
		return fmt.Errorf("locking fleet event cursor: %w", lock.Error)
	}
	if lock.RowsAffected != 1 {
		return errors.New("fleet event cursor missing")
	}
	var current cursor
	if err := q.Session(&gorm.Session{}).Take(&current).Error; err != nil {
		return fmt.Errorf("reading fleet event cursor: %w", err)
	}
	sequence := current.Sequence
	for _, event := range events {
		event.Version = 1
		event.RecordedAt = nil
		var key *string
		if event.JobID != "" || event.MessageID != 0 {
			// A job delivery can appear again before or after a session is
			// recreated. Key only the native observation, excluding receipt
			// time. A different runner, phase or native timestamp stays distinct.
			identity := event
			identity.SetName = ""
			identity.Provider = ""
			if event.JobID != "" {
				identity.MessageID = 0
				identity.MessageIndex = 0
			}
			native, err := json.Marshal(identity)
			if err != nil {
				return fmt.Errorf("encoding job event identity: %w", err)
			}
			sum := sha256.Sum256(native)
			value := hex.EncodeToString(sum[:])
			var count int64
			if err := tx.Model(&record{}).Where("event_key = ?", value).Count(&count).Error; err != nil {
				return fmt.Errorf("checking job event identity: %w", err)
			}
			if count != 0 {
				continue
			}
			key = &value
		}
		if sequence == math.MaxInt64 {
			return errors.New("fleet event sequence exhausted")
		}
		now := time.Now().UTC()
		event.RecordedAt = &now
		payload, err := json.Marshal(event)
		if err != nil {
			return fmt.Errorf("encoding fleet event: %w", err)
		}
		sequence++
		if err := tx.Create(&record{Sequence: sequence, EventKey: key, Payload: string(payload)}).Error; err != nil {
			return fmt.Errorf("appending fleet event: %w", err)
		}
	}
	if sequence == current.Sequence {
		return nil
	}
	return q.Session(&gorm.Session{}).UpdateColumn("sequence", sequence).Error
}
