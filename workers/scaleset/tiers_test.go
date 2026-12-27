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
	"strings"
	"testing"
	"time"

	"github.com/cloudbase/garm/config"
)

// The test topology mirrors a four-tier overflow order with generic names:
// an early fast tier, a second tier, a third tier of two equivalent sets,
// and a late overflow tier. A second class covers a different runner size.
func testClasses() []config.CapacityTier {
	return []config.CapacityTier{
		{
			Name: "large",
			Tiers: [][]string{
				{"fast-org"},
				{"second-org"},
				{"office-a-org", "office-b-org"},
				{"overflow-org"},
			},
		},
		{
			Name: "small",
			Tiers: [][]string{
				{"fast-small"},
				{"second-small"},
			},
		},
	}
}

func oracleWithClock(classes []config.CapacityTier) (*TierOracle, *time.Time) {
	oracle := NewTierOracle(classes)
	if oracle == nil {
		return nil, nil
	}
	fakeNow := time.Now()
	oracle.now = func() time.Time { return fakeNow }
	return oracle, &fakeNow
}

func advertise(t *testing.T, oracle *TierOracle, name string, maxRunners uint) uint {
	t.Helper()
	advertised, _ := oracle.AdvertisedCapacity(name, maxRunners)
	return advertised
}

func TestUnconfiguredOracleIsNil(t *testing.T) {
	if oracle := NewTierOracle(nil); oracle != nil {
		t.Fatal("an empty class list must yield a nil oracle: exact-today behavior")
	}
}

func TestUnlistedSetAdvertisesFullMaximum(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	got := advertise(t, oracle, "never-configured", 5)
	if got != 5 {
		t.Fatalf("unlisted set must fail open, got %d", got)
	}
}

func TestLaterTierSoftClosesWhileEarlierTierHasAFreePlace(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 1, 1, true)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 1 {
		t.Fatalf("soft-closed set advertises its assigned jobs, got %d", got)
	}
}

func TestSoftCloseCountsWaitingJobsNotOnlyRunning(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 1, 1, true)
	// Two assigned, none running yet: both are starting. Reporting the
	// running count here would report zero and invite more assignments
	// exactly while the runners are booting.
	oracle.Report("overflow-org", 5, true, 4, 2, 0, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 2 {
		t.Fatalf("soft-closed set must advertise assigned, not running, got %d", got)
	}
}

func TestSoftCloseReportsZeroOnAnIdleSet(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 0, 0, true)
	oracle.Report("overflow-org", 5, true, 4, 0, 0, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 0 {
		t.Fatalf("idle soft-closed set must advertise exactly 0, got %d", got)
	}
}

func TestLaterTierOpensWhenEarlierTiersAreFull(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 3, 3, true)
	oracle.Report("second-org", 2, true, 12, 12, 12, true)
	oracle.Report("office-a-org", 3, true, 2, 2, 2, true)
	oracle.Report("office-b-org", 4, true, 2, 2, 2, true)
	oracle.Report("overflow-org", 5, true, 4, 0, 0, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 4 {
		t.Fatalf("all earlier tiers full: the overflow must open fully, got %d", got)
	}
}

func TestLaterTierOpensWhenAnEarlierTierIsClosed(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, false, 3, 1, 1, true) // disabled
	oracle.Report("second-org", 2, true, 12, 12, 12, true)
	oracle.Report("office-a-org", 3, true, 2, 2, 2, true)
	oracle.Report("office-b-org", 4, true, 2, 2, 2, true)
	oracle.Report("overflow-org", 5, true, 4, 0, 0, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 4 {
		t.Fatalf("closed earlier tiers must not hold the overflow closed, got %d", got)
	}
}

func TestLaterTierOpensWhenAnEarlierTierStopsAnswering(t *testing.T) {
	oracle, now := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 1, 1, true)
	oracle.Report("second-org", 2, true, 12, 12, 12, true)
	oracle.Report("office-a-org", 3, true, 2, 2, 2, true)
	oracle.Report("office-b-org", 4, true, 2, 2, 2, true)
	oracle.Report("overflow-org", 5, true, 4, 0, 0, true)

	// fast-org falls silent: its last successful poll ages beyond two
	// poll cycles while the others keep reporting.
	*now = now.Add(3 * time.Minute)
	oracle.Report("second-org", 2, true, 12, 12, 12, true)
	oracle.Report("office-a-org", 3, true, 2, 2, 2, true)
	oracle.Report("office-b-org", 4, true, 2, 2, 2, true)
	oracle.Report("overflow-org", 5, true, 4, 0, 0, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 4 {
		t.Fatalf("a silent earlier tier must not hold the overflow closed, got %d", got)
	}
}

func TestSetWithoutFiguresDoesNotHoldLaterTiersClosed(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	// After a restart the first empty poll proves fast-org answers but
	// carries no statistics. It may be full; nobody knows. It must not
	// count as a free place.
	oracle.Report("fast-org", 1, true, 3, 0, 0, false)
	oracle.Report("overflow-org", 5, true, 4, 0, 0, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 4 {
		t.Fatalf("a set without figures must not hold the overflow closed, got %d", got)
	}
}

func TestSeededStatisticsAfterRestartCloseTheOverflowAgain(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 0, 0, false)
	oracle.Report("overflow-org", 5, true, 4, 0, 0, true)
	if got := advertise(t, oracle, "overflow-org", 4); got != 4 {
		t.Fatalf("before figures: overflow must be open, got %d", got)
	}

	// The session creation answer or the first message carries figures:
	// fast-org has a free place and the overflow closes again.
	oracle.Report("fast-org", 1, true, 3, 1, 1, true)
	got := advertise(t, oracle, "overflow-org", 4)
	if got != 0 {
		t.Fatalf("with figures showing a free place the overflow must close, got %d", got)
	}
}

func TestNoTakerEscapeOpensEveryTier(t *testing.T) {
	oracle, now := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 1, 1, true)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)
	if got := advertise(t, oracle, "overflow-org", 4); got != 1 {
		t.Fatalf("soft-closed before the escape, got %d", got)
	}

	// A job sits assigned to fast-org without a runner taking it. The set
	// is enabled and answering - a rescuable job. After 60 seconds every
	// tier opens.
	oracle.Report("fast-org", 1, true, 3, 2, 1, true)
	*now = now.Add(61 * time.Second)
	oracle.Report("fast-org", 1, true, 3, 2, 1, true)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 4 {
		t.Fatalf("60 seconds without a taker must open every tier, got %d", got)
	}
}

func TestNoTakerEscapeIgnoresDeadSets(t *testing.T) {
	oracle, now := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 2, 1, true) // one waiting
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)

	// fast-org dies with a job still waiting in its frozen statistics.
	// That must not fire the escape forever; it already opens the later
	// tiers through the silent rule.
	*now = now.Add(3 * time.Minute)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 4 {
		t.Fatalf("silent earlier tier opens the overflow anyway, got %d", got)
	}
	_, reason := oracle.AdvertisedCapacity("overflow-org", 4)
	if strings.Contains(reason, reasonNoTaker) {
		t.Fatalf("a dead set must not fire the no-taker escape, reason %q", reason)
	}
}

func TestNoTakerEscapeResetsWhenTheJobStarts(t *testing.T) {
	oracle, now := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 2, 1, true)
	*now = now.Add(30 * time.Second)
	// The runner takes the job before the 60 seconds pass.
	oracle.Report("fast-org", 1, true, 3, 2, 2, true)
	*now = now.Add(61 * time.Second)
	oracle.Report("fast-org", 1, true, 3, 2, 2, true)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 1 {
		t.Fatalf("the escape must reset when the job starts, got %d", got)
	}
}

func TestClassesStayApart(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	// The small class's early tier is full. That must not open the large
	// overflow, and the large free place must not close second-small.
	oracle.Report("fast-small", 6, true, 2, 2, 2, true)
	oracle.Report("fast-org", 1, true, 3, 0, 0, true)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)
	oracle.Report("second-small", 7, true, 2, 1, 1, true)

	if got := advertise(t, oracle, "overflow-org", 4); got != 1 {
		t.Fatalf("the large overflow answers to the large class only, got %d", got)
	}
	if got := advertise(t, oracle, "second-small", 2); got != 2 {
		t.Fatalf("fast-small full must open second-small fully, got %d", got)
	}
}

func TestIntervalOpensOnePollAndClosesAgain(t *testing.T) {
	classes := testClasses()
	classes[0].OpenEvery = map[string]int{"second-org": 300}
	oracle, now := oracleWithClock(classes)
	oracle.Report("fast-org", 1, true, 3, 0, 0, true)
	oracle.Report("second-org", 2, true, 12, 1, 1, true)

	if got := advertise(t, oracle, "second-org", 12); got != 1 {
		t.Fatalf("soft-closed inside the interval, got %d", got)
	}

	*now = now.Add(301 * time.Second)
	oracle.Report("fast-org", 1, true, 3, 0, 0, true)
	oracle.Report("second-org", 2, true, 12, 1, 1, true)

	opened, reason := oracle.AdvertisedCapacity("second-org", 12)
	if opened != 12 {
		t.Fatalf("the interval must open one poll at full maximum, got %d", opened)
	}
	if !strings.Contains(reason, reasonInterval) {
		t.Fatalf("the opening must name the interval reason, got %q", reason)
	}
	// The opening is consumed; the very next poll soft-closes again.
	if got := advertise(t, oracle, "second-org", 12); got != 1 {
		t.Fatalf("after one open poll the set must close again, got %d", got)
	}
}

func TestSetWithoutIntervalNeverOpens(t *testing.T) {
	oracle, now := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 0, 0, true)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)

	*now = now.Add(time.Hour)
	oracle.Report("fast-org", 1, true, 3, 0, 0, true)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)

	if got := advertise(t, oracle, "overflow-org", 4); got != 1 {
		t.Fatalf("a set without open_every must never open on an interval, got %d", got)
	}
}

// TestRecordedMessageSequence drives the oracle with a sequence of broker
// answers in the shape the listener actually sees them: empty long polls
// carrying nothing, and messages carrying statistics. The figures are
// control data of the test.
func TestRecordedMessageSequence(t *testing.T) {
	oracle, now := oracleWithClock(testClasses())
	type poll struct {
		name     string
		id       uint
		max      uint
		assigned int
		running  int
		hasStats bool
		want     uint
		advance  time.Duration
	}
	sequence := []poll{
		// Startup: both sets answer their first empty polls. fast-org has
		// no figures, so the overflow cannot close.
		{name: "fast-org", id: 1, max: 3, hasStats: false, advance: 0},
		{name: "overflow-org", id: 5, max: 4, hasStats: false, want: 4, advance: 50 * time.Second},
		// The first message on fast-org: one job assigned and running.
		// Its figures now hold the overflow closed.
		{name: "fast-org", id: 1, max: 3, assigned: 1, running: 1, hasStats: true, advance: 50 * time.Second},
		{name: "overflow-org", id: 5, max: 4, hasStats: false, want: 0, advance: 50 * time.Second},
		// fast-org fills up completely.
		{name: "fast-org", id: 1, max: 3, assigned: 3, running: 3, hasStats: true, advance: 50 * time.Second},
		{name: "overflow-org", id: 5, max: 4, hasStats: false, want: 4, advance: 50 * time.Second},
		// Work drains; empty polls again.
		{name: "fast-org", id: 1, max: 3, assigned: 1, running: 1, hasStats: true, advance: 50 * time.Second},
		{name: "overflow-org", id: 5, max: 4, assigned: 0, running: 0, hasStats: true, want: 0, advance: 50 * time.Second},
	}
	for step, p := range sequence {
		*now = now.Add(p.advance)
		oracle.Report(p.name, p.id, true, p.max, p.assigned, p.running, p.hasStats)
		if p.name == "overflow-org" {
			if got := advertise(t, oracle, "overflow-org", 4); got != p.want {
				t.Fatalf("step %d: overflow advertises %d, want %d", step, got, p.want)
			}
		}
	}
}

// TestDivergentLabelsDoNotMatter pins cifb's remedy for the label-matching
// failure: classification uses only the configured tier lists, so two sets
// whose real label lists differ - one carries extra accelerator or host
// labels the others lack - are still ordered against each other. The
// oracle never sees labels at all.
func TestDivergentLabelsDoNotMatter(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 1, 1, true)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)
	if got := advertise(t, oracle, "overflow-org", 4); got != 1 {
		t.Fatalf("classification is by tier list alone, got %d", got)
	}
}

func TestDuplicateNameAcrossGarmFailsTheClassOpen(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	// Two different scale sets - distinct database IDs, perhaps an
	// organisation set and a repository set - report under one name. The
	// order cannot know which is which, so the class fails open.
	oracle.Report("fast-org", 1, true, 3, 1, 1, true)
	oracle.Report("fast-org", 99, true, 3, 1, 1, true)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 4 {
		t.Fatalf("a duplicated name must fail the whole class open, got %d", got)
	}
	_, reason := oracle.AdvertisedCapacity("overflow-org", 4)
	if !strings.Contains(reason, "exists twice") {
		t.Fatalf("the reason must name the duplication, got %q", reason)
	}
}

func TestSameSetReportingTwiceIsNotADuplicate(t *testing.T) {
	oracle, _ := oracleWithClock(testClasses())
	oracle.Report("fast-org", 1, true, 3, 1, 1, true)
	oracle.Report("fast-org", 1, true, 3, 1, 1, true)
	oracle.Report("overflow-org", 5, true, 4, 1, 1, true)

	got := advertise(t, oracle, "overflow-org", 4)
	if got != 1 {
		t.Fatalf("one set reporting twice is the normal case, got %d", got)
	}
}
