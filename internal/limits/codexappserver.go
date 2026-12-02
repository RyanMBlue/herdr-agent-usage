/**
 * Codex's live rate-limit reading from the Codex app server, beside the
 * rollout reading (codexlimits.go).
 *
 * Work driven through the app server on ephemeral threads (the Claude Code
 * codex plugin's reviews, for one) spends quota without writing a rollout, so
 * the rollout reading goes stale while the account is busy. The app-server
 * exchange itself lives in the Codex adapter (providers/codex); this file
 * decides when to ask and keeps the answer.
 *
 * The read is on demand and bounded: skipped while the newest rollout is
 * recent, made at most once per Codex home per success TTL (longer after a
 * failure), shared between processes through a small cache file, and given
 * a short timeout.
 */
package limits

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/planlabels"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
)

const (
	codexAppServerSource = "codex app-server"
	// A reading is reused for two minutes, and a rollout newer than that is
	// already as fresh as a request would be, so no request is made.
	codexAppServerSuccessTTLMs = 120_000
	// After a failure (no binary, no reply, no usable window) wait longer, so
	// a missing app server is not re-spawned on every pane event.
	codexAppServerFailureTTLMs = 600_000
	codexAppServerTimeout      = 5 * time.Second
	// codexAppServerDisableEnv turns the source off ("1").
	codexAppServerDisableEnv = "USAGEBAR_DISABLE_CODEX_APP_SERVER"
)

// readCodexAppServerRateLimits asks one Codex home's app server. Tests
// replace it.
var readCodexAppServerRateLimits = func(home string) (*codex.RateLimits, error) {
	return codex.ReadRateLimits(home, codexAppServerTimeout)
}

// codexAppServerReading returns the app server's reading for home when it is
// newer than a rollout observed at rolloutObservedMs (0: none), or nil. Every
// failure is silent here: the caller keeps the reading it already has.
func codexAppServerReading(home, providerID, label string, rolloutObservedMs, nowMs int64) *ProviderLimits {
	if os.Getenv(codexAppServerDisableEnv) == "1" {
		return nil
	}
	if rolloutObservedMs > 0 && nowMs-rolloutObservedMs < codexAppServerSuccessTTLMs {
		return nil
	}
	// Rate limits belong to a ChatGPT login; without one there is nothing to
	// ask for and no reason to start the app server.
	accountID := codex.AccountIDIn(home)
	if accountID == "" {
		return nil
	}
	accountKey := hashCodexAccount(accountID)
	cache := codexAppServerCache(home)
	entry, _ := cache.read()
	reading, ok := cache.replay(entry, accountKey, nowMs)
	if !ok {
		reading = fetchCodexAppServerReading(cache, home, accountID, nowMs)
	}
	if !reading.HasWindows() {
		// A failed ask proves nothing new, but the last good reading for this
		// account still stands at its own time, and ages from there.
		if entry, _ := cache.read(); entry.Outcome == quotaOutcomeFailed {
			if last := preservedQuotaSnapshot(entry, accountKey); last != nil {
				reading = *last
			}
		}
	}
	if !reading.HasWindows() || reading.FetchedAtMs <= rolloutObservedMs {
		return nil
	}
	reading.ProviderID = providerID
	reading.Label = label
	reading.Note, reading.StaleMinutes = nil, nil
	// The same bound as a rollout: a reading is only as current as its ask.
	if age := minutesBetween(reading.FetchedAtMs, nowMs); age > codexStaleAfterMinutes {
		markStale(&reading, age)
	}
	return &reading
}

// fetchCodexAppServerReading makes one request and records its outcome. A
// failure is kept beside (not over) the last good reading, and never replaces
// a newer success another process recorded meanwhile.
func fetchCodexAppServerReading(cache quotaCache, home, accountID string, nowMs int64) ProviderLimits {
	accountKey := hashCodexAccount(accountID)
	limits, err := readCodexAppServerRateLimits(home)
	// A reading for another account than auth.json's (an inherited access
	// token) is not this profile's, and is never cached as if it were.
	if err == nil && limits != nil && limits.AccountID != "" && limits.AccountID != accountID {
		limits = nil
	}
	if err != nil || limits == nil {
		failure := ProviderLimits{Source: codexAppServerSource, FetchedAtMs: nowMs}
		current, _ := cache.read()
		if current.Outcome == quotaOutcomeFetched && current.AccountID == accountKey && current.FetchedAtMs >= nowMs {
			return failure
		}
		cache.save(quotaCacheEntry{
			FetchedAtMs: nowMs, AccountID: accountKey, Outcome: quotaOutcomeFailed,
			Limits: preservedQuotaSnapshot(current, accountKey), Failure: &failure,
		})
		return failure
	}
	reading := ProviderLimits{
		Primary:     codexLimitWindow(limits.Primary),
		Secondary:   codexLimitWindow(limits.Secondary),
		PlanType:    planlabels.CodexPlanLabel(limits.PlanType),
		Source:      codexAppServerSource,
		FetchedAtMs: nowMs,
	}
	cache.save(quotaCacheEntry{FetchedAtMs: nowMs, AccountID: accountKey, Outcome: quotaOutcomeFetched, Limits: &reading})
	return reading
}

func codexLimitWindow(w *codex.RateLimitWindow) *LimitWindow {
	if w == nil {
		return nil
	}
	return &LimitWindow{UsedPercentage: w.UsedPercent, WindowMinutes: w.WindowMinutes, ResetsAt: w.ResetsAt}
}

// codexAppServerCache is one Codex home's cache, so two profiles never share
// a reading or a failure.
func codexAppServerCache(home string) quotaCache {
	return quotaCache{
		path:         func() string { return codexAppServerCachePath(home) },
		successTTLMs: codexAppServerSuccessTTLMs,
		failureTTLMs: codexAppServerFailureTTLMs,
	}
}

func codexAppServerCachePath(home string) string {
	dir := os.Getenv("USAGEBAR_CODEX_APP_SERVER_CACHE_DIR")
	if dir == "" {
		dir = historyBaseDir()
	}
	sum := sha256.Sum256([]byte(filepath.Clean(home)))
	return filepath.Join(dir, "codex-app-server-"+hex.EncodeToString(sum[:6])+".json")
}

// hashCodexAccount keeps the account id itself out of the cache file.
func hashCodexAccount(accountID string) string {
	sum := sha256.Sum256([]byte(accountID))
	return hex.EncodeToString(sum[:])
}
