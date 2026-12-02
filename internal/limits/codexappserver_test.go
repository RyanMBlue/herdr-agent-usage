/**
 * Tests for the Codex app-server rate-limit source.
 */
package limits

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
)

// fakeCodexAppServer replaces the app-server reader for one test and counts
// how often it is asked.
type fakeCodexAppServer struct {
	windows *codex.RateLimits
	err     error
	calls   int
	homes   []string
}

func installCodexAppServer(t *testing.T, fake *fakeCodexAppServer) {
	t.Helper()
	previous := readCodexAppServerRateLimits
	readCodexAppServerRateLimits = func(home string) (*codex.RateLimits, error) {
		fake.calls++
		fake.homes = append(fake.homes, home)
		return fake.windows, fake.err
	}
	t.Cleanup(func() { readCodexAppServerRateLimits = previous })
	t.Setenv("USAGEBAR_CODEX_APP_SERVER_CACHE_DIR", t.TempDir())
	// A developer's own opt-out must not decide what these tests exercise.
	t.Setenv(codexAppServerDisableEnv, "")
}

func liveCodexWindows(fiveHour, weekly float64) *codex.RateLimits {
	window := func(used float64, minutes int, resetsAt int64) *codex.RateLimitWindow {
		return &codex.RateLimitWindow{UsedPercent: used, WindowMinutes: &minutes, ResetsAt: &resetsAt}
	}
	plan := "plus"
	return &codex.RateLimits{Primary: window(fiveHour, 300, 1796179900), Secondary: window(weekly, 10080, 1796528791), PlanType: &plan}
}

// codexHomeWithLogin is a Codex home with a ChatGPT login (auth.json with an
// account id), which is what makes rate limits exist at all.
func codexHomeWithLogin(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	auth := `{"tokens":{"account_id":"acct-123"}}`
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(auth), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestCodexAppServer_NewerThanAStaleRolloutWins(t *testing.T) {
	fake := &fakeCodexAppServer{windows: liveCodexWindows(31, 8)}
	installCodexAppServer(t, fake)
	home := codexHomeWithLogin(t)
	now := time.Now()
	writeRollout(t, home, "old", "/repo", 25, now.Add(-58*time.Minute))

	got := CollectCodexLimitsIn(home, "codex", "Codex", now.UnixMilli())
	if got.Source != "codex app-server" || got.FetchedAtMs != now.UnixMilli() {
		t.Fatalf("source %q fetched %d", got.Source, got.FetchedAtMs)
	}
	if got.Primary == nil || got.Primary.UsedPercentage != 31 || *got.Primary.WindowMinutes != 300 || *got.Primary.ResetsAt != 1796179900 {
		t.Fatalf("primary %+v", got.Primary)
	}
	if got.Secondary == nil || got.Secondary.UsedPercentage != 8 || *got.Secondary.WindowMinutes != 10080 {
		t.Fatalf("secondary %+v", got.Secondary)
	}
	if got.Note != nil || got.StaleMinutes != nil || got.PlanType == nil || got.ProviderID != "codex" {
		t.Fatalf("a fresh app-server reading carries the rollout's stale marks: %+v", got)
	}
	if len(fake.homes) != 1 || fake.homes[0] != home {
		t.Fatalf("asked homes %v", fake.homes)
	}
}

func TestCodexAppServer_ARecentRolloutIsNotSecondGuessed(t *testing.T) {
	fake := &fakeCodexAppServer{windows: liveCodexWindows(31, 8)}
	installCodexAppServer(t, fake)
	home := codexHomeWithLogin(t)
	now := time.Now()
	writeRollout(t, home, "fresh", "/repo", 25, now.Add(-30*time.Second))

	got := CollectCodexLimitsIn(home, "codex", "Codex", now.UnixMilli())
	if got.Source != "codex rollout" || fake.calls != 0 {
		t.Fatalf("source %q after %d app-server calls", got.Source, fake.calls)
	}
}

func TestCodexAppServer_ReadingIsReusedWithinItsTTL(t *testing.T) {
	fake := &fakeCodexAppServer{windows: liveCodexWindows(31, 8)}
	installCodexAppServer(t, fake)
	home := codexHomeWithLogin(t)
	now := time.Now()
	writeRollout(t, home, "old", "/repo", 25, now.Add(-time.Hour))

	first := CollectCodexLimitsIn(home, "codex", "Codex", now.UnixMilli())
	again := CollectCodexLimitsIn(home, "codex", "Codex", now.Add(90*time.Second).UnixMilli())
	if fake.calls != 1 || again.Source != "codex app-server" || again.FetchedAtMs != first.FetchedAtMs {
		t.Fatalf("calls %d, second %q at %d", fake.calls, again.Source, again.FetchedAtMs)
	}
	later := CollectCodexLimitsIn(home, "codex", "Codex", now.Add(3*time.Minute).UnixMilli())
	if fake.calls != 2 || later.FetchedAtMs != now.Add(3*time.Minute).UnixMilli() {
		t.Fatalf("after the TTL: calls %d, fetched %d", fake.calls, later.FetchedAtMs)
	}
}

// Shared by "app server unavailable" cases: every way of not getting a
// reading leaves the rollout reading exactly as it was without this source.
func assertRolloutReadingUnchanged(t *testing.T, home string, now time.Time) {
	t.Helper()
	got := CollectCodexLimitsIn(home, "codex", "Codex", now.UnixMilli())
	t.Setenv(codexAppServerDisableEnv, "1")
	want := CollectCodexLimitsIn(home, "codex", "Codex", now.UnixMilli())
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reading changed:\n got %+v\nwant %+v", got, want)
	}
	if got.Source != "codex rollout" || got.StaleMinutes == nil || *got.StaleMinutes != 58 {
		t.Fatalf("not the stale rollout reading: %+v", got)
	}
}

func TestCodexAppServer_UnavailableKeepsTheRolloutReading(t *testing.T) {
	cases := map[string]*fakeCodexAppServer{
		"no codex binary": {err: errors.New(`exec: "codex": executable file not found in $PATH`)},
		"no reply":        {err: codex.ErrNoRateLimits},
		"timed out":       {err: context.DeadlineExceeded},
	}
	for name, fake := range cases {
		t.Run(name, func(t *testing.T) {
			installCodexAppServer(t, fake)
			home := codexHomeWithLogin(t)
			now := time.Now()
			writeRollout(t, home, "old", "/repo", 25, now.Add(-58*time.Minute))
			assertRolloutReadingUnchanged(t, home, now)
		})
	}
}

func TestCodexAppServer_AFailureIsNotRetriedOnEveryCollect(t *testing.T) {
	fake := &fakeCodexAppServer{err: codex.ErrNoRateLimits}
	installCodexAppServer(t, fake)
	home := codexHomeWithLogin(t)
	now := time.Now()
	writeRollout(t, home, "old", "/repo", 25, now.Add(-time.Hour))
	for i := 0; i < 3; i++ {
		CollectCodexLimitsIn(home, "codex", "Codex", now.Add(time.Duration(i)*time.Minute).UnixMilli())
	}
	if fake.calls != 1 {
		t.Fatalf("calls %d", fake.calls)
	}
}

func TestCodexAppServer_NotAskedWithoutAChatGPTLogin(t *testing.T) {
	fake := &fakeCodexAppServer{windows: liveCodexWindows(31, 8)}
	installCodexAppServer(t, fake)
	home := t.TempDir() // no auth.json
	now := time.Now()
	writeRollout(t, home, "old", "/repo", 25, now.Add(-time.Hour))
	if got := CollectCodexLimitsIn(home, "codex", "Codex", now.UnixMilli()); got.Source != "codex rollout" || fake.calls != 0 {
		t.Fatalf("source %q after %d calls", got.Source, fake.calls)
	}
}

// The source does not depend on the Claude Code codex plugin: with no plugin
// installed (no ~/.claude/plugins) it still reads the account, which is what
// any app-server client spends from.
func TestCodexAppServer_WorksWithoutTheCodexPluginInstalled(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	fake := &fakeCodexAppServer{windows: liveCodexWindows(40, 9)}
	installCodexAppServer(t, fake)
	home := codexHomeWithLogin(t)
	now := time.Now()
	writeRollout(t, home, "old", "/repo", 25, now.Add(-time.Hour))
	if got := CollectCodexLimitsIn(home, "codex", "Codex", now.UnixMilli()); got.Source != "codex app-server" || got.Primary.UsedPercentage != 40 {
		t.Fatalf("got %+v", got)
	}
}

func TestCodexAppServer_FillsAHomeWithNoRollouts(t *testing.T) {
	installCodexAppServer(t, &fakeCodexAppServer{windows: liveCodexWindows(12, 3)})
	home := codexHomeWithLogin(t)
	got := CollectCodexLimitsIn(home, "codex-work", "Codex work", time.Now().UnixMilli())
	if got.Source != "codex app-server" || got.NoReadingYet || got.ProviderID != "codex-work" || got.Label != "Codex work" {
		t.Fatalf("got %+v", got)
	}
}

func TestCodexAppServer_TheLastGoodReadingAgesAfterAFailure(t *testing.T) {
	installCodexAppServer(t, &fakeCodexAppServer{windows: liveCodexWindows(31, 8)})
	home := codexHomeWithLogin(t)
	now := time.Now()
	writeRollout(t, home, "old", "/repo", 25, now.Add(-3*time.Hour))
	CollectCodexLimitsIn(home, "codex", "Codex", now.UnixMilli())
	// Forty minutes on, the app server has become unreachable. The earlier
	// reading is still newer than the rollout, so it is shown at its own
	// time, stale like a rollout of that age, never as current.
	readCodexAppServerRateLimits = func(string) (*codex.RateLimits, error) { return nil, codex.ErrNoRateLimits }
	got := CollectCodexLimitsIn(home, "codex", "Codex", now.Add(40*time.Minute).UnixMilli())
	if got.Source != "codex app-server" || got.FetchedAtMs != now.UnixMilli() || got.StaleMinutes == nil || *got.StaleMinutes != 40 {
		t.Fatalf("got %+v", got)
	}
	if got.Note == nil || *got.Note != "stale ~40m ago" || got.Primary.UsedPercentage != 31 {
		t.Fatalf("got %+v", got)
	}
}

func TestCodexAppServer_ReadingForAnotherAccountIsRefused(t *testing.T) {
	other := liveCodexWindows(99, 99)
	other.AccountID = "acct-other"
	installCodexAppServer(t, &fakeCodexAppServer{windows: other})
	home := codexHomeWithLogin(t)
	now := time.Now()
	writeRollout(t, home, "old", "/repo", 25, now.Add(-58*time.Minute))
	assertRolloutReadingUnchanged(t, home, now)
	if entry, _ := codexAppServerCache(home).read(); entry.Outcome != quotaOutcomeFailed || entry.Limits != nil {
		t.Fatalf("cached %+v", entry)
	}
	same := liveCodexWindows(31, 8)
	same.AccountID = "acct-123"
	installCodexAppServer(t, &fakeCodexAppServer{windows: same})
	if got := CollectCodexLimitsIn(home, "codex", "Codex", now.UnixMilli()); got.Source != "codex app-server" {
		t.Fatalf("the matching account is refused: %+v", got)
	}
}

func TestCodexAppServer_CacheFileHoldsNoAccountID(t *testing.T) {
	installCodexAppServer(t, &fakeCodexAppServer{windows: liveCodexWindows(31, 8)})
	home := codexHomeWithLogin(t)
	CollectCodexLimitsIn(home, "codex", "Codex", time.Now().UnixMilli())
	raw, err := os.ReadFile(codexAppServerCachePath(home))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "acct-123") {
		t.Fatalf("cache leaks the account id: %s", raw)
	}
}

// A failed ask in one process must not overwrite the newer reading another
// process recorded while it waited.
func TestCodexAppServer_AFailureKeepsANewerSuccess(t *testing.T) {
	installCodexAppServer(t, &fakeCodexAppServer{windows: liveCodexWindows(31, 8)})
	home := codexHomeWithLogin(t)
	now := time.Now().UnixMilli()
	cache := codexAppServerCache(home)
	key := hashCodexAccount("acct-123")
	readCodexAppServerRateLimits = func(string) (*codex.RateLimits, error) {
		// Meanwhile another process succeeds.
		fetchedNow := ProviderLimits{Source: codexAppServerSource, Primary: &LimitWindow{UsedPercentage: 50}, FetchedAtMs: now + 1}
		cache.save(quotaCacheEntry{FetchedAtMs: now + 1, AccountID: key, Outcome: quotaOutcomeFetched, Limits: &fetchedNow})
		return nil, codex.ErrNoRateLimits
	}
	fetchCodexAppServerReading(cache, home, "acct-123", now)
	if entry, _ := cache.read(); entry.Outcome != quotaOutcomeFetched || entry.FetchedAtMs != now+1 {
		t.Fatalf("entry %+v", entry)
	}
}
