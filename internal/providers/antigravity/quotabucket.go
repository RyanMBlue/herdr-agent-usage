/**
 * Naming of Antigravity's quota buckets.
 *
 * The statusLine "quota" map is keyed by ids of the form "<pool>-<period>":
 * "gemini-5h", "gemini-weekly", "3p-5h", "3p-weekly". The pool is the model
 * family the bucket meters (Antigravity's own Gemini models, or third-party
 * models routed through it); the period is the window length. Two pools on
 * the same two periods means duration alone cannot tell the windows apart,
 * so every window also carries its pool's short name.
 */
package antigravity

import (
	"strconv"
	"strings"
)

// QuotaBucket is the display meaning of one quota bucket id.
type QuotaBucket struct {
	// ID is the bucket id as Antigravity reports it.
	ID string
	// Pool is the short pool name drawn beside the duration ("gem", "3p").
	Pool string
	// Label describes the bucket in words ("Gemini 5-hour").
	Label string
	// PoolOrder ranks pools for display: known pools in the order listed in
	// knownPools (native Gemini first), then every unknown pool.
	PoolOrder int
	// WindowMinutes is the window length, nil when the period is not
	// recognised.
	WindowMinutes *int
}

// knownPools names the pools observed so far, in display order. An unknown
// pool keeps its id segment as both the short name and the label, so a new
// bucket still shows.
var knownPools = []struct{ id, short, long string }{
	{"gemini", "gem", "Gemini"},
	{"3p", "3p", "third-party"},
}

// namedPeriods are the period words Antigravity uses instead of a number.
var namedPeriods = map[string]struct {
	minutes int
	long    string
}{
	"daily":   {1440, "daily"},
	"weekly":  {10080, "weekly"},
	"monthly": {43200, "monthly"},
}

// ParseQuotaBucket names a bucket id. The period is the segment after the
// last "-"; an id without one, or with an unrecognised period, still gets a
// pool name and label so it is shown rather than dropped.
func ParseQuotaBucket(id string) QuotaBucket {
	pool, period := id, ""
	if i := strings.LastIndex(id, "-"); i > 0 {
		pool, period = id[:i], id[i+1:]
	}
	minutes, periodWords, known := parsePeriod(period)
	if !known {
		// Without a recognisable period the whole id is the only honest name.
		pool, periodWords = id, ""
	}

	short, long, order := pool, pool, len(knownPools)
	for i, p := range knownPools {
		if p.id == pool {
			short, long, order = p.short, p.long, i
			break
		}
	}
	label := long
	if periodWords != "" {
		label = long + " " + periodWords
	}
	b := QuotaBucket{ID: id, Pool: short, Label: label, PoolOrder: order}
	if known {
		b.WindowMinutes = &minutes
	}
	return b
}

// parsePeriod reads "5h", "30m", "7d" or a period word into minutes and the
// words for a label.
func parsePeriod(period string) (minutes int, words string, ok bool) {
	if named, found := namedPeriods[period]; found {
		return named.minutes, named.long, true
	}
	if len(period) < 2 {
		return 0, "", false
	}
	n, err := strconv.Atoi(period[:len(period)-1])
	if err != nil || n <= 0 {
		return 0, "", false
	}
	switch period[len(period)-1] {
	case 'm':
		return n, strconv.Itoa(n) + "-minute", true
	case 'h':
		return n * 60, strconv.Itoa(n) + "-hour", true
	case 'd':
		return n * 1440, strconv.Itoa(n) + "-day", true
	}
	return 0, "", false
}
