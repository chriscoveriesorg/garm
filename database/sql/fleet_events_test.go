package sql

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/cloudbase/garm/config"
	"github.com/cloudbase/garm/internal/fleetevents"
	"github.com/cloudbase/garm/params"
)

func TestFleetEventReplayAfterInterruptedBatch(t *testing.T) {
	// This is an allowlisted projection of a job seen at all three stages
	// in the 2026-12-02/03 GARM journal and retained job census.
	raw, err := os.ReadFile("testdata/fleet-events-capture.json")
	require.NoError(t, err)
	var captured []params.ScaleSetJobMessage
	require.NoError(t, json.Unmarshal(raw, &captured))
	require.Len(t, captured, 3)

	path := filepath.Join(t.TempDir(), "garm.db")
	configured := config.SQLite{DBFile: path}
	dsn, err := configured.ConnectionString()
	require.NoError(t, err)
	open := func() *gorm.DB {
		conn, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
		require.NoError(t, err)
		var mode string
		require.NoError(t, conn.Raw("PRAGMA journal_mode").Scan(&mode).Error)
		require.Equal(t, "wal", mode)
		var synchronous int
		require.NoError(t, conn.Raw("PRAGMA synchronous").Scan(&synchronous).Error)
		require.Equal(t, 2, synchronous)
		return conn
	}
	closeDB := func(conn *gorm.DB) {
		db, err := conn.DB()
		require.NoError(t, err)
		require.NoError(t, db.Close())
	}
	ctx := context.Background()
	set := params.ScaleSet{ID: 26}
	assignedWithLabels := captured[0]
	// Begin with the journal projection, which omitted request labels.
	captured[0].RequestLabels = nil
	first := open()
	require.NoError(t, fleetevents.InitSchema(first))
	store := &sqlDatabase{conn: first}
	require.NoError(t, store.AppendScaleSetJobEvents(ctx, set, 0, captured[:1]))

	interrupted := first.Begin()
	require.NoError(t, interrupted.Error)
	store.conn = interrupted
	require.NoError(t, store.AppendScaleSetJobEvents(ctx, set, 0, captured[1:]))
	require.NoError(t, interrupted.Rollback().Error)
	closeDB(first)

	second := open()
	defer closeDB(second)
	store.conn = second
	var last int64
	require.NoError(t, second.Table("fleet_event_cursor").Select("sequence").Where("id = ?", 1).Scan(&last).Error)
	require.EqualValues(t, 1, last)
	require.NoError(t, store.AppendScaleSetJobEvents(ctx, set, 0, captured))

	type row struct {
		Sequence int64
		Payload  string
	}
	read := func(after int64) []row {
		var rows []row
		require.NoError(t, second.Table("fleet_events").Where("sequence > ?", after).Order("sequence").Find(&rows).Error)
		return rows
	}
	want := read(0)
	require.Len(t, want, 3)
	var kinds []string
	for index, row := range want {
		require.EqualValues(t, index+1, row.Sequence)
		var fact fleetevents.Event
		require.NoError(t, json.Unmarshal([]byte(row.Payload), &fact))
		require.Equal(t, captured[index].JobID, fact.JobID)
		require.Equal(t, set.ID, fact.SetID)
		require.Nil(t, fact.QueuedAt)
		kinds = append(kinds, fact.Kind)
	}
	require.Equal(t, []string{"job_assigned", "job_started", "job_completed"}, kinds)
	require.Equal(t, want[1:], read(1))

	// A replay from a new delivery after the outbox commit does not change
	// the bytes of already published rows or advance the sequence.
	require.NoError(t, store.AppendScaleSetJobEvents(ctx, set, 1, captured))
	require.Equal(t, want, read(0))
	require.Empty(t, read(3))

	require.NotEmpty(t, assignedWithLabels.RequestLabels)
	require.NoError(t, store.AppendScaleSetJobEvents(ctx, set, 2, []params.ScaleSetJobMessage{assignedWithLabels}))
	enriched := read(3)
	require.Len(t, enriched, 1)
	var fact fleetevents.Event
	require.NoError(t, json.Unmarshal([]byte(enriched[0].Payload), &fact))
	require.Equal(t, assignedWithLabels.RequestLabels, fact.Labels)
	require.NoError(t, store.AppendScaleSetJobEvents(ctx, set, 3, []params.ScaleSetJobMessage{assignedWithLabels}))
	require.Equal(t, enriched, read(3))

	require.NoError(t, store.AppendScaleSetJobEvents(ctx, set, 4, nil))
	gaps := read(4)
	require.Len(t, gaps, 1)
	var gap fleetevents.Event
	require.NoError(t, json.Unmarshal([]byte(gaps[0].Payload), &gap))
	require.Equal(t, "job_message_gap", gap.Kind)
	require.EqualValues(t, 4, gap.MessageID)
	require.Empty(t, gap.JobID)
	require.NoError(t, store.AppendScaleSetJobEvents(ctx, set, 4, nil))
	require.Equal(t, gaps, read(4))
}

func (s *InstancesTestSuite) TestFleetEventRunnerLifecycle() {
	instance := s.Fixtures.Instances[0]
	updated, err := s.Store.UpdateInstance(s.adminCtx, instance.Name, s.Fixtures.UpdateInstanceParams)
	s.Require().NoError(err)
	_, err = s.Store.UpdateInstance(s.adminCtx, instance.Name, params.UpdateInstanceParams{})
	s.Require().NoError(err)
	s.Require().NoError(s.Store.DeleteInstanceByName(s.adminCtx, instance.Name))
	s.Require().NoError(s.Store.DeleteInstanceByName(s.adminCtx, instance.Name))

	var payloads []string
	conn := s.Store.(*sqlDatabase).conn
	s.Require().NoError(conn.Table("fleet_events").Order("sequence").Pluck("payload", &payloads).Error)
	var facts []fleetevents.Event
	for _, payload := range payloads {
		var event fleetevents.Event
		s.Require().NoError(json.Unmarshal([]byte(payload), &event))
		if event.InstanceID == instance.ID {
			s.Require().NotContains(payload, "secret-")
			facts = append(facts, event)
		}
	}
	s.Require().Len(facts, 3)
	s.Require().Equal("runner_created", facts[0].Kind)
	s.Require().Equal("runner_updated", facts[1].Kind)
	s.Require().Equal(string(updated.RunnerStatus), facts[1].RunnerStatus)
	s.Require().Equal("runner_deleted", facts[2].Kind)
}
