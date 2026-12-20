package scaleset

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudbase/garm/params"
	"github.com/cloudbase/garm/util/github/scalesets"
)

type refusingEventRecorder struct {
	scaleSetHelper
	recorded []params.ScaleSetJobMessage
}

func (r *refusingEventRecorder) RecordJobEvents(_ int64, jobs []params.ScaleSetJobMessage) error {
	r.recorded = jobs
	return errors.New("outbox refused")
}

func TestListenerLeavesFailedEventBatchUnacknowledged(t *testing.T) {
	body, err := os.ReadFile("../../database/sql/testdata/fleet-events-capture.json")
	require.NoError(t, err)
	recorder := &refusingEventRecorder{}
	listener := &scaleSetListener{ctx: context.Background(), scaleSetHelper: recorder}
	listener.handleSessionMessage(params.RunnerScaleSetMessage{
		MessageID:   1,
		MessageType: string(params.MessageTypeRunnerScaleSetJobMessages),
		Body:        string(body),
	})
	// The embedded helper and message session are deliberately unset.
	// Any processing or acknowledgement beyond the failed append panics.
	require.Len(t, recorder.recorded, 3)
	require.Zero(t, listener.lastMessageID)
}

type gapEventRecorder struct {
	scaleSetHelper
	t        *testing.T
	recorded bool
}

func (r *gapEventRecorder) RecordJobEvents(messageID int64, jobs []params.ScaleSetJobMessage) error {
	require.EqualValues(r.t, 1, messageID)
	require.Nil(r.t, jobs)
	r.recorded = true
	return nil
}

func (r *gapEventRecorder) GetScaleSet() params.ScaleSet {
	return params.ScaleSet{ID: 26}
}

func (r *gapEventRecorder) GetScaleSetClient() (*scalesets.ScaleSetClient, error) {
	return nil, nil
}

func (r *gapEventRecorder) SetLastMessageID(id int64) error {
	require.True(r.t, r.recorded)
	require.EqualValues(r.t, 1, id)
	panic("acknowledgement reached after gap")
}

func TestListenerReachesAcknowledgementAfterRecordingDecodeGap(t *testing.T) {
	recorder := &gapEventRecorder{t: t}
	listener := &scaleSetListener{ctx: context.Background(), scaleSetHelper: recorder}
	require.PanicsWithValue(t, "acknowledgement reached after gap", func() {
		listener.handleSessionMessage(params.RunnerScaleSetMessage{
			MessageID:   1,
			MessageType: string(params.MessageTypeRunnerScaleSetJobMessages),
			// A truncated prefix of the captured JSON array.
			Body: "[",
		})
	})
}
