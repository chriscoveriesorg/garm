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
	"sort"
	"sync"
	"time"

	"github.com/cloudbase/garm/config"
)

// listenerFreshness is how long a listener's last successful poll stays
// meaningful. The broker holds a long poll for up to ~50 seconds, so a
// listener silent for two full poll cycles is not answering.
const listenerFreshness = 120 * time.Second

// defaultNoTakerSeconds is the fleet owner's value of 27 Dec 2026: after 60
// seconds without a taker every tier opens.
const defaultNoTakerSeconds = 60

// tierSetState is the oracle's view of one scale set, fed by its listener
// after every poll.
type tierSetState struct {
	enabled       bool
	lastPoll      time.Time
	totalAssigned int
	totalRunning  int
	maxRunners    uint
	// waitingSince is when this set's assigned-but-not-running count
	// first became positive in the current unbroken stretch; the zero
	// time means nothing is waiting.
	waitingSince time.Time
}

// TierOracle decides what capacity each scale set in a tiered label class
// advertises to the GitHub broker on its long poll. It exists so that a
// later overflow tier does not draw jobs while an earlier tier that can
// take the same labels still has a free place. Every input comes from the
// listeners themselves; the database is never read here, and MaxRunners in
// the database is never written.
type TierOracle struct {
	mux     sync.Mutex
	classes []oracleClass
	now     func() time.Time
}

type oracleClass struct {
	labels  []string // sorted, for exact signature matching
	tierOf  map[string]int
	noTaker time.Duration
	sets    map[string]*tierSetState
}

// NewTierOracle builds the oracle from configuration. A nil or empty class
// list yields a nil oracle: every listener then advertises exactly what it
// advertises today, bit for bit.
func NewTierOracle(classes []config.CapacityTier) *TierOracle {
	if len(classes) == 0 {
		return nil
	}
	oracle := &TierOracle{now: time.Now}
	for _, class := range classes {
		labels := append([]string{}, class.Labels...)
		sort.Strings(labels)
		built := oracleClass{
			labels:  labels,
			tierOf:  map[string]int{},
			sets:    map[string]*tierSetState{},
			noTaker: time.Duration(class.NoTakerSeconds) * time.Second,
		}
		if built.noTaker == 0 {
			built.noTaker = defaultNoTakerSeconds * time.Second
		}
		for tier, names := range class.Tiers {
			for _, name := range names {
				built.tierOf[name] = tier
			}
		}
		oracle.classes = append(oracle.classes, built)
	}
	return oracle
}

func sameLabels(sortedA, b []string) bool {
	sortedB := append([]string{}, b...)
	sort.Strings(sortedB)
	if len(sortedA) != len(sortedB) {
		return false
	}
	for i := range sortedA {
		if sortedA[i] != sortedB[i] {
			return false
		}
	}
	return true
}

// classFor returns the class whose label signature exactly matches the
// given labels, or nil. Classification is by the labels a job asks for and
// the set carries, never by names in code.
func (o *TierOracle) classFor(labels []string) *oracleClass {
	for i := range o.classes {
		if sameLabels(o.classes[i].labels, labels) {
			return &o.classes[i]
		}
	}
	return nil
}

func (o *TierOracle) stateLocked(class *oracleClass, name string) *tierSetState {
	state, ok := class.sets[name]
	if !ok {
		state = &tierSetState{}
		class.sets[name] = state
	}
	return state
}

// Report feeds one listener's freshest knowledge into the oracle: the set's
// enabled flag, its maximum, and the broker statistics of the last message.
// A poll without a message carries no new statistics and passes nil.
func (o *TierOracle) Report(name string, labels []string, enabled bool, maxRunners uint, totalAssigned, totalRunning int, hasStatistics bool) {
	class := o.classFor(labels)
	if class == nil {
		return
	}
	now := o.now()
	o.mux.Lock()
	defer o.mux.Unlock()
	state := o.stateLocked(class, name)
	state.enabled = enabled
	state.lastPoll = now
	state.maxRunners = maxRunners
	if hasStatistics {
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
// X-ScaleSetMaxCapacity on its next poll for the named set.
//
//   - A set in the earliest tier, a set no class knows, and a set whose
//     class lists it in no tier all advertise maxRunners (fail open).
//   - A set in a later tier advertises only what it is running as long as
//     an earlier tier that can take the same labels still has a free
//     place: enabled, answering within two poll cycles, and holding fewer
//     assigned jobs than its maximum.
//   - Once every earlier tier is full, closed or not answering, the set
//     advertises its full maxRunners.
//   - Escape from deadlock: if any set in the class has a job assigned
//     without a runner taking it for longer than the class's no-taker
//     seconds, every tier advertises its full maxRunners.
func (o *TierOracle) AdvertisedCapacity(name string, labels []string, maxRunners uint) uint {
	if o == nil {
		return maxRunners
	}
	class := o.classFor(labels)
	if class == nil {
		return maxRunners
	}
	tier, listed := class.tierOf[name]
	if !listed || tier == 0 {
		return maxRunners
	}
	now := o.now()
	o.mux.Lock()
	defer o.mux.Unlock()

	// The deadlock escape outranks every other consideration. Only a set
	// that is enabled and still answering can hold a rescuable job: a dead
	// or closed set opens the later tiers through the freshness rule
	// already, and its frozen statistics must not fire the escape forever.
	for setName := range class.sets {
		state := class.sets[setName]
		if !state.enabled || now.Sub(state.lastPoll) > listenerFreshness {
			continue
		}
		if !state.waitingSince.IsZero() && now.Sub(state.waitingSince) > class.noTaker {
			return maxRunners
		}
	}

	for earlier := 0; earlier < tier; earlier++ {
		for setName, setTier := range class.tierOf {
			if setTier != earlier {
				continue
			}
			state, known := class.sets[setName]
			if !known || !state.enabled {
				continue
			}
			if now.Sub(state.lastPoll) > listenerFreshness {
				continue
			}
			if uint(state.totalAssigned) < state.maxRunners {
				// An earlier tier can still take the same labels: stay
				// soft-closed, advertising only what this set is running.
				self := o.stateLocked(class, name)
				running := uint(self.totalRunning)
				return running
			}
		}
	}
	return maxRunners
}
