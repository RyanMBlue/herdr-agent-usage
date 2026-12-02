/**
 * Reads Claude's per-model weekly windows from cachedUsageUtilization in
 * ~/.claude.json.
 *
 * The statusLine rate_limits payload carries only the account-wide 5-hour and
 * weekly windows. A per-model weekly limit (one model's own share of the week)
 * exists only in Claude Code's cached /usage reply, as a "weekly_scoped" entry
 * of utilization.limits[] scoped to a model. That cache is refreshed on Claude
 * Code's own schedule and can lag the live figure, so every window read here
 * says in its label how old it is.
 */
package limits

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"unicode"
)

// claudeModelWindowMinutes is the length of a weekly_scoped window.
const claudeModelWindowMinutes = 10080

// claudeJSONStaleMinutes is how old cachedUsageUtilization may be before its
// readings are called stale (the same bound ProviderLimitsFromClaudeJSON uses).
const claudeJSONStaleMinutes = 120

// claudeModelWindowGroupLen is how many characters of a model's name form its
// pool tag ("fab" for Fable), short enough to sit beside "7d".
const claudeModelWindowGroupLen = 3

type claudeUsageLimit struct {
	Kind     string   `json:"kind"`
	Percent  *float64 `json:"percent"`
	ResetsAt *string  `json:"resets_at"`
	Scope    *struct {
		Model *struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
	} `json:"scope"`
}

// modelName returns the model a weekly_scoped limit applies to, or "" when
// the entry is some other kind of limit or is scoped to something else.
func (l claudeUsageLimit) modelName() string {
	if l.Kind != "weekly_scoped" || l.Scope == nil || l.Scope.Model == nil {
		return ""
	}
	return strings.TrimSpace(l.Scope.Model.DisplayName)
}

// ClaudeModelWindowsFromJSON returns one window per model-scoped weekly limit
// in a ~/.claude.json body, in the file's order. A window whose reset has
// passed is dropped: its percentage belongs to a week that is over. Nil when
// there is no such limit.
func ClaudeModelWindowsFromJSON(rawJSON string, nowMs int64) []LimitWindow {
	var parsed struct {
		CachedUsageUtilization *struct {
			FetchedAtMs *float64 `json:"fetchedAtMs"`
			Utilization *struct {
				Limits []claudeUsageLimit `json:"limits"`
			} `json:"utilization"`
		} `json:"cachedUsageUtilization"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return nil
	}
	cache := parsed.CachedUsageUtilization
	if cache == nil || cache.Utilization == nil {
		return nil
	}
	// The file's mtime says nothing about this cache (Claude Code rewrites
	// the file for unrelated reasons), so age comes from the cache's own
	// fetchedAtMs or is left unknown.
	freshness := claudeCacheFreshness(cache.FetchedAtMs, nowMs)

	var out []LimitWindow
	groups := map[string]bool{}
	for _, limit := range cache.Utilization.Limits {
		name := limit.modelName()
		if name == "" {
			continue
		}
		window := WindowFromUtilization(limit.Percent, limit.ResetsAt, claudeModelWindowMinutes)
		if window == nil || resetHasPassed(window, nowMs) {
			continue
		}
		window.ID = modelSlug(name) + "-weekly"
		window.Group = modelGroup(name, groups)
		window.Label = name + " weekly, " + freshness
		groups[window.Group] = true
		out = append(out, *window)
	}
	return out
}

// CollectClaudeModelWindows reads path and returns its model-scoped windows.
func CollectClaudeModelWindows(nowMs int64, path string) []LimitWindow {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return ClaudeModelWindowsFromJSON(string(raw), nowMs)
}

// claudeCacheFreshness words how old cachedUsageUtilization is, with the
// panel's stale wording past the same bound as the 5-hour and weekly windows.
func claudeCacheFreshness(fetchedAtMs *float64, nowMs int64) string {
	if fetchedAtMs == nil || math.IsNaN(*fetchedAtMs) || math.IsInf(*fetchedAtMs, 0) {
		return "cached"
	}
	ageMin := int(math.Max(0, math.Round((float64(nowMs)-*fetchedAtMs)/60_000)))
	switch {
	case ageMin > claudeJSONStaleMinutes:
		return "stale ~" + itoa(ageMin) + "m ago"
	case ageMin == 0:
		return "cached just now"
	default:
		return "cached " + itoa(ageMin) + "m ago"
	}
}

func resetHasPassed(w *LimitWindow, nowMs int64) bool {
	return w.ResetsAt != nil && *w.ResetsAt*1000 <= nowMs
}

// modelSlug turns a display name into an id: lowercase letters and digits,
// every other run of characters one hyphen ("Fable 2.1" -> "fable-2-1").
func modelSlug(name string) string {
	var b strings.Builder
	pendingHyphen := false
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pendingHyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingHyphen = false
			b.WriteRune(r)
			continue
		}
		pendingHyphen = true
	}
	if b.Len() == 0 {
		return "model"
	}
	return b.String()
}

// modelGroup is a model's short pool tag: the first letters of its name.
// When two models share those letters, the later one keeps its whole slug so
// the two pools stay apart.
func modelGroup(name string, taken map[string]bool) string {
	slug := modelSlug(name)
	short := []rune(strings.ReplaceAll(slug, "-", ""))
	if len(short) > claudeModelWindowGroupLen {
		short = short[:claudeModelWindowGroupLen]
	}
	if group := string(short); !taken[group] {
		return group
	}
	return slug
}
