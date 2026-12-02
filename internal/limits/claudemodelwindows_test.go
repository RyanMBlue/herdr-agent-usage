/**
 * Tests for Claude's per-model weekly windows read from ~/.claude.json.
 */
package limits

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// modelTestNowMs is 2026-12-02T00:00:00Z; the fixtures' resets fall after it
// unless a test says otherwise.
const modelTestNowMs = int64(1_796_169_600_000)

func scopedLimit(model string, percent float64, resetsAt string) map[string]any {
	return map[string]any{
		"kind": "weekly_scoped", "group": "weekly", "percent": percent, "resets_at": resetsAt,
		"scope": map[string]any{"model": map[string]any{"id": nil, "display_name": model}, "surface": nil},
	}
}

// claudeJSONWithLimits is a ~/.claude.json body whose cache was fetched at
// fetchedAtMs (omitted when nil) and lists limits after the two account-wide
// entries Claude Code always writes.
func claudeJSONWithLimits(t *testing.T, fetchedAtMs *int64, limits ...map[string]any) string {
	t.Helper()
	all := []map[string]any{
		{"kind": "session", "group": "session", "percent": 37, "resets_at": "2026-12-02T02:59:59Z", "scope": nil},
		{"kind": "weekly_all", "group": "weekly", "percent": 68, "resets_at": "2026-12-04T09:59:59Z", "scope": nil},
	}
	all = append(all, limits...)
	cache := map[string]any{
		"utilization": map[string]any{
			"five_hour": map[string]any{"utilization": 37, "resets_at": "2026-12-02T02:59:59Z"},
			"seven_day": map[string]any{"utilization": 68, "resets_at": "2026-12-04T09:59:59Z"},
			"limits":    all,
		},
	}
	if fetchedAtMs != nil {
		cache["fetchedAtMs"] = *fetchedAtMs
	}
	raw, err := json.Marshal(map[string]any{"cachedUsageUtilization": cache})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func minutesBefore(nowMs int64, minutes int64) *int64 {
	v := nowMs - minutes*60_000
	return &v
}

func TestClaudeModelWindows_WeeklyScopedBecomesAnExtraWindow(t *testing.T) {
	raw := claudeJSONWithLimits(t, minutesBefore(modelTestNowMs, 5),
		scopedLimit("Fable", 93, "2026-12-04T09:59:59.677551+00:00"))
	got := ClaudeModelWindowsFromJSON(raw, modelTestNowMs)
	if len(got) != 1 {
		t.Fatalf("windows = %+v", got)
	}
	w := got[0]
	if w.UsedPercentage != 93 || w.WindowMinutes == nil || *w.WindowMinutes != 10080 {
		t.Fatalf("reading = %+v", w)
	}
	if w.ResetsAt == nil || *w.ResetsAt != 1796378399 {
		t.Fatalf("resetsAt = %v", w.ResetsAt)
	}
	if w.ID != "fable-weekly" || w.Group != "fab" || w.Label != "Fable weekly, cached 5m ago" {
		t.Fatalf("name = %q %q %q", w.ID, w.Group, w.Label)
	}
}

func TestClaudeModelWindows_NoneWithoutWeeklyScoped(t *testing.T) {
	cases := map[string]string{
		"account-wide limits only": claudeJSONWithLimits(t, minutesBefore(modelTestNowMs, 5)),
		"no limits list":           `{"cachedUsageUtilization":{"utilization":{"five_hour":{"utilization":1}}}}`,
		"no cache":                 `{}`,
		"not json":                 `{`,
		"scoped to a surface, not a model": claudeJSONWithLimits(t, nil, map[string]any{
			"kind": "weekly_scoped", "percent": 40, "resets_at": "2026-12-04T09:59:59Z",
			"scope": map[string]any{"model": nil, "surface": map[string]any{"display_name": "Cowork"}},
		}),
	}
	for name, raw := range cases {
		if got := ClaudeModelWindowsFromJSON(raw, modelTestNowMs); got != nil {
			t.Errorf("%s: windows = %+v", name, got)
		}
	}
}

func TestClaudeModelWindows_OnePerModelNamedGenerically(t *testing.T) {
	raw := claudeJSONWithLimits(t, minutesBefore(modelTestNowMs, 1),
		scopedLimit("Fable", 100, "2026-12-04T09:59:59Z"),
		scopedLimit("Opus 5.5", 20, "2026-12-05T09:59:59Z"),
		scopedLimit("Opal", 7, "2026-12-05T09:59:59Z"))
	got := ClaudeModelWindowsFromJSON(raw, modelTestNowMs)
	type name struct{ id, group, label string }
	var names []name
	for _, w := range got {
		names = append(names, name{w.ID, w.Group, w.Label})
	}
	want := []name{
		{"fable-weekly", "fab", "Fable weekly, cached 1m ago"},
		{"opus-5-5-weekly", "opu", "Opus 5.5 weekly, cached 1m ago"},
		// "opa" is free, so Opal gets it.
		{"opal-weekly", "opa", "Opal weekly, cached 1m ago"},
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %+v", names)
	}
}

func TestClaudeModelWindows_SharedPrefixKeepsPoolsApart(t *testing.T) {
	raw := claudeJSONWithLimits(t, nil,
		scopedLimit("Fable", 10, "2026-12-04T09:59:59Z"),
		scopedLimit("Fable Mini", 20, "2026-12-04T09:59:59Z"))
	got := ClaudeModelWindowsFromJSON(raw, modelTestNowMs)
	if len(got) != 2 || got[0].Group != "fab" || got[1].Group != "fable-mini" {
		t.Fatalf("groups = %+v", got)
	}
}

func TestClaudeModelWindows_DropsAWindowWhoseResetHasPassed(t *testing.T) {
	raw := claudeJSONWithLimits(t, minutesBefore(modelTestNowMs, 5),
		scopedLimit("Fable", 100, "2026-12-01T09:59:59Z"),
		scopedLimit("Opus", 30, "2026-12-08T09:59:59Z"))
	got := ClaudeModelWindowsFromJSON(raw, modelTestNowMs)
	if len(got) != 1 || got[0].ID != "opus-weekly" {
		t.Fatalf("windows = %+v", got)
	}
}

func TestClaudeModelWindows_LabelSaysHowOldTheCacheIs(t *testing.T) {
	cases := []struct {
		name      string
		fetchedAt *int64
		want      string
	}{
		{"fresh", minutesBefore(modelTestNowMs, 0), "Fable weekly, cached just now"},
		{"at the stale bound", minutesBefore(modelTestNowMs, 120), "Fable weekly, cached 120m ago"},
		{"past the stale bound", minutesBefore(modelTestNowMs, 150), "Fable weekly, stale ~150m ago"},
		{"days old", minutesBefore(modelTestNowMs, 2*24*60), "Fable weekly, stale ~2880m ago"},
		// No timestamp of its own: never shown as fresh.
		{"no fetchedAtMs", nil, "Fable weekly, cached"},
	}
	for _, c := range cases {
		raw := claudeJSONWithLimits(t, c.fetchedAt, scopedLimit("Fable", 93, "2026-12-04T09:59:59Z"))
		got := ClaudeModelWindowsFromJSON(raw, modelTestNowMs)
		if len(got) != 1 || got[0].Label != c.want {
			t.Errorf("%s: windows = %+v", c.name, got)
		}
	}
}

// writeStatusLineCache writes a fresh statusLine cache for nowMs.
func writeStatusLineCache(t *testing.T, path string, nowMs int64) {
	t.Helper()
	err := WriteClaudeLimitsCache(RateLimitsInput{
		FiveHour: &struct {
			UsedPercentage float64
			ResetsAt       int64
		}{11, 1796180000},
		SevenDay: &struct {
			UsedPercentage float64
			ResetsAt       int64
		}{22, 1796378399},
	}, nowMs, path)
	if err != nil {
		t.Fatal(err)
	}
}

func TestCollectClaudeLimits_ModelWindowsComeFromClaudeJSONBesideTheStatusLine(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, "cache.json")
	jsonPath := filepath.Join(dir, "claude.json")
	// The statusLine cache is newer, so it supplies the 5-hour and weekly
	// windows; the per-model window still comes from the older claude.json.
	writeStatusLineCache(t, cachePath, modelTestNowMs)
	raw := claudeJSONWithLimits(t, minutesBefore(modelTestNowMs, 40), scopedLimit("Fable", 93, "2026-12-04T09:59:59Z"))
	if err := os.WriteFile(jsonPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got := CollectClaudeLimits(modelTestNowMs, CollectClaudeLimitsOptions{StatusLineCachePath: cachePath, ClaudeJSONPath: jsonPath})
	if got.Source != "claude statusLine cache" || got.Primary.UsedPercentage != 11 || got.Secondary.UsedPercentage != 22 {
		t.Fatalf("slots = %s %+v %+v", got.Source, got.Primary, got.Secondary)
	}
	if got.Note != nil || got.StaleMinutes != nil {
		t.Fatalf("a fresh statusLine reading is not stale: %v %v", got.Note, got.StaleMinutes)
	}
	if len(got.Extra) != 1 || got.Extra[0].ID != "fable-weekly" || got.Extra[0].Label != "Fable weekly, cached 40m ago" {
		t.Fatalf("extra = %+v", got.Extra)
	}
}

func TestCollectClaudeLimits_StaleClaudeJSONStillLabelsItsModelWindowStale(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, "cache.json")
	jsonPath := filepath.Join(dir, "claude.json")
	writeStatusLineCache(t, cachePath, modelTestNowMs)
	raw := claudeJSONWithLimits(t, minutesBefore(modelTestNowMs, 300), scopedLimit("Fable", 93, "2026-12-04T09:59:59Z"))
	if err := os.WriteFile(jsonPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got := CollectClaudeLimits(modelTestNowMs, CollectClaudeLimitsOptions{StatusLineCachePath: cachePath, ClaudeJSONPath: jsonPath})
	if len(got.Extra) != 1 || got.Extra[0].Label != "Fable weekly, stale ~300m ago" {
		t.Fatalf("extra = %+v", got.Extra)
	}
}

// Without a weekly_scoped entry nothing about the reading or its report
// changes: no Extra, and the v1 JSON is byte-identical to the same file with
// the limits list removed altogether.
func TestCollectClaudeLimits_WithoutWeeklyScopedTheReportIsUnchanged(t *testing.T) {
	collect := func(body string) []byte {
		dir := t.TempDir()
		jsonPath := filepath.Join(dir, "claude.json")
		if err := os.WriteFile(jsonPath, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		pl := CollectClaudeLimits(modelTestNowMs, CollectClaudeLimitsOptions{
			StatusLineCachePath: filepath.Join(dir, "missing-cache.json"), ClaudeJSONPath: jsonPath,
		})
		if pl.Extra != nil {
			t.Fatalf("extra = %+v", pl.Extra)
		}
		out, err := json.Marshal(BuildCollectReport(CollectReportInput{Providers: []ProviderLimits{pl}, NowMs: modelTestNowMs}))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	withLimits := collect(claudeJSONWithLimits(t, minutesBefore(modelTestNowMs, 5)))
	var stripped map[string]any
	_ = json.Unmarshal([]byte(claudeJSONWithLimits(t, minutesBefore(modelTestNowMs, 5))), &stripped)
	delete(stripped["cachedUsageUtilization"].(map[string]any)["utilization"].(map[string]any), "limits")
	body, _ := json.Marshal(stripped)
	if without := collect(string(body)); string(withLimits) != string(without) {
		t.Fatalf("report changed:\n%s\n%s", withLimits, without)
	}
	if containsStr(string(withLimits), "extraWindows") {
		t.Fatalf("report has extraWindows: %s", withLimits)
	}
}
