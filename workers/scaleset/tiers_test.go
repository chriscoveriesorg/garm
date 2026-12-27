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
	"testing"
	"time"

	"github.com/cloudbase/garm/config"
)

// The test topology mirrors a production fleet of four overflow tiers
// with every name and label anonymized: an on-premise set first, a
// second on-premise set, two small-office sets together, and a final
// overflow set. The shapes (seven ordinary runner labels, per-tier
// maxima) are real; the assigned/running counts are the test's own
// control data.
var ordinaryLabels = []string{"self-hosted", "Linux", "X64", "own-ci", "ci-cd", "compile", "rust"}

func testClasses() []config.CapacityTier {
	return []config.CapacityTier{
		{
			Name:   "large",
			Labels: ordinaryLabels,
			Tiers: [][]string{
				{"fast-org"},
				{"second-org"},
				{"spare-a-org", "spare-b-org"},
				{"overflow-org"},
			},
		},
	}
}

func report(oracle *TierOracle, name string, enabled bool, maxRunners uint, assigned, running int) {
	oracle.Report(name, ordinaryLabels, enabled, maxRunners, assigned, running, true)
}

func TestNoOracleKeepsExactTodayBehaviour(t *testing.T) {
	t.Parallel()
	var oracle *TierOracle
	if got := oracle.AdvertisedCapacity("overflow-org", ordinaryLabels, 3); got != 3 {
		t.Fatalf("nil oracle must advertise maxRunners, got %d", got)
	}
	if NewTierOracle(nil) != nil {
		t.Fatal("empty class list must yield a nil oracle")
	}
}

func TestSetInNoClassKeepsExactTodayBehaviour(t *testing.T) {
	t.Parallel()
	oracle := NewTierOracle(testClasses())
	// A small set carries only a small-job label: no class knows it.
	if got := oracle.AdvertisedCapacity("second-small", []string{"small-job"}, 2); got != 2 {
		t.Fatalf("set outside every class must advertise maxRunners, got %d", got)
	}
	// A large set the config does not list fails open, in the earliest tier.
	if got := oracle.AdvertisedCapacity("unlisted-org", ordinaryLabels, 3); got != 3 {
		t.Fatalf("unlisted set must fail open, got %d", got)
	}
}

func TestEarliestTierAlwaysAdvertisesFull(t *testing.T) {
	t.Parallel()
	oracle := NewTierOracle(testClasses())
	report(oracle, "fast-org", true, 3, 0, 0)
	if got := oracle.AdvertisedCapacity("fast-org", ordinaryLabels, 3); got != 3 {
		t.Fatalf("tier 1 must always advertise full, got %d", got)
	}
}

func TestLaterTierSoftClosesWhileEarlierTierHasAFreePlace(t *testing.T) {
	t.Parallel()
	oracle := NewTierOracle(testClasses())
	// fast-org (tier 1) is enabled, answering, and holds 1 of 3: two free places.
	report(oracle, "fast-org", true, 3, 1, 1)
	// overflow-org (tier 4) is running one job of its own already.
	report(oracle, "overflow-org", true, 3, 1, 1)
	if got := oracle.AdvertisedCapacity("overflow-org", ordinaryLabels, 3); got != 1 {
		t.Fatalf("later tier must advertise only what it is running (1), got %d", got)
	}
}

func TestSoftCloseReportsZeroOnAnIdleSet(t *testing.T) {
	t.Parallel()
	oracle := NewTierOracle(testClasses())
	report(oracle, "fast-org", true, 3, 0, 0)
	report(oracle, "overflow-org", true, 3, 0, 0)
	// The value 0 is the correct closed state: it is transmitted literally
	// (proven in both clients) and means "assign me nothing new".
	if got := oracle.AdvertisedCapacity("overflow-org", ordinaryLabels, 3); got != 0 {
		t.Fatalf("idle soft-closed set must advertise 0, got %d", got)
	}
}

func TestLaterTierOpensWhenEarlierTiersAreFull(t *testing.T) {
	t.Parallel()
	oracle := NewTierOracle(testClasses())
	// Every earlier tier at its maximum: no free place anywhere.
	report(oracle, "fast-org", true, 3, 3, 3)
	report(oracle, "second-org", true, 12, 12, 12)
	report(oracle, "spare-a-org", true, 1, 1, 1)
	report(oracle, "spare-b-org", true, 3, 3, 3)
	report(oracle, "overflow-org", true, 3, 0, 0)
	if got := oracle.AdvertisedCapacity("overflow-org", ordinaryLabels, 3); got != 3 {
		t.Fatalf("all earlier tiers full must open the overflow fully, got %d", got)
	}
}

func TestLaterTierOpensWhenAnEarlierTierIsClosed(t *testing.T) {
	t.Parallel()
	oracle := NewTierOracle(testClasses())
	// fast-org disabled: it cannot take anything whatever its numbers say.
	report(oracle, "fast-org", false, 3, 0, 0)
	report(oracle, "second-org", true, 12, 12, 12)
	report(oracle, "spare-a-org", true, 1, 1, 1)
	report(oracle, "spare-b-org", true, 3, 3, 3)
	report(oracle, "overflow-org", true, 3, 0, 0)
	if got := oracle.AdvertisedCapacity("overflow-org", ordinaryLabels, 3); got != 3 {
		t.Fatalf("a closed earlier tier must open the overflow, got %d", got)
	}
}

func TestLaterTierOpensWhenAnEarlierTierIsNotAnswering(t *testing.T) {
	t.Parallel()
	oracle := NewTierOracle(testClasses())
	oracle.now = func() time.Time { return time.Now() }
	// fast-org's last poll is two freshness windows old: not answering.
	// Report with a backdated clock, then advance.
	base := time.Now()
	oracle.now = func() time.Time { return base.Add(-2 * listenerFreshness) }
	report(oracle, "fast-org", true, 3, 0, 0)
	oracle.now = func() time.Time { return base }
	report(oracle, "second-org", true, 12, 12, 12)
	report(oracle, "spare-a-org", true, 1, 1, 1)
	report(oracle, "spare-b-org", true, 3, 3, 3)
	report(oracle, "overflow-org", true, 3, 0, 0)
	if got := oracle.AdvertisedCapacity("overflow-org", ordinaryLabels, 3); got != 3 {
		t.Fatalf("a silent earlier tier must open the overflow, got %d", got)
	}
}

func TestNoTakerEscapeOpensEveryTier(t *testing.T) {
	t.Parallel()
	oracle := NewTierOracle(testClasses())
	base := time.Now()
	// fast-org has a free place, so overflow-org would soft-close...
	report(oracle, "fast-org", true, 3, 1, 0)
	report(oracle, "overflow-org", true, 3, 0, 0)
	if got := oracle.AdvertisedCapacity("overflow-org", ordinaryLabels, 3); got != 0 {
		t.Fatalf("setup: expected soft-close at 0, got %d", got)
	}
	// ...but fast-org's one assigned job has not been taken for over 60
	// seconds while its listener keeps answering normally: its runner
	// infrastructure is suspect, and every tier opens. The fresh report
	// below is what a healthy listener does; the waiting stretch runs
	// unbroken from the first report.
	oracle.now = func() time.Time { return base.Add(2 * time.Minute) }
	report(oracle, "fast-org", true, 3, 1, 0)
	if got := oracle.AdvertisedCapacity("overflow-org", ordinaryLabels, 3); got != 3 {
		t.Fatalf("60s without a taker must open every tier, got %d", got)
	}
	// And tier 2 sees the same opening.
	if got := oracle.AdvertisedCapacity("second-org", ordinaryLabels, 12); got != 12 {
		t.Fatalf("the escape is class-wide, tier 2 must open too, got %d", got)
	}
}

func TestNoTakerResetsWhenTheJobStarts(t *testing.T) {
	t.Parallel()
	oracle := NewTierOracle(testClasses())
	report(oracle, "fast-org", true, 3, 1, 0)
	report(oracle, "overflow-org", true, 3, 0, 0)
	// The job starts: assigned == running, the waiting stretch ends.
	report(oracle, "fast-org", true, 3, 1, 1)
	// 90 seconds keeps fast-org's poll inside the 120 s freshness window while
	// still clearing the 60 s no-taker span, so this test pins exactly the
	// reset and not a borderline clock.
	oracle.now = func() time.Time { return time.Now().Add(90 * time.Second) }
	report(oracle, "fast-org", true, 3, 1, 1)
	if got := oracle.AdvertisedCapacity("overflow-org", ordinaryLabels, 3); got != 0 {
		t.Fatalf("with the job taken the soft-close must hold, got %d", got)
	}
}

func TestLargeAndSmallClassesStayApart(t *testing.T) {
	t.Parallel()
	classes := append(testClasses(), config.CapacityTier{
		Name:   "small",
		Labels: []string{"small-job"},
		Tiers:  [][]string{{"fast-small"}, {"second-small"}},
	})
	oracle := NewTierOracle(classes)
	// The small class's tier 1 is full - but that must not touch the large
	// class at all: overflow-org still soft-closes because large tier 1 is free.
	oracle.Report("fast-small", []string{"small-job"}, true, 2, 2, 2, true)
	report(oracle, "fast-org", true, 3, 1, 1)
	report(oracle, "overflow-org", true, 3, 0, 0)
	if got := oracle.AdvertisedCapacity("overflow-org", ordinaryLabels, 3); got != 0 {
		t.Fatalf("small-class state must not leak into the large class, got %d", got)
	}
	// And within the small class the full tier 1 does open tier 2.
	oracle.Report("second-small", []string{"small-job"}, true, 2, 0, 0, true)
	if got := oracle.AdvertisedCapacity("second-small", []string{"small-job"}, 2); got != 2 {
		t.Fatalf("small tier 2 must open when its own tier 1 is full, got %d", got)
	}
}
