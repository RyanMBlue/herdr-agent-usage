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
// there is no such limit. The account-wide entries beside them play no part:
// a model's window stands on its own entry alone.
func ClaudeModelWindowsFromJSON(rawJSON string, nowMs int64) []LimitWindow {
	return parseClaudeModelWindows(rawJSON, nowMs).windows
}

// claudeModelWindows is what ~/.claude.json says about per-model limits:
// the windows, and when Claude Code fetched them (0: the cache has no
// timestamp of its own).
type claudeModelWindows struct {
	windows     []LimitWindow
	fetchedAtMs int64
}

func parseClaudeModelWindows(rawJSON string, nowMs int64) claudeModelWindows {
	var parsed struct {
		CachedUsageUtilization *struct {
			FetchedAtMs *float64 `json:"fetchedAtMs"`
			Utilization *struct {
				Limits []claudeUsageLimit `json:"limits"`
			} `json:"utilization"`
		} `json:"cachedUsageUtilization"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return claudeModelWindows{}
	}
	cache := parsed.CachedUsageUtilization
	if cache == nil || cache.Utilization == nil {
		return claudeModelWindows{}
	}
	// The file's mtime says nothing about this cache (Claude Code rewrites
	// the file for unrelated reasons), so age comes from the cache's own
	// fetchedAtMs or is left unknown.
	freshness := claudeCacheFreshness(cache.FetchedAtMs, nowMs)

	// First the live windows, then their names: whether a model's short tag
	// is free depends on every other model still in its week.
	var names []string
	var out []LimitWindow
	for _, limit := range cache.Utilization.Limits {
		name := limit.modelName()
		if name == "" {
			continue
		}
		window := WindowFromUtilization(limit.Percent, limit.ResetsAt, claudeModelWindowMinutes)
		if window == nil || resetHasPassed(window, nowMs) {
			continue
		}
		window.Label = name + " weekly, " + freshness
		names = append(names, name)
		out = append(out, *window)
	}
	ids := map[string]bool{}
	for i, group := range modelGroups(names) {
		out[i].Group = group
		out[i].ID = uniqueName(modelSlug(names[i])+"-weekly", ids)
	}
	result := claudeModelWindows{windows: out}
	if f := cache.FetchedAtMs; f != nil && !math.IsNaN(*f) && !math.IsInf(*f, 0) {
		result.fetchedAtMs = int64(*f)
	}
	return result
}

// CollectClaudeModelWindows reads path and returns its model-scoped windows.
func CollectClaudeModelWindows(nowMs int64, path string) []LimitWindow {
	return readClaudeModelWindows(nowMs, path).windows
}

func readClaudeModelWindows(nowMs int64, path string) claudeModelWindows {
	raw, err := os.ReadFile(path)
	if err != nil {
		return claudeModelWindows{}
	}
	return parseClaudeModelWindows(string(raw), nowMs)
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

// modelGroups names each model's pool, one per model and all distinct, so
// the compact view (one window per pool) never hides a model. A model gets
// the first letters of its name ("fab") when no other model shares them;
// models that would share them all get their whole slug ("fable", "fab"), so
// neither looks like the other's short form. Models whose slugs are equal
// too are numbered ("fable", "fable-2").
func modelGroups(names []string) []string {
	shortCount := map[string]int{}
	for _, name := range names {
		shortCount[shortModelGroup(name)]++
	}
	groups := make([]string, len(names))
	taken := map[string]bool{}
	for i, name := range names {
		group := shortModelGroup(name)
		if shortCount[group] > 1 {
			group = modelSlug(name)
		}
		groups[i] = uniqueName(group, taken)
	}
	return groups
}

// uniqueName returns base, or base numbered from 2 when taken already, and
// records the result as taken.
func uniqueName(base string, taken map[string]bool) string {
	name := base
	for n := 2; taken[name]; n++ {
		name = base + "-" + itoa(n)
	}
	taken[name] = true
	return name
}

// shortModelGroup is the first letters of a model's name.
func shortModelGroup(name string) string {
	short := []rune(strings.ReplaceAll(modelSlug(name), "-", ""))
	if len(short) > claudeModelWindowGroupLen {
		short = short[:claudeModelWindowGroupLen]
	}
	return string(short)
}
