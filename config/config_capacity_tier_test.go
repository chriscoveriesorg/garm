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
package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func validTier() CapacityTier {
	return CapacityTier{
		Name: "large",
		Tiers: [][]string{
			{"fast-org"},
			{"second-org"},
			{"spare-a-org", "spare-b-org"},
			{"overflow-org"},
		},
	}
}

func TestCapacityTierValidates(t *testing.T) {
	t.Parallel()
	require.NoError(t, validTier().Validate())
}

func TestCapacityTierRejectsEmptyTiers(t *testing.T) {
	t.Parallel()
	tier := validTier()
	tier.Tiers = nil
	require.Error(t, tier.Validate())
}

func TestCapacityTierRejectsASetInTwoTiers(t *testing.T) {
	t.Parallel()
	tier := validTier()
	tier.Tiers[1] = append(tier.Tiers[1], "fast-org")
	require.Error(t, tier.Validate())
}

func TestCapacityTierRejectsNegativeNoTaker(t *testing.T) {
	t.Parallel()
	tier := validTier()
	tier.NoTakerSeconds = -1
	require.Error(t, tier.Validate())
}

func TestCapacityTierRejectsOpenEveryForAnUnlistedSet(t *testing.T) {
	t.Parallel()
	tier := validTier()
	tier.OpenEvery = map[string]int{"never-in-a-tier": 300}
	require.Error(t, tier.Validate())
}

func TestCapacityTierRejectsNonpositiveOpenEvery(t *testing.T) {
	t.Parallel()
	tier := validTier()
	tier.OpenEvery = map[string]int{"second-org": 0}
	require.Error(t, tier.Validate())
}

func TestCapacityTierAcceptsOpenEveryForAListedSet(t *testing.T) {
	t.Parallel()
	tier := validTier()
	tier.OpenEvery = map[string]int{"second-org": 300}
	require.NoError(t, tier.Validate())
}

func TestConfigRejectsASetInTwoClasses(t *testing.T) {
	cfg := getDefaultConfig(t)
	second := validTier()
	second.Name = "small"
	second.Tiers = [][]string{{"fast-small"}, {"second-small"}}
	cfg.CapacityTiers = []CapacityTier{validTier(), second}
	require.NoError(t, cfg.Validate())

	clashing := validTier()
	clashing.Name = "clash"
	clashing.Tiers = [][]string{{"fast-org"}, {"other"}}
	cfg.CapacityTiers = []CapacityTier{validTier(), clashing}
	require.Error(t, cfg.Validate(), "a set in two classes is a configuration error")
}
