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

func TestClaudeModelWindows_GroupsAreUniquePerAccount(t *testing.T) {
	type name struct{ id, group string }
	cases := []struct {
		label  string
		models []string
		want   []name
	}{
		// Both models that would share "fab" get their whole name, not just
		// the second, so neither reads as the other's short form.
		{"shared prefix", []string{"Fable", "Fable Mini"}, []name{{"fable-weekly", "fable"}, {"fable-mini-weekly", "fable-mini"}}},
		// The reported case: "Fab"'s whole slug is "fab", Fable's short tag.
		{"short name equals a short tag", []string{"Fable", "Fab"}, []name{{"fable-weekly", "fable"}, {"fab-weekly", "fab"}}},
		{"order does not matter", []string{"Fab", "Fable"}, []name{{"fab-weekly", "fab"}, {"fable-weekly", "fable"}}},
		// Unrelated models keep their short tags.
		{"three-way with a bystander", []string{"Fable", "Opus", "Fable Mini", "Fab"},
			[]name{{"fable-weekly", "fable"}, {"opus-weekly", "opu"}, {"fable-mini-weekly", "fable-mini"}, {"fab-weekly", "fab"}}},
		// Names whose slugs match are numbered.
		{"same slug", []string{"Fable 2", "Fable-2"}, []name{{"fable-2-weekly", "fable-2"}, {"fable-2-weekly-2", "fable-2-2"}}},
	}
	for _, c := range cases {
		var limits []map[string]any
		for _, m := range c.models {
			limits = append(limits, scopedLimit(m, 10, "2026-12-04T09:59:59Z"))
		}
		got := ClaudeModelWindowsFromJSON(claudeJSONWithLimits(t, nil, limits...), modelTestNowMs)
		var names []name
		groups := map[string]bool{}
		for _, w := range got {
			names = append(names, name{w.ID, w.Group})
			groups[w.Group] = true
		}
		if !reflect.DeepEqual(names, c.want) || len(groups) != len(c.models) {
			t.Errorf("%s: %+v", c.label, names)
		}
	}
}

// An expired model's short tag frees up: only models still in their week
// compete for it.
func TestClaudeModelWindows_AnExpiredModelDoesNotForceLongNames(t *testing.T) {
	raw := claudeJSONWithLimits(t, nil,
		scopedLimit("Fab", 100, "2026-12-01T09:59:59Z"),
		scopedLimit("Fable", 10, "2026-12-04T09:59:59Z"))
	got := ClaudeModelWindowsFromJSON(raw, modelTestNowMs)
	if len(got) != 1 || got[0].Group != "fab" || got[0].ID != "fable-weekly" {
		t.Fatalf("windows = %+v", got)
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

// claudeJSONBody is a ~/.claude.json body with the given utilization object.
func claudeJSONBody(t *testing.T, fetchedAtMs *int64, utilization map[string]any) string {
	t.Helper()
	cache := map[string]any{"utilization": utilization}
	if fetchedAtMs != nil {
		cache["fetchedAtMs"] = *fetchedAtMs
	}
	raw, err := json.Marshal(map[string]any{"cachedUsageUtilization": cache})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func collectClaudeWith(t *testing.T, claudeJSON string, statusLine bool) ProviderLimits {
	t.Helper()
	dir := t.TempDir()
	cachePath := filepath.Join(dir, "cache.json")
	jsonPath := filepath.Join(dir, "claude.json")
	if statusLine {
		writeStatusLineCache(t, cachePath, modelTestNowMs)
	}
	if err := os.WriteFile(jsonPath, []byte(claudeJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	return CollectClaudeLimits(modelTestNowMs, CollectClaudeLimitsOptions{StatusLineCachePath: cachePath, ClaudeJSONPath: jsonPath})
}

func TestCollectClaudeLimits_ModelWindowStandsOnItsOwnEntry(t *testing.T) {
	fable := scopedLimit("Fable", 93, "2026-12-04T09:59:59Z")
	expiredFiveHour := map[string]any{"utilization": 80, "resets_at": "2026-12-01T02:59:59Z"}
	cases := []struct {
		label       string
		utilization map[string]any
		statusLine  bool
		wantSource  string
	}{
		// The reported case: the statusLine supplies 5h/7d while
		// ~/.claude.json's own five_hour has expired.
		{"statusLine 5h/7d, claude.json five_hour expired",
			map[string]any{"five_hour": expiredFiveHour, "limits": []any{fable}}, true, "claude statusLine cache"},
		{"statusLine 5h/7d, claude.json without account-wide windows",
			map[string]any{"limits": []any{fable}}, true, "claude statusLine cache"},
		{"claude.json account-wide windows unusable, no statusLine",
			map[string]any{"five_hour": map[string]any{"utilization": nil}, "seven_day": nil, "limits": []any{fable}}, false, "claude.json cachedUsageUtilization"},
		{"only the model entry anywhere",
			map[string]any{"limits": []any{fable}}, false, "claude.json cachedUsageUtilization"},
	}
	for _, c := range cases {
		got := collectClaudeWith(t, claudeJSONBody(t, minutesBefore(modelTestNowMs, 10), c.utilization), c.statusLine)
		if got.Source != c.wantSource || len(got.Extra) != 1 || got.Extra[0].ID != "fable-weekly" || got.Extra[0].UsedPercentage != 93 {
			t.Errorf("%s: source %q extra %+v", c.label, got.Source, got.Extra)
			continue
		}
		if got.Extra[0].Label != "Fable weekly, cached 10m ago" || got.NoReadingYet || got.Status() != StatusOK {
			t.Errorf("%s: %+v status %s", c.label, got, got.Status())
		}
	}
}

func TestCollectClaudeLimits_ModelOnlyEntryAgesFromTheCache(t *testing.T) {
	body := claudeJSONBody(t, minutesBefore(modelTestNowMs, 300), map[string]any{"limits": []any{scopedLimit("Fable", 93, "2026-12-04T09:59:59Z")}})
	got := collectClaudeWith(t, body, false)
	if got.FetchedAtMs != *minutesBefore(modelTestNowMs, 300) || got.StaleMinutes == nil || *got.StaleMinutes != 300 {
		t.Fatalf("got %+v", got)
	}
	if got.Account != "" {
		t.Fatalf("an unproven claude.json reading carries a join key: %q", got.Account)
	}
	// No timestamp of its own: dated now, and the window says "cached".
	got = collectClaudeWith(t, claudeJSONBody(t, nil, map[string]any{"limits": []any{scopedLimit("Fable", 93, "2026-12-04T09:59:59Z")}}), false)
	if got.FetchedAtMs != modelTestNowMs || got.StaleMinutes != nil || got.Extra[0].Label != "Fable weekly, cached" {
		t.Fatalf("got %+v", got)
	}
}

func TestCollectClaudeLimits_AnExpiredModelEntryAloneIsNoReading(t *testing.T) {
	body := claudeJSONBody(t, nil, map[string]any{"limits": []any{scopedLimit("Fable", 93, "2026-12-01T09:59:59Z")}})
	if got := collectClaudeWith(t, body, false); !got.NoReadingYet || got.Extra != nil {
		t.Fatalf("got %+v", got)
	}
}
