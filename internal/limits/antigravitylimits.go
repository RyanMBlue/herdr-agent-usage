/**
 * Antigravity CLI limit collection.
 *
 * Antigravity keeps no local limits file the way Claude's statusLine cache
 * does; its statusLine payload is the only local surface, exactly like this
 * provider's context resolution. The collector therefore reads the newest
 * fresh snapshot across every session under sessionsDir rather than one keyed
 * by pane or session: quota is billed per Google account, not per
 * conversation, so whichever pane last reported the account's usage speaks
 * for the whole account.
 */
package limits

import (
	"math"
	"sort"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/antigravity"
)

// CollectAntigravityLimitsOptions injects the sessions directory for tests.
type CollectAntigravityLimitsOptions struct {
	SessionsDir string
}

// The buckets that keep the Primary and Secondary slots. Antigravity first
// reported only these two weekly buckets, and readers that know nothing of
// Extra (older panel builds, notifications, the sidebar) keep seeing exactly
// them there. Every other bucket goes to Extra.
const (
	antigravityPrimaryBucket   = "gemini-weekly"
	antigravitySecondaryBucket = "3p-weekly"
)

// CollectAntigravityLimits builds a ProviderLimits from the freshest
// Antigravity statusLine snapshot across every known session.
//
// Antigravity meters two pools rather than one quota on several windows:
// its own Gemini models and third-party models (Claude, GPT, ...) routed
// through it, each on a 5-hour and a weekly window ("gemini-5h",
// "gemini-weekly", "3p-5h", "3p-weekly"). The weekly buckets keep Primary
// and Secondary (see antigravityPrimaryBucket); the rest, including ids not
// seen before, go to Extra, each window named by its bucket so a renderer
// can group it by pool.
func CollectAntigravityLimits(nowMs int64, opts CollectAntigravityLimitsOptions) ProviderLimits {
	const providerID = "agy"
	const label = "Antigravity"

	sessionsDir := opts.SessionsDir
	if sessionsDir == "" {
		stateDir := antigravity.StateDir()
		if stateDir == "" {
			note := "no home directory"
			return ProviderLimits{ProviderID: providerID, Label: label, Source: "none", FetchedAtMs: nowMs, Note: &note}
		}
		sessionsDir = antigravity.SessionsDir(stateDir)
	}

	snap, ok := antigravity.LatestFreshSnapshot(sessionsDir, nowMs)
	if !ok {
		note := "no statusLine observation yet — see docs/antigravity-contract.md"
		return ProviderLimits{ProviderID: providerID, Label: label, Source: "none", FetchedAtMs: nowMs, Note: &note, NoReadingYet: true}
	}

	pl := ProviderLimits{
		ProviderID:  providerID,
		Label:       label,
		Source:      "antigravity statusLine",
		FetchedAtMs: nowMs,
	}
	if snap.PlanTier != "" {
		plan := snap.PlanTier
		pl.PlanType = &plan
	}
	for _, id := range sortedBucketIDs(snap.Quota) {
		window := quotaLimitWindow(id, snap.Quota[id])
		switch id {
		case antigravityPrimaryBucket:
			pl.Primary = window
		case antigravitySecondaryBucket:
			pl.Secondary = window
		default:
			pl.Extra = append(pl.Extra, *window)
		}
	}
	return pl
}

// sortedBucketIDs orders bucket ids so Extra is stable between runs (a Go
// map has no order): by pool (known pools first), then shortest window
// first, then by id.
func sortedBucketIDs(quota map[string]antigravity.QuotaWindow) []string {
	ids := make([]string, 0, len(quota))
	for id := range quota {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := antigravity.ParseQuotaBucket(ids[i]), antigravity.ParseQuotaBucket(ids[j])
		if a.PoolOrder != b.PoolOrder {
			return a.PoolOrder < b.PoolOrder
		}
		if a.Pool != b.Pool {
			return a.Pool < b.Pool
		}
		am, bm := windowMinutesOrMax(a.WindowMinutes), windowMinutesOrMax(b.WindowMinutes)
		if am != bm {
			return am < bm
		}
		return a.ID < b.ID
	})
	return ids
}

func windowMinutesOrMax(m *int) int {
	if m == nil {
		return math.MaxInt
	}
	return *m
}

// quotaLimitWindow converts one statusLine quota bucket into a LimitWindow
// named after its bucket. ResetsAt is parsed from the bucket's own absolute
// reset_time rather than derived from a relative "seconds remaining" figure,
// which would only be accurate at the instant it was captured.
func quotaLimitWindow(id string, w antigravity.QuotaWindow) *LimitWindow {
	used := (1 - w.RemainingFraction) * 100
	if used < 0 {
		used = 0
	}
	if used > 100 {
		used = 100
	}
	bucket := antigravity.ParseQuotaBucket(id)
	window := LimitWindow{UsedPercentage: used, WindowMinutes: bucket.WindowMinutes, ID: id, Group: bucket.Pool, Label: bucket.Label}
	if t, err := time.Parse(time.RFC3339, w.ResetTime); err == nil {
		resetsAt := t.Unix()
		window.ResetsAt = &resetsAt
	}
	return &window
}
