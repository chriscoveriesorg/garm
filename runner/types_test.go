package runner

import (
	"testing"

	"github.com/cloudbase/garm-provider-common/params"
	"github.com/stretchr/testify/require"
)

func TestSupportedOSTypeIncludesDarwin(t *testing.T) {
	require.True(t, IsSupportedOSType(params.Linux))
	require.True(t, IsSupportedOSType(params.Windows))
	require.True(t, IsSupportedOSType(params.Darwin))
	require.False(t, IsSupportedOSType(params.Unknown))
}

// A newer garm-provider-common renamed the macOS constant from MacOS
// ("macos") to Darwin ("darwin"). Rows written before the rename still store
// "macos" - a live MacDad scale set does - so both spellings must compare
// equal wherever an OS type is matched or validated, with no data migration.
func TestSameOSTypeKeepsStoredMacosMatching(t *testing.T) {
	const storedMacos params.OSType = "macos"
	require.True(t, SameOSType(storedMacos, params.Darwin))
	require.True(t, SameOSType(params.Darwin, storedMacos))
	require.True(t, SameOSType(storedMacos, storedMacos))
	require.True(t, SameOSType(params.Linux, params.Linux))
	require.False(t, SameOSType(params.Linux, params.Darwin))
	require.False(t, SameOSType(storedMacos, params.Linux))
	require.False(t, SameOSType(params.Windows, storedMacos))
}
