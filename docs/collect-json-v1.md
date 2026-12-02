# `usagebar collect --format v1`

A versioned JSON snapshot of the Agent Usage panel, for hosts that draw the
panel themselves (the herdr-app mod under `app/`). The text pane and the
sidebar do not use it.

```sh
usagebar collect --format v1 [--all] [--quotas-only] [--panes JSON|-]
```

- Without `--all` only providers with an open agent pane are kept (the pane's
  default). `--panes` supplies those panes as a JSON array instead of asking
  herdr: `[{"paneId":"p1","agent":"claude","label":"api","cwd":"/repo"}]`
  (`agent` is the herdr agent id; entries without one are ignored; `-` reads
  the array from stdin). An empty array means no agent panes are open.
- `--quotas-only` skips pane shares, pay-as-you-go blocks and cache warnings.
- Without `--format` the command prints the older, unversioned debug shape.
- `--format` and `--panes` require non-empty values. Missing values and
  `--panes null` (including stdin `null`) exit 2 with no JSON output; use `[]`
  for an empty pane list. Pane validation also runs when notifications are off.

Adding fields is compatible. Renaming or removing one bumps `version`.

```jsonc
{
  "version": 1,
  "generatedAtMs": 1793722431615,
  "filter": "open-panes",            // or "all"
  "limitPercent": "remaining",       // [ui] limit_percent: "remaining" | "used"
  "emptyMessage": "(no agent panes open)",
  "providers": [{
    "providerId": "claude-work",
    "family": "claude",              // the provider family, shared by all its accounts
    "label": "work",                 // the text pane's heading for a lone entry
    "groupLabel": "Claude",          // set when 2+ accounts of a family share a heading
    "accountLabel": "me@example.com",
    "profileId": "claude-work",      // the [[claude.profiles]] entry behind it
    "profileLabel": "work",
    "identity": "me@example.com",    // login email, else the account's config/home dir
    "account": "opaque-account-key", // proven account join key, else ""; not display text
    "home": "/home/me/.claude-work", // the account's config/home dir, where its agent writes readings
    "configured": true,              // from an explicit [[<family>.profiles]] entry
    "inUse": true,                   // false: nothing on this machine (no install, no profile,
                                     // no data); hosts hide these. Always true with [ui] providers
    "sameAccountAs": "",             // providerId of an earlier entry with the same account:
                                     // show the account once; its windows are shared (freshest wins)
    "planType": "Max",
    "source": "claude statusLine cache",
    "fetchedAtMs": 1793722431615,
    "note": null,                    // the text pane's note line, unchanged
    "status": "ok",                  // ok | stale | needs-login | no-data | unavailable
                                     // no-data: nothing recorded yet; fills in once the agent runs
    "staleMinutes": null,            // set with status "stale"
    "action": "",                    // e.g. "grok login" with status "needs-login"
    "windows": [{
      "slot": "primary",             // primary | secondary | tertiary
      "tag": "5h",                   // 5h | 24h | 7d | 30d | <n>m
      "windowMinutes": 300,
      "usedPercentage": 38,
      "remainingPercent": 62,
      "displayPercent": 62,          // the number to print under limitPercent
      "barFill": 0.62,               // 0-1, moves with displayPercent
      "band": "high",                // high >=50% left, mid >=20%, low; follows remaining
      "resetsAt": 1793730000,        // unix seconds, or null
      "resetIn": "2h 14m",           // "" when unknown
      "runOut": { "minutesToEmpty": 38, "emptyBeforeReset": true, "text": "empty in ~38m" }
    }],
    // Only for an account metering several pools (see "Multi-pool windows"):
    // further windows, same shape, slot "extra". Absent for every other entry.
    "extraWindows": [{
      "slot": "extra", "tag": "5h", "windowMinutes": 300, "...": "...",
      "id": "gemini-5h", "group": "gem", "label": "Gemini 5-hour"
    }],
    "paneActivity": {                // null with --quotas-only or no activity
      "windowMinutes": 300, "tag": "5h", "totalTokens": 1234,
      "panes": [{ "paneId": "p1", "label": "api", "tokens": 876, "sharePercent": 71 }]
    }
  }],
  "apiUsage": [{
    "backendId": "deepseek", "label": "DeepSeek", "hasCost": true,
    "windows": [{ "windowMinutes": 1440, "tag": "24h", "tokens": 332000, "costUsd": 0.02 }],
    "models": [{ "modelId": "deepseek-chat", "tokens": 332000, "costUsd": 0.02 }],
    "paneActivity": null
  }],
  "lowCachePanes": [{ "label": "Task A", "hitPercent": 35 }],
  // Exact input files; watch their parent folders and compare file contents.
  "watchFiles": ["/home/me/.claude/herdr-usagebar/claude-limits-latest.json"],
  // Input-only trees; folders may not exist yet.
  "watchDirs": ["/home/me/.codex/sessions"]
}
```

`account` is an opaque, provider-scoped identity, not an email to display.
Claude sharing requires email and organization UUID recorded alongside the
statusLine observation and matching the current login. Untagged caches,
native utilization and borrowed readings without organization provenance stay
local; email alone never joins organizations. With an open-pane/profile
filter, collection first reads the selected profiles. It reads their siblings
only when a selected row has a non-empty account key, then shares in
configuration order before filtering the output. Without a proven account,
unselected siblings are not fetched. `sameAccountAs` always refers to a row
retained in the same report.

## Multi-pool windows

Most providers meter one quota on up to three durations, and the `slot` and
`tag` say everything. Some accounts meter several pools on the same
durations: Antigravity has its own Gemini models and third-party models, each
on a 5-hour and a weekly window. Such windows carry three optional fields,
absent everywhere else:

- `id` — the provider's own name for the window (`gemini-5h`, `3p-weekly`).
- `group` — a short name for the pool (`gem`, `3p`). Draw it beside the
  duration (`gem 5h`) and keep a pool's windows together.
- `label` — the window in words (`Gemini 5-hour`), for hover text.

The `windows` slots keep the windows older readers already showed (for
Antigravity, `gemini-weekly` as primary and `3p-weekly` as secondary). Every
further window goes in `extraWindows`, so a reader that predates it sees
exactly what it saw before. A window of unknown length has a null
`windowMinutes` and its `id` as its `tag`. Readers should identify windows by
`id`/`group`, not by slot order.

Claude adds one extra window per model-scoped weekly limit (`weekly_scoped`
in `~/.claude.json` `cachedUsageUtilization.utilization.limits`), beside the
account-wide `5h` and `7d` slots, whichever source those came from, or
alone when there is no account-wide reading (the entry then dates and ages
from that cache): `id` `fable-weekly`, `group` `fab`, tag `7d`. The group is
the model name's first three letters when no other current model shares
them; models that would share them all get their whole slug (`fable`,
`fab`), so every model of an account has its own group. That cache lags
Claude Code's live `/usage`, so `label` states its age from the cache's own
`fetchedAtMs` (`Fable weekly, cached 4m ago`; past 120 minutes
`Fable weekly, stale ~150m ago`; with no timestamp just `Fable weekly,
cached`), never from the file's modification time. A window whose reset has
passed is left out. Without such a limit the report is unchanged.

`watchFiles` excludes usage-history and notification-state files. A folder event
alone is not evidence that an input file changed: compare that exact file's
contents before collecting. `watchDirs` contains input-only rollout trees, not
the plugin's writable cache folders. Hidden panels defer watch-driven work to
their normal hidden cadence.

## `usagebar notify --json [--panes JSON|-]`

Prints the rate-limit toasts that are due now instead of sending them through
herdr, and records them as shown, so a host can post them itself. It covers
every provider's shortest window and both Claude windows (5h and 7d, per
profile, sharing the statusLine bridge's state, so a crossing fires once):

```json
{ "version": 1, "toasts": [{
  "providerId": "codex", "profileLabel": "personal", "window": "primary",
  "bucket": 20, "resetsAt": 1793730000, "level": "warning",
  "title": "Codex limit · personal",
  "body": "20% remaining · resets in 1h 12m" }] }
```

`level` is `warning` above the 10% bucket and `error` at 10% and below (with
the default thresholds: 50/20 warn, 10/5 error). It honours `[notify] enabled`
and `remaining_thresholds`. To keep herdr from also sending them, set:

```toml
[notify]
delivery = "external"   # default "herdr"
```

With `external`, `usagebar notify` (the herdr hook) and the statusLine bridge
send nothing and leave the crossing for `notify --json`.
