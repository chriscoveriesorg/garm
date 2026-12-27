// Copyright 2025 Cloudbase Solutions SRL
//
//	Licensed under the Apache License, Version 2.0 (the "License");
//	you may not use this file except in compliance with the License.
//	You may obtain a copy of the License at
//
//	     http://www.apache.org/licenses/LICENSE-2.0
//
//	Unless required by applicable law or agreed to in writing, software
//	distributed under the License is distributed on an "AS IS" BASIS,
//	WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//	See the License for the specific language governing permissions and
//	limitations under the License.
package scaleset

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v84/github"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/cloudbase/garm/cache"
	"github.com/cloudbase/garm/config"
	dbCommon "github.com/cloudbase/garm/database/common"
	"github.com/cloudbase/garm/params"
	ghMocks "github.com/cloudbase/garm/runner/common/mocks"
)

// This file exercises the tiered capacity order through the real listener
// and worker path: a scale set listener built the way the scaleset worker
// builds it, fed by a scripted broker over HTTP, with the worker's own
// scale set update applied in the middle, checking the number that goes
// out in the X-ScaleSetMaxCapacity header. A test of the calculation alone
// cannot prove the wiring; this one fails if the order has no effect at
// all.

// brokerHarness is one HTTP server playing the GitHub API, the actions
// service and the message queue. Responses are scripted per scale set name
// and can be changed while the listeners run.
type brokerHarness struct {
	t   *testing.T
	srv *httptest.Server

	mux         sync.Mutex
	script      map[string]brokerScriptEntry
	headers     map[string][]uint
	pollCount   map[string]int
	messageSent map[string]int64
}

type brokerScriptEntry struct {
	// nilMessage answers 202, the broker's empty long poll.
	nilMessage bool
	assigned   int
	running    int
	available  int
}

// tieredTestStore embeds the store interface so the test compiles against
// its full surface; only the two methods the listener ever calls on this
// path are implemented, and anything else panics, as it should.
type tieredTestStore struct {
	dbCommon.Store
}

func (tieredTestStore) SetScaleSetLastMessageID(_ context.Context, _ uint, _ int64) error {
	return nil
}

func (tieredTestStore) SetScaleSetDesiredRunnerCount(_ context.Context, _ uint, _ int) error {
	return nil
}

// AppendScaleSetJobEvents is the fleet event outbox. Nothing downstream of
// it is under test here; the messages the harness sends exist only to
// carry statistics. The bare tree this file also compiles in has no such
// method in the store interface, where this is simply one method more.
func (tieredTestStore) AppendScaleSetJobEvents(_ context.Context, _ params.ScaleSet, _ int64, _ []params.ScaleSetJobMessage) error {
	return nil
}

func newBrokerHarness(t *testing.T) *brokerHarness {
	t.Helper()
	h := &brokerHarness{
		t:           t,
		script:      map[string]brokerScriptEntry{},
		headers:     map[string][]uint{},
		pollCount:   map[string]int{},
		messageSent: map[string]int64{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/actions/runner-registration", h.handleRunnerRegistration)
	mux.HandleFunc("/_apis/runtime/runnerscalesets/", h.handleScaleSetsAPI)
	mux.HandleFunc("/queue/", h.handleQueue)
	h.srv = httptest.NewServer(mux)
	t.Cleanup(h.srv.Close)
	return h
}

func fakeJWT(expiry time.Time) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, expiry.Unix())))
	return header + "." + payload + ".sig"
}

func (h *brokerHarness) handleRunnerRegistration(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	info := params.ActionsServiceAdminInfoResponse{
		URL:   h.srv.URL,
		Token: fakeJWT(time.Now().Add(time.Hour)),
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(info)
}

// sessionSetName maps scale set API IDs to the test's set names.
var sessionSetName = map[int]string{11: "fast-org", 22: "overflow-org"}

func (h *brokerHarness) handleScaleSetsAPI(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/_apis/runtime/runnerscalesets/")
	parts := strings.Split(rest, "/")
	if r.Method == http.MethodPost && len(parts) == 2 && parts[1] == "sessions" {
		id := 0
		if _, err := fmt.Sscanf(parts[0], "%d", &id); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		name := sessionSetName[id]
		sessionID := "11111111-1111-1111-1111-111111111111"
		// The broker's session answer carries a statistics snapshot. The
		// harness seeds fast-org as full: after a restart its figures must
		// keep the overflow open before the first message arrives, which
		// phase 1 of the test then proves through the header.
		seedAssigned := 0
		seedRunning := 0
		if name == "fast-org" {
			seedAssigned = 3
			seedRunning = 3
		}
		session := map[string]any{
			"sessionId":               sessionID,
			"ownerName":               "test-owner",
			"runnerScaleSet":          map[string]any{"id": id, "name": name},
			"messageQueueUrl":         h.srv.URL + "/queue/" + name,
			"messageQueueAccessToken": fakeJWT(time.Now().Add(time.Hour)),
			"statistics": map[string]any{
				"totalAvailableJobs": 0,
				"totalAssignedJobs":  seedAssigned,
				"totalRunningJobs":   seedRunning,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(session)
		return
	}
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func (h *brokerHarness) handleQueue(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/queue/")
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	h.mux.Lock()
	entry, scripted := h.script[name]
	header := r.Header.Get("X-ScaleSetMaxCapacity")
	capVal := uint(0)
	if _, err := fmt.Sscanf(header, "%d", &capVal); err == nil {
		h.headers[name] = append(h.headers[name], capVal)
	}
	h.pollCount[name]++
	h.mux.Unlock()

	// A small delay keeps the listener's loop from hot-spinning; the
	// broker's real hold is 50 seconds, irrelevant here.
	time.Sleep(10 * time.Millisecond)

	if !scripted || entry.nilMessage {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	h.mux.Lock()
	h.messageSent[name]++
	messageID := h.messageSent[name]
	h.mux.Unlock()

	message := params.RunnerScaleSetMessage{
		MessageID:   messageID,
		MessageType: string(params.MessageTypeRunnerScaleSetJobMessages),
		Body:        "[]",
		Statistics: &params.RunnerScaleSetStatistic{
			TotalAvailableJobs: entry.available,
			TotalAssignedJobs:  entry.assigned,
			TotalRunningJobs:   entry.running,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(message)
}

func (h *brokerHarness) setScript(name string, entry brokerScriptEntry) {
	h.mux.Lock()
	defer h.mux.Unlock()
	h.script[name] = entry
}

func (h *brokerHarness) lastHeader(name string) (uint, bool) {
	h.mux.Lock()
	defer h.mux.Unlock()
	values := h.headers[name]
	if len(values) == 0 {
		return 0, false
	}
	return values[len(values)-1], true
}

func (h *brokerHarness) requireHeaderEventually(name string, want uint, what string) {
	h.t.Helper()
	require.Eventually(h.t, func() bool {
		got, ok := h.lastHeader(name)
		return ok && got == want
	}, 20*time.Second, 50*time.Millisecond,
		"%s: waiting for %s to advertise %d", what, name, want)
}

// requireHeaderStays fails if the set's header leaves the wanted value
// within the window: the regression proof that an update without tags must
// not open the set.
func (h *brokerHarness) requireHeaderStays(name string, want uint, window time.Duration, what string) {
	h.t.Helper()
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		got, ok := h.lastHeader(name)
		if ok {
			require.Equal(h.t, want, got, "%s: %s must keep advertising %d", what, name, want)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func tieredTestScaleSet(id uint, scaleSetID int, orgID, name string, maxRunners uint, tags []params.Tag) params.ScaleSet {
	return params.ScaleSet{
		ID:         id,
		ScaleSetID: scaleSetID,
		OrgID:      orgID,
		Name:       name,
		Enabled:    true,
		MaxRunners: maxRunners,
		Tags:       tags,
	}
}

// tieredTestRepoScaleSet is a set registered to one repository, the shape
// the host-restricted overflow sets take.
func tieredTestRepoScaleSet(id uint, scaleSetID int, repoID, name string, maxRunners uint, tags []params.Tag) params.ScaleSet {
	return params.ScaleSet{
		ID:         id,
		ScaleSetID: scaleSetID,
		RepoID:     repoID,
		Name:       name,
		Enabled:    true,
		MaxRunners: maxRunners,
		Tags:       tags,
	}
}

func TestTieredOrderThroughListenerAndWorker(t *testing.T) {
	orgID := "test-org-id"
	harness := newBrokerHarness(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// One mock github client per entity: the worker's own GetScaleSetClient
	// path picks it out of the cache and builds the real scale set client
	// on top, pointed at the harness.
	ghCli := ghMocks.NewGithubClient(t)
	entity := params.ForgeEntity{ID: orgID, EntityType: params.ForgeEntityTypeOrganization}
	ghCli.On("GetEntity").Return(entity).Maybe()
	baseURL, err := url.Parse(harness.srv.URL)
	require.NoError(t, err)
	ghCli.On("GithubBaseURL").Return(baseURL).Maybe()
	expiry := time.Now().Add(time.Hour)
	tokenString := "test-registration-token"
	ghCli.On("CreateEntityRegistrationToken", mock.Anything).Return(
		&github.RegistrationToken{Token: &tokenString, ExpiresAt: &github.Timestamp{Time: expiry}}, nil, nil).Maybe()
	cache.SetGithubClient(orgID, ghCli)

	oracle := NewTierOracle([]config.CapacityTier{
		{
			Name:  "large",
			Tiers: [][]string{{"fast-org"}, {"overflow-org"}},
		},
	})
	require.NotNil(t, oracle)

	// The overflow set belongs to a repository, the fast set to the
	// organisation: the order reaches across entity kinds inside one
	// class, which is exactly why the oracle is one shared object for all
	// of GARM.
	repoID := "test-repo-id"
	repoEntity := params.ForgeEntity{ID: repoID, EntityType: params.ForgeEntityTypeRepository}
	repoCli := ghMocks.NewGithubClient(t)
	repoCli.On("GetEntity").Return(repoEntity).Maybe()
	repoCli.On("GithubBaseURL").Return(baseURL).Maybe()
	repoCli.On("CreateEntityRegistrationToken", mock.Anything).Return(
		&github.RegistrationToken{Token: &tokenString, ExpiresAt: &github.Timestamp{Time: expiry}}, nil, nil).Maybe()
	cache.SetGithubClient(repoID, repoCli)

	tags := []params.Tag{{Name: "self-hosted"}, {Name: "linux"}}
	fastSet := tieredTestScaleSet(1, 11, orgID, "fast-org", 3, tags)
	overflowSet := tieredTestRepoScaleSet(2, 22, repoID, "overflow-org", 4, tags)

	newWorker := func(scaleSet params.ScaleSet) *Worker {
		setEntity, err := scaleSet.GetEntity()
		if err != nil {
			t.Fatalf("scale set entity: %v", err)
		}
		return &Worker{
			ctx:            ctx,
			store:          tieredTestStore{},
			scaleSet:       scaleSet,
			entity:         setEntity,
			controllerInfo: params.ControllerInfo{ControllerID: uuid.New()},
			runners:        map[string]params.Instance{},
			tierOracle:     oracle,
		}
	}

	fastWorker := newWorker(fastSet)
	overflowWorker := newWorker(overflowSet)

	// The listeners are built exactly the way the scaleset worker builds
	// them in production.
	fastListener := newListener(ctx, fastWorker, oracle)
	overflowListener := newListener(ctx, overflowWorker, oracle)
	fastWorker.listener = fastListener
	overflowWorker.listener = overflowListener
	require.NoError(t, fastListener.Start())
	require.NoError(t, overflowListener.Start())
	defer fastListener.Stop()     //nolint:errcheck // test cleanup
	defer overflowListener.Stop() //nolint:errcheck // test cleanup

	// Phase 1: empty polls everywhere. fast-org's seeded session
	// statistics say it is full, so the overflow advertises its full
	// maximum; with the pre-fix behavior a full set would have counted as
	// free here and closed the overflow.
	harness.requireHeaderEventually("overflow-org", 4, "no figures anywhere")
	harness.requireHeaderEventually("fast-org", 3, "fast-org always open")

	// Phase 2: fast-org's first statistics arrive in a message: one job
	// assigned, one running. The free place in the organisation's set
	// closes the repository's overflow; it advertises its own assigned
	// jobs, zero here.
	harness.setScript("fast-org", brokerScriptEntry{assigned: 1, running: 1})
	harness.requireHeaderEventually("overflow-org", 0, "free place in fast-org")
	harness.requireHeaderStays("fast-org", 3, 500*time.Millisecond, "earliest tier")

	// Phase 3: the worker's own update path, with the reload shape the
	// database sends after a message: same set but no tags. The order
	// must survive it exactly.
	tagless := overflowSet
	tagless.Tags = nil
	overflowWorker.handleScaleSetEvent(dbCommon.ChangePayload{
		Operation: dbCommon.UpdateOperation,
		Payload:   tagless,
	})
	taglessFast := fastSet
	taglessFast.Tags = nil
	fastWorker.handleScaleSetEvent(dbCommon.ChangePayload{
		Operation: dbCommon.UpdateOperation,
		Payload:   taglessFast,
	})
	harness.requireHeaderStays("overflow-org", 0, time.Second, "tagless update must not reopen the overflow")

	// Phase 4: fast-org fills up. The overflow opens fully again.
	harness.setScript("fast-org", brokerScriptEntry{assigned: 3, running: 3})
	harness.requireHeaderEventually("overflow-org", 4, "fast-org full")
}
