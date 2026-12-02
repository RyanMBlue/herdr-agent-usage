/**
 * Tests for Antigravity limit collection.
 */
package limits

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/antigravity"
)

func TestCollectAntigravityLimits_NoSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	got := CollectAntigravityLimits(1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if got.ProviderID != "agy" || got.Source != "none" {
		t.Fatalf("got %+v", got)
	}
	if got.Note == nil {
		t.Fatal("expected a note explaining the missing observation")
	}
	if got.Primary != nil || got.Secondary != nil {
		t.Fatalf("got %+v, want no windows", got)
	}
}

func TestCollectAntigravityLimits_ReadsFreshestSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID: "a",
		PlanTier:  "Antigravity Starter Quota",
		Quota: map[string]antigravity.QuotaWindow{
			"gemini-weekly": {RemainingFraction: 0.75, ResetTime: "2026-09-22T10:06:55Z"},
			"3p-weekly":     {RemainingFraction: 1, ResetTime: "2026-09-22T10:11:18Z"},
		},
		UpdatedAtMs: 1000,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	got := CollectAntigravityLimits(1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if got.ProviderID != "agy" || got.Label != "Antigravity" {
		t.Fatalf("got %+v", got)
	}
	if got.PlanType == nil || *got.PlanType != "Antigravity Starter Quota" {
		t.Fatalf("PlanType = %v", got.PlanType)
	}
	if got.Primary == nil || got.Primary.UsedPercentage != 25 {
		t.Fatalf("Primary (gemini-weekly) = %+v", got.Primary)
	}
	if got.Secondary == nil || got.Secondary.UsedPercentage != 0 {
		t.Fatalf("Secondary (3p-weekly) = %+v", got.Secondary)
	}
	wantReset := int64(1790071615) // 2026-09-22T10:06:55Z
	if got.Primary.ResetsAt == nil || *got.Primary.ResetsAt != wantReset {
		t.Fatalf("Primary.ResetsAt = %v, want %d", got.Primary.ResetsAt, wantReset)
	}
}

// Quota is billed per Google account, not per conversation: the freshest
// observation from any session speaks for the whole account, and an older
// session's snapshot must not shadow it.
func TestCollectAntigravityLimits_PicksNewestAcrossSessions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID:   "old",
		Quota:       map[string]antigravity.QuotaWindow{"gemini-weekly": {RemainingFraction: 0.1, ResetTime: "2026-09-22T10:06:55Z"}},
		UpdatedAtMs: 1,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID:   "new",
		Quota:       map[string]antigravity.QuotaWindow{"gemini-weekly": {RemainingFraction: 0.9, ResetTime: "2026-09-22T10:06:55Z"}},
		UpdatedAtMs: 2000,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got := CollectAntigravityLimits(2000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if got.Primary == nil {
		t.Fatal("got nil Primary")
	}
	if diff := got.Primary.UsedPercentage - 10; diff < -1e-9 || diff > 1e-9 {
		t.Fatalf("got %+v, want the newer session's 10%% used", got.Primary)
	}
}

func TestCollectAntigravityLimits_StaleSnapshotYieldsNone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID:   "old",
		Quota:       map[string]antigravity.QuotaWindow{"gemini-weekly": {RemainingFraction: 0.5, ResetTime: "2026-09-22T10:06:55Z"}},
		UpdatedAtMs: 0,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got := CollectAntigravityLimits(antigravity.SnapshotFreshnessMs+1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if got.Source != "none" || got.Primary != nil {
		t.Fatalf("got %+v, want no usable observation", got)
	}
}

// A missing gemini-weekly bucket (a plan without a native quota, for
// example) must not synthesize a fake window.
func TestCollectAntigravityLimits_MissingBucketLeavesWindowNil(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID:   "a",
		Quota:       map[string]antigravity.QuotaWindow{"3p-weekly": {RemainingFraction: 1, ResetTime: "2026-09-22T10:11:18Z"}},
		UpdatedAtMs: 1000,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got := CollectAntigravityLimits(1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if got.Primary != nil {
		t.Fatalf("Primary = %+v, want nil when gemini-weekly is absent", got.Primary)
	}
	if got.Secondary == nil {
		t.Fatal("Secondary = nil, want the present 3p-weekly bucket")
	}
}

// writeAntigravityQuota seeds one fresh snapshot carrying quota.
func writeAntigravityQuota(t *testing.T, quota map[string]antigravity.QuotaWindow) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "sessions")
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{SessionID: "a", Quota: quota, UpdatedAtMs: 1000}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return dir
}

// agyReportJSON collects dir and renders the provider's v1 entry as JSON.
func agyReportJSON(t *testing.T, dir string) (ProviderLimits, map[string]any) {
	t.Helper()
	pl := CollectAntigravityLimits(1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	report := BuildCollectReport(CollectReportInput{Providers: []ProviderLimits{pl}, Filter: CollectFilterAll, NowMs: 1000})
	raw, err := json.Marshal(report.Providers[0])
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return pl, doc
}

type windowSummary struct {
	Slot, Tag, ID, Group, Label string
	Minutes                     int
	ResetsAt                    int64
	Remaining                   int
}

func summarizeWindows(t *testing.T, v any) []windowSummary {
	t.Helper()
	list, _ := v.([]any)
	out := make([]windowSummary, 0, len(list))
	for _, item := range list {
		w := item.(map[string]any)
		s := windowSummary{Slot: w["slot"].(string), Tag: w["tag"].(string), Remaining: int(w["remainingPercent"].(float64))}
		s.ID, _ = w["id"].(string)
		s.Group, _ = w["group"].(string)
		s.Label, _ = w["label"].(string)
		if m, ok := w["windowMinutes"].(float64); ok {
			s.Minutes = int(m)
		}
		if r, ok := w["resetsAt"].(float64); ok {
			s.ResetsAt = int64(r)
		}
		out = append(out, s)
	}
	return out
}

// All four buckets reach the report: the weekly ones keep their slots, the
// 5-hour ones follow as extra windows, each with its own length and reset.
func TestCollectAntigravityLimits_AllFourBuckets(t *testing.T) {
	dir := writeAntigravityQuota(t, map[string]antigravity.QuotaWindow{
		"gemini-5h":     {RemainingFraction: 0.96, ResetTime: "2026-12-02T07:10:13Z"},
		"gemini-weekly": {RemainingFraction: 0.73, ResetTime: "2026-12-08T21:10:13Z"},
		"3p-5h":         {RemainingFraction: 0.5, ResetTime: "2026-12-02T08:00:00Z"},
		"3p-weekly":     {RemainingFraction: 0.9, ResetTime: "2026-12-09T00:00:00Z"},
	})
	pl, doc := agyReportJSON(t, dir)
	if pl.Status() != StatusOK {
		t.Fatalf("Status = %v", pl.Status())
	}
	wantWindows := []windowSummary{
		{Slot: "primary", Tag: "7d", ID: "gemini-weekly", Group: "gem", Label: "Gemini weekly", Minutes: 10080, ResetsAt: 1796764213, Remaining: 73},
		{Slot: "secondary", Tag: "7d", ID: "3p-weekly", Group: "3p", Label: "third-party weekly", Minutes: 10080, ResetsAt: 1796774400, Remaining: 90},
	}
	wantExtra := []windowSummary{
		{Slot: "extra", Tag: "5h", ID: "gemini-5h", Group: "gem", Label: "Gemini 5-hour", Minutes: 300, ResetsAt: 1796195413, Remaining: 96},
		{Slot: "extra", Tag: "5h", ID: "3p-5h", Group: "3p", Label: "third-party 5-hour", Minutes: 300, ResetsAt: 1796198400, Remaining: 50},
	}
	if got := summarizeWindows(t, doc["windows"]); !reflect.DeepEqual(got, wantWindows) {
		t.Errorf("windows = %+v\nwant %+v", got, wantWindows)
	}
	if got := summarizeWindows(t, doc["extraWindows"]); !reflect.DeepEqual(got, wantExtra) {
		t.Errorf("extraWindows = %+v\nwant %+v", got, wantExtra)
	}
}

// A payload with only the two weekly buckets (what Antigravity first sent)
// keeps its windows exactly as before and gains no extra windows.
func TestCollectAntigravityLimits_WeeklyOnlyPayloadUnchanged(t *testing.T) {
	dir := writeAntigravityQuota(t, map[string]antigravity.QuotaWindow{
		"gemini-weekly": {RemainingFraction: 0.75, ResetTime: "2026-09-22T10:06:55Z"},
		"3p-weekly":     {RemainingFraction: 1, ResetTime: "2026-09-22T10:11:18Z"},
	})
	pl, doc := agyReportJSON(t, dir)
	if pl.Extra != nil {
		t.Fatalf("Extra = %+v, want none", pl.Extra)
	}
	if _, ok := doc["extraWindows"]; ok {
		t.Fatalf("extraWindows present: %v", doc["extraWindows"])
	}
	windows := doc["windows"].([]any)
	if len(windows) != 2 {
		t.Fatalf("windows = %v", windows)
	}
	// The fields readers had before this change, unchanged.
	want := []map[string]any{
		{"slot": "primary", "tag": "7d", "windowMinutes": 10080.0, "usedPercentage": 25.0, "remainingPercent": 75.0, "resetsAt": 1790071615.0},
		{"slot": "secondary", "tag": "7d", "windowMinutes": 10080.0, "usedPercentage": 0.0, "remainingPercent": 100.0, "resetsAt": 1790071878.0},
	}
	for i, w := range windows {
		for k, v := range want[i] {
			if got := w.(map[string]any)[k]; got != v {
				t.Errorf("windows[%d].%s = %v, want %v", i, k, got, v)
			}
		}
	}
}

// A bucket id not seen before is shown, not dropped: as an extra window
// named after its id, with a duration when its period can be read.
func TestCollectAntigravityLimits_UnknownBucketIDs(t *testing.T) {
	dir := writeAntigravityQuota(t, map[string]antigravity.QuotaWindow{
		"gemini-weekly": {RemainingFraction: 0.5, ResetTime: "2026-12-08T21:10:13Z"},
		"flash-daily":   {RemainingFraction: 0.8, ResetTime: "2026-12-03T00:00:00Z"},
		"imagen-burst":  {RemainingFraction: 0.2, ResetTime: "not a time"},
	})
	pl, doc := agyReportJSON(t, dir)
	if len(pl.Extra) != 2 {
		t.Fatalf("Extra = %+v, want both unknown buckets", pl.Extra)
	}
	want := []windowSummary{
		{Slot: "extra", Tag: "24h", ID: "flash-daily", Group: "flash", Label: "flash daily", Minutes: 1440, ResetsAt: 1796256000, Remaining: 80},
		{Slot: "extra", Tag: "imagen-burst", ID: "imagen-burst", Group: "imagen-burst", Label: "imagen-burst", Remaining: 20},
	}
	if got := summarizeWindows(t, doc["extraWindows"]); !reflect.DeepEqual(got, want) {
		t.Errorf("extraWindows = %+v\nwant %+v", got, want)
	}
}

// Only 5-hour buckets still count as a reading.
func TestCollectAntigravityLimits_ExtraOnlyIsOK(t *testing.T) {
	dir := writeAntigravityQuota(t, map[string]antigravity.QuotaWindow{
		"gemini-5h": {RemainingFraction: 0.5, ResetTime: "2026-12-02T07:10:13Z"},
	})
	pl := CollectAntigravityLimits(1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if pl.Primary != nil || pl.Secondary != nil || len(pl.Extra) != 1 {
		t.Fatalf("got %+v", pl)
	}
	if pl.Status() != StatusOK {
		t.Fatalf("Status = %v, want ok", pl.Status())
	}
}

// An extra window whose reset has passed since it was read is cleared like
// a slot window, and keeps its name.
func TestExpireElapsedWindows_ClearsExtraWindowsKeepingNames(t *testing.T) {
	past := int64(500)
	future := int64(5000)
	in := ProviderLimits{FetchedAtMs: 100_000, Extra: []LimitWindow{
		{UsedPercentage: 40, ResetsAt: &past, WindowMinutes: intPtr(300), ID: "gemini-5h", Group: "gem", Label: "Gemini 5-hour"},
		{UsedPercentage: 30, ResetsAt: &future, ID: "3p-5h"},
	}}
	got := expireElapsedWindows(in, 1_000_000)
	want0 := LimitWindow{UsedPercentage: 0, WindowMinutes: intPtr(300), ID: "gemini-5h", Group: "gem", Label: "Gemini 5-hour"}
	if !reflect.DeepEqual(got.Extra[0], want0) {
		t.Errorf("Extra[0] = %+v, want %+v", got.Extra[0], want0)
	}
	if got.Extra[1].UsedPercentage != 30 {
		t.Errorf("Extra[1] = %+v, want unchanged", got.Extra[1])
	}
	if in.Extra[0].UsedPercentage != 40 {
		t.Error("expireElapsedWindows modified its input's Extra")
	}
}
