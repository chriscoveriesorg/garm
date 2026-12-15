package scaleset

import (
	"encoding/json"
	"os"
	"sync/atomic"
	"testing"

	"github.com/cloudbase/garm/params"
	"github.com/stretchr/testify/require"
)

func TestObserverAssignedIsNotAnOffer(t *testing.T) {
	raw, err := os.ReadFile("../../database/sql/testdata/fleet-events-capture.json")
	require.NoError(t, err)
	var body []params.ScaleSetJobMessage
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Len(t, body, 3)
	// The Dec 12 15:12 placement capture identifies ci7550-shared as local
	// 33 and forge 7. These IDs exercise selection only, not job attribution.
	set := params.ScaleSet{ID: 33, ScaleSetID: 7}
	var spent atomic.Bool
	require.Nil(t, observeSession(set, "", &spent))
	session := observeSession(set, "33:7", &spent)
	require.NotNil(t, session)
	require.Nil(t, observeSession(set, "33:7", &spent))
	// The retained body has no envelope, cursor result or acknowledgement.
	// Preserve that absence. A replay is never a live acquisition witness.
	for i := 1; i <= maxDeliveries; i++ {
		d := session.begin(0)
		require.NotNil(t, d)
		require.Equal(t, i, d.Sequence)
		d.project(body, nil)
		require.False(t, d.Gap)
		require.Len(t, d.Jobs, len(body))
		for j, job := range body {
			require.Equal(t, job.JobID, d.Jobs[j].Job)
			require.Equal(t, job.MessageType, d.Jobs[j].Kind)
		}
		payload := d.encode()
		require.True(t, d.Gap)
		require.Nil(t, d.Proposed)
		require.Nil(t, d.Returned)
		require.True(t, json.Valid(payload))
		require.NotContains(t, string(payload), "requestLabels")
		require.NotContains(t, string(payload), "bosn")
	}
	require.Nil(t, session.begin(0))
}

func TestObserverWithheldIdentity(t *testing.T) {
	raw, err := os.ReadFile("../../database/sql/testdata/fleet-events-capture.json")
	require.NoError(t, err)
	var body []params.ScaleSetJobMessage
	require.NoError(t, json.Unmarshal(raw, &body))
	require.NotEmpty(t, body)
	body[0].JobID = ""
	s := &offerObservation{}
	d := &observedDelivery{Gap: true}
	d.project(body, nil)
	require.True(t, d.Gap)
	require.Empty(t, d.Jobs)
	require.Nil(t, s.begin(0)) // expired
	// Disabled hooks must be inert on the real captured batch.
	var inactive *offerObservation
	delivery := inactive.begin(0)
	delivery.project(body, nil)
	delivery.propose(nil)
	delivery.result(nil, nil)
	delivery.finish()
}
