/**
 * Package-wide test defaults.
 */
package limits

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
)

// TestMain points the window pool at a path that cannot exist.
//
// Collectors now fall back to another agent's observations, so without this a
// developer's real ~/.omp/agent/agent.db would leak into every "no data"
// assertion and the suite would pass or fail depending on whose machine ran
// it. A test that wants observations overrides the variable with t.Setenv.
func TestMain(m *testing.M) {
	_ = os.Setenv("USAGEBAR_OMP_AGENT_DB", filepath.Join(os.TempDir(), "usagebar-absent-agent.db"))
	// Never start a real Codex app server (it would ask the developer's own
	// account) nor write its cache outside the run. Tests that want a reading
	// install their own reader.
	cacheDir, err := os.MkdirTemp("", "usagebar-codex-app-server")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("USAGEBAR_CODEX_APP_SERVER_CACHE_DIR", cacheDir)
	readCodexAppServerRateLimits = func(string) (*codex.RateLimits, error) { return nil, codex.ErrNoRateLimits }
	code := m.Run()
	_ = os.RemoveAll(cacheDir)
	os.Exit(code)
}
