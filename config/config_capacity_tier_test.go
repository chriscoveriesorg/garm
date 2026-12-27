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
		Name:   "large",
		Labels: []string{"self-hosted", "Linux", "X64", "own-ci", "ci-cd", "compile", "rust"},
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

func TestCapacityTierRejectsEmptyLabels(t *testing.T) {
	t.Parallel()
	tier := validTier()
	tier.Labels = nil
	require.Error(t, tier.Validate())
}

func TestCapacityTierRejectsDuplicateLabels(t *testing.T) {
	t.Parallel()
	tier := validTier()
	tier.Labels = append(tier.Labels, "rust")
	require.Error(t, tier.Validate())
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

func TestConfigRejectsTwoClassesWithTheSameLabels(t *testing.T) {
	cfg := getDefaultConfig(t)
	cfg.CapacityTiers = []CapacityTier{
		validTier(),
		{
			Name:   "large-copy",
			Labels: []string{"rust", "compile", "ci-cd", "own-ci", "X64", "Linux", "self-hosted"},
			Tiers:  [][]string{{"other-org"}},
		},
	}
	err := cfg.Validate()
	require.Error(t, err)
	require.Contains(t, err.Error(), "same labels")
}

func TestConfigWithoutCapacityTiersStaysValid(t *testing.T) {
	cfg := getDefaultConfig(t)
	require.NoError(t, cfg.Validate())
	require.Empty(t, cfg.CapacityTiers)
}
