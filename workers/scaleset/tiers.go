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
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/cloudbase/garm/config"
)

// listenerFreshness is how long a listener's last successful poll stays
// meaningful. The broker holds a long poll for up to ~50 seconds, so a
// listener silent for two full poll cycles is not answering.
const listenerFreshness = 120 * time.Second

// defaultNoTakerSeconds is the deadlock escape: after this long with a job
// assigned and no runner taking it, every tier of the class opens.
const defaultNoTakerSeconds = 60

// The reasons a set opens or closes, in one place. They end up in the
// listener's info log line every time a set's advertised capacity changes,
// so the log alone shows whether the order is working and why.
const (
	// reasonNotTiered is a set no configured class lists: it always
	// advertises its full maximum, exactly as without the feature.
	reasonNotTiered = "not in any tier"
	// reasonEarliestTier is a set in the earliest tier of its class.
	reasonEarliestTier = "earliest tier"
	// reasonFreePlaceEarlier closes a later tier: an earlier tier can
	// still take jobs, so the set advertises only its assigned jobs.
	reasonFreePlaceEarlier = "free place in earlier tier"
	// reasonNoTaker opens every tier: a job has been assigned without a
	// runner taking it for longer than the class's no-taker seconds.
	reasonNoTaker = "job without a taker"
	// reasonInterval opens a soft-closed set for one poll each time its
	// configured interval has passed, so jobs only it can take get a
	// chance to be assigned.
	reasonInterval = "interval"
)

// reasonEarlierState is the state one earlier-tier set was found in during
// the free-place scan; the opening reason is built from these.
func reasonEarlierState(name, state string) string {
	return fmt.Sprintf("%s %s", name, state)
}

const (
	earlierFull      = "full"
	earlierClosed    = "closed"
	earlierSilent    = "silent"
	earlierNoFigures = "no figures yet"
)

// tierSetState is the oracle's view of one scale set, fed by its listener
// after every poll.
type tierSetState struct {
	enabled    bool
	lastPoll   time.Time
	maxRunners uint
	// hasFigures is false until the first broker statistics arrive, from
	// the session creation answer or from a message. A set without figures
	// must not hold a later tier closed: it may be full, nobody knows.
	hasFigures    bool
	totalAssigned int
	totalRunning  int
	// waitingSince is when this set's assigned-but-not-running count
	// first became positive in the current unbroken stretch; the zero
	// time means nothing is waiting.
	waitingSince time.Time
	// lastIntervalOpen is when this set last opened for one poll through
	// its interval. Seeded at state creation so the count runs per set
	// from its listener's start, never from the clock.
	lastIntervalOpen time.Time
}

// TierOracle decides what capacity each scale set in a tiered class
// advertises to the GitHub broker on its long poll. It exists so that a
// later overflow tier does not draw jobs while an earlier tier still has a
// free place. Classes are exactly the scale sets listed in their tiers:
// nothing is ever guessed from a name, and labels play no part. Every input
// comes from the listeners themselves; the database is never read here, and
// MaxRunners in the database is never written.
type TierOracle struct {
	mux sync.Mutex
	// classes in configuration order; classOf maps a listed scale set name
	// to its class. A name in two classes is a configuration error, so the
	// map is unambiguous.
	classes []*oracleClass
	classOf map[string]*oracleClass
	// reporters records which scale set database IDs have reported under
	// each name. The ID is unique across all of GARM's single database,
	// so two IDs under one name mean the name exists twice.
	reporters map[string]map[uint]bool
	now       func() time.Time
}

type oracleClass struct {
	name      string
	tiers     [][]string // ordered, earliest first
	tierOf    map[string]int
	openEvery map[string]time.Duration
	noTaker   time.Duration
	sets      map[string]*tierSetState
	// degraded is set when one listed name reports from two different
	// scale sets: names must be unique across all of GARM for the order
	// to mean anything, so the class fails open, exactly as unconfigured.
	degraded bool
}

// NewTierOracle builds the oracle from configuration. A nil or empty class
// list yields a nil oracle: every listener then advertises exactly what it
// advertises today, bit for bit.
func NewTierOracle(classes []config.CapacityTier) *TierOracle {
	if len(classes) == 0 {
		return nil
	}
	oracle := &TierOracle{
		classOf:   map[string]*oracleClass{},
		reporters: map[string]map[uint]bool{},
		now:       time.Now,
	}
	for _, class := range classes {
		built := &oracleClass{
			name:      class.Name,
			tiers:     class.Tiers,
			tierOf:    map[string]int{},
			openEvery: map[string]time.Duration{},
			noTaker:   time.Duration(class.NoTakerSeconds) * time.Second,
			sets:      map[string]*tierSetState{},
		}
		if built.noTaker == 0 {
			built.noTaker = defaultNoTakerSeconds * time.Second
		}
		for tier, names := range class.Tiers {
			for _, name := range names {
				built.tierOf[name] = tier
				oracle.classOf[name] = built
			}
		}
		for name, seconds := range class.OpenEvery {
			if seconds > 0 {
				built.openEvery[name] = time.Duration(seconds) * time.Second
			}
		}
		oracle.classes = append(oracle.classes, built)
	}
	return oracle
}

// ConfiguredNames returns every scale set name the configuration lists, for
// the startup warning about names no existing scale set matches.
func (o *TierOracle) ConfiguredNames() []string {
	if o == nil {
		return nil
	}
	names := make([]string, 0, len(o.classOf))
	for name := range o.classOf {
		names = append(names, name)
	}
	return names
}

func (o *TierOracle) stateLocked(class *oracleClass, name string) *tierSetState {
	state, ok := class.sets[name]
	if !ok {
		state = &tierSetState{lastIntervalOpen: o.now()}
		class.sets[name] = state
	}
	return state
}

// Report feeds one listener's freshest knowledge into the oracle: the set's
// database ID, which is unique across all of GARM, its enabled flag, its
// maximum, and the broker statistics of the last message or of the session
// creation answer. A poll without a message carries no new statistics and
// passes hasStatistics false. Every successful poll, empty or not, proves
// the listener is answering.
//
// If two different IDs ever report under one name, the name exists twice
// in the installation and the order cannot know which set is which: the
// class is marked degraded and behaves exactly as unconfigured.
func (o *TierOracle) Report(name string, id uint, enabled bool, maxRunners uint, totalAssigned, totalRunning int, hasStatistics bool) {
	if o == nil {
		return
	}
	class := o.classOf[name]
	if class == nil {
		return
	}
	now := o.now()
	o.mux.Lock()
	defer o.mux.Unlock()
	ids := o.reporters[name]
	if ids == nil {
		ids = map[uint]bool{}
		o.reporters[name] = ids
	}
	ids[id] = true
	if len(ids) > 1 && !class.degraded {
		class.degraded = true
		slog.Warn("capacity_tier: scale set name exists twice, class fails open",
			"scale_set_name", name, "class", class.name)
	}
	state := o.stateLocked(class, name)
	state.enabled = enabled
	state.lastPoll = now
	state.maxRunners = maxRunners
	if hasStatistics {
		state.hasFigures = true
		state.totalAssigned = totalAssigned
		state.totalRunning = totalRunning
	}
	if state.totalAssigned > state.totalRunning {
		if state.waitingSince.IsZero() {
			state.waitingSince = now
		}
	} else {
		state.waitingSince = time.Time{}
	}
}

// AdvertisedCapacity returns the number the listener must send as
// X-ScaleSetMaxCapacity on its next poll for the named set, and the reason
// for it in one of the constants above, for the transition log line.
//
//   - A set no class lists, and a set in the earliest tier of its class,
//     advertise maxRunners (fail open).
//   - A set in a later tier advertises only its assigned jobs as long as
//     an earlier tier still has a free place: enabled, answering within two
//     poll cycles, holding figures, and holding fewer assigned jobs than
//     its maximum. The assigned count covers running plus waiting jobs, so
//     a runner still starting is already counted.
//   - Once every earlier tier is full, closed, silent or without figures,
//     the set advertises its full maxRunners.
//   - Escape from deadlock: if any enabled and answering set in the class
//     has a job assigned without a runner taking it for longer than the
//     class's no-taker seconds, every tier advertises its full maxRunners.
//   - A set with open_every configured opens for one poll each time the
//     interval has passed even while an earlier tier has a free place.
func (o *TierOracle) AdvertisedCapacity(name string, maxRunners uint) (uint, string) {
	if o == nil {
		return maxRunners, reasonNotTiered
	}
	class := o.classOf[name]
	if class == nil {
		return maxRunners, reasonNotTiered
	}
	tier := class.tierOf[name]
	now := o.now()
	o.mux.Lock()
	defer o.mux.Unlock()
	if class.degraded {
		return maxRunners, "name exists twice, class open"
	}

	// The deadlock escape outranks every other consideration. Only a set
	// that is enabled and still answering can hold a rescuable job: a dead
	// or closed set opens the later tiers through the scan already, and
	// its frozen statistics must not fire the escape forever.
	for setName := range class.sets {
		state := class.sets[setName]
		if !state.enabled || now.Sub(state.lastPoll) > listenerFreshness {
			continue
		}
		if !state.waitingSince.IsZero() && now.Sub(state.waitingSince) > class.noTaker {
			return maxRunners, fmt.Sprintf("%s in %s", reasonNoTaker, setName)
		}
	}

	if tier == 0 {
		return maxRunners, reasonEarliestTier
	}

	// Scan the earlier tiers in order, sets in configuration order, so the
	// reason is deterministic when several states apply at once.
	var states []string
	freePlace := ""
scan:
	for earlier := 0; earlier < tier; earlier++ {
		for _, setName := range class.tiers[earlier] {
			state, known := class.sets[setName]
			switch {
			case !known || !state.enabled:
				states = append(states, reasonEarlierState(setName, earlierClosed))
			case now.Sub(state.lastPoll) > listenerFreshness:
				states = append(states, reasonEarlierState(setName, earlierSilent))
			case !state.hasFigures:
				states = append(states, reasonEarlierState(setName, earlierNoFigures))
			case uint(state.totalAssigned) < state.maxRunners:
				freePlace = setName
				break scan
			default:
				states = append(states, reasonEarlierState(setName, earlierFull))
			}
		}
	}
	if freePlace == "" {
		return maxRunners, "earlier tiers: " + strings.Join(states, ", ")
	}

	// An earlier tier can still take jobs. The interval opening is the one
	// exception: one poll at full maximum each time it has passed.
	if interval, ok := class.openEvery[name]; ok {
		self := o.stateLocked(class, name)
		if now.Sub(self.lastIntervalOpen) >= interval {
			self.lastIntervalOpen = now
			return maxRunners, reasonInterval
		}
	}

	self := o.stateLocked(class, name)
	advertise := uint(self.totalAssigned)
	if !self.hasFigures {
		advertise = 0
	} else if advertise > maxRunners {
		advertise = maxRunners
	}
	return advertise, fmt.Sprintf("%s (%s)", reasonFreePlaceEarlier, freePlace)
}
