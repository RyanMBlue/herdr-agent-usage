// Run with: node --test "app/**/*.test.js"  (Node 22.12+). Fake data only.
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  FAMILIES, OPEN_COMMAND, bandColors, fillWidth, emptyTitle, clock, tilde, sourceText, ago, openPanes,
  groupAccounts, groupName, accountTitle, hint, percentWord, shareLine, noDataText, metaText, calloutParts,
  compactName, compactPlaceholder, lowCacheText, emptyStateTitle, footerText, errorText, toastNotifications,
  windowTag, windowHint, displayWindows, compactWindows, tagColumnWidth, usagePaths, usagebarExec, remoteHomeExec, unsupportedText,
} from "./model.js";

const HOME = "/home/user-1";
const row = (over = {}) => ({
  providerId: "claude", family: "claude", label: "Claude", profileLabel: "", accountLabel: "", groupLabel: "",
  identity: "", home: "", planType: null, status: "ok", windows: [], source: "claude statusLine cache",
  fetchedAtMs: 0, ...over,
});

test("bandColors maps the report bands to theme colours", () => {
  const t = { ansi1: "red", ansi2: "green", ansi3: "yellow" };
  assert.deepEqual(bandColors(t), { high: "green", mid: "yellow", low: "red" });
});

test("fillWidth clamps to 0-100% with one decimal", () => {
  assert.equal(fillWidth({ barFill: 0.4567 }), "45.7%");
  assert.equal(fillWidth({ barFill: 1.7 }), "100%");
  assert.equal(fillWidth({ barFill: -0.2 }), "0%");
});

test("emptyTitle strips the parentheses and capitalises", () => {
  assert.equal(emptyTitle("(no agent panes open)"), "No agent panes open");
  assert.equal(emptyTitle("already plain"), "Already plain");
});

test("tilde and sourceText shorten the home dir", () => {
  assert.equal(tilde(`${HOME}/.claude`, HOME), "~/.claude");
  assert.equal(tilde("/etc/x", HOME), "/etc/x");
  assert.equal(tilde(undefined, HOME), "");
  assert.equal(tilde("/a", ""), "/a");
  assert.equal(sourceText("none", HOME), "no source");
  assert.equal(sourceText("", HOME), "no source");
  assert.equal(sourceText(`${HOME}/x.json`, HOME), "~/x.json");
});

test("ago words", () => {
  const now = 10_000_000_000;
  assert.equal(ago(now - 20_000, now), "just now");
  assert.equal(ago(now - 5 * 60_000, now), "5m ago");
  assert.equal(ago(now - 3 * 3_600_000, now), "3h ago");
  assert.equal(ago(now - 30 * 3_600_000, now), "30h ago");
  assert.equal(ago(now - 50 * 3_600_000, now), "2d ago");
  assert.equal(ago(now + 60_000, now), "just now");
});

test("clock is HH:MM", () => {
  assert.match(clock(0), /^\d\d:\d\d$/);
});

test("openPanes maps herdr agents to --panes entries", () => {
  const agents = [
    { address: "a1", pane: 1, program: { key: "antigravity" }, tab_name: "api", space_name: "Project Alpha" },
    { address: "a2", pane: 2, program: { key: "claude" }, tab_name: "3", space_name: "Project Alpha" },
    { address: "a3", pane: 3, app: "codex", tab_name: "", space_name: "Project Beta" },
    { address: "a4", pane: 4, tab_name: "x", space_name: "y" },
  ];
  const panes = [{ pane: 2, cwd: "/work/alpha" }];
  assert.deepEqual(openPanes(agents, panes), [
    { paneId: "a1", agent: "agy", label: "api", cwd: null },
    { paneId: "a2", agent: "claude", label: "Project Alpha 3", cwd: "/work/alpha" },
    { paneId: "a3", agent: "codex", label: "Project Beta", cwd: null },
  ]);
});

test("groupAccounts hides unused entries, folds shared accounts and groups by family", () => {
  const report = {
    providers: [
      row({ providerId: "claude", profileLabel: "personal" }),
      row({ providerId: "claude-2", profileLabel: "second", sameAccountAs: "claude" }),
      row({ providerId: "claude-3", profileLabel: "work" }),
      row({ providerId: "codex", family: "codex", label: "Codex" }),
      row({ providerId: "grok", family: "grok", label: "Grok", inUse: false }),
    ],
  };
  const groups = groupAccounts(report);
  assert.deepEqual(groups.map((g) => [g.family, g.members.map((m) => m.providerId)]), [
    ["claude", ["claude", "claude-3"]],
    ["codex", ["codex"]],
  ]);
  assert.deepEqual(groups[0].members[0].alsoIn, ["second"]);
  assert.deepEqual(groups[0].members[1].alsoIn, []);
  assert.deepEqual(groupAccounts(null), []);
});

test("groupName heads a lone account by its provider and a group by its label", () => {
  const lone = { family: "codex", members: [row({ family: "codex", label: "personal" })] };
  assert.equal(groupName(lone), "Codex");
  const grouped = { family: "codex", members: [row({ family: "codex", groupLabel: "Codex" }), row({ family: "codex" })] };
  assert.equal(groupName(grouped), "Codex");
  const unlabeled = { family: "claude", members: [row({ groupLabel: "" }), row()] };
  assert.equal(groupName(unlabeled), "Claude");
  const unknown = { family: "zzz", members: [row({ family: "zzz", label: "Zed" })] };
  assert.equal(groupName(unknown), "Zed");
});

test("accountTitle prefers the profile, then account, then label", () => {
  assert.equal(accountTitle(row({ profileLabel: "a", accountLabel: "b" })), "a");
  assert.equal(accountTitle(row({ accountLabel: "b" })), "b");
  assert.equal(accountTitle(row()), "Claude");
});

test("hint shows the login or a shortened home plus shared dirs", () => {
  assert.equal(hint(row({ identity: "user-1@example", alsoIn: ["second"] }), HOME), "user-1@example · also second");
  assert.equal(hint(row({ family: "codex", identity: `${HOME}/.codex`, alsoIn: [] }), HOME), "~/.codex");
  assert.equal(hint(row({ family: "claude", identity: `${HOME}/.claude`, alsoIn: [] }), HOME), `${HOME}/.claude`);
  assert.equal(hint(row({ family: "codex", identity: "", alsoIn: [] }), HOME), "");
});

test("percentWord follows limitPercent", () => {
  assert.equal(percentWord({ limitPercent: "used" }), "used");
  assert.equal(percentWord({ limitPercent: "remaining" }), "left");
  assert.equal(percentWord(null), "left");
});

test("shareLine is null unless enabled and non-empty", () => {
  const p = row({ paneActivity: { tag: "5h", panes: [{ label: "api", sharePercent: 70.6 }, { label: "web", sharePercent: 29.4 }] } });
  assert.equal(shareLine(p, false), null);
  assert.equal(shareLine(row(), true), null);
  assert.deepEqual(shareLine(p, true), { tag: "5h share", text: "api 71% · web 29%" });
});

test("noDataText says where the data will appear", () => {
  assert.equal(noDataText(row({ family: "codex", home: `${HOME}/.codex` }), HOME), "No usage yet · updates when Codex runs in ~/.codex");
  assert.equal(noDataText(row({ home: "" }), HOME), "No usage yet");
});

test("metaText covers stale, fresh and window-less entries", () => {
  const now = 10_000_000_000;
  assert.equal(metaText(row({ status: "stale", staleMinutes: 42, source: "codex rollout" }), now, HOME), "stale ~42m ago · codex rollout");
  assert.equal(metaText(row({ windows: [{}], fetchedAtMs: now - 120_000 }), now, HOME), "claude statusLine cache · updated 2m ago");
  assert.equal(metaText(row({ source: "none" }), now, HOME), "no source");
});

test("calloutParts alternates text and code", () => {
  assert.deepEqual(calloutParts("token expired, run `grok login` now"), ["token expired, run ", "grok login", " now"]);
});

test("compactName and compactPlaceholder", () => {
  const lone = { family: "claude", members: [row({ label: "Claude", planType: "Max" })] };
  assert.equal(compactName(lone.members[0], lone), "Claude Max");
  const noPlan = { family: "claude", members: [row()] };
  assert.equal(compactName(noPlan.members[0], noPlan), "Claude");
  const two = { family: "claude", members: [row({ profileLabel: "work" }), row()] };
  assert.equal(compactName(two.members[0], two), "Claude work");
  assert.equal(compactPlaceholder(row({ status: "needs-login", action: "grok login" })), "run grok login");
  assert.equal(compactPlaceholder(row({ status: "no-data" })), "no usage yet");
  assert.equal(compactPlaceholder(row({ status: "unavailable" })), "no data");
});

test("lowCacheText lists panes with one decimal", () => {
  assert.equal(lowCacheText({ lowCachePanes: [{ label: "Task A", hitPercent: 35 }, { label: "Task B", hitPercent: 12.34 }] }),
    "⚠ low cache performance: Task A 35.0%, Task B 12.3%");
});

test("emptyStateTitle prefers the report's wording", () => {
  assert.equal(emptyStateTitle(null, null, false), "Loading…");
  assert.equal(emptyStateTitle(null, "boom", false), "No data");
  assert.equal(emptyStateTitle({ emptyMessage: "(no usage data yet)" }, null, false), "No usage data yet");
  assert.equal(emptyStateTitle({}, null, false), "No agent panes open");
  assert.equal(emptyStateTitle({}, null, true), "No usage data yet");
});

test("footerText", () => {
  assert.match(footerText(1, false, 15000), /^Updated \d\d:\d\d · every 15s$/);
  assert.equal(footerText(null, true, 15000), "Loading…");
  assert.equal(footerText(null, false, 15000), "");
});

test("errorText explains a missing binary", () => {
  assert.equal(errorText("spawn /x: No such file or directory", `${HOME}/.local/bin/usagebar`, HOME),
    "usagebar not found at ~/.local/bin/usagebar: run scripts/herdr-app-install.sh");
  assert.equal(errorText(new Error("bad"), "/x", HOME), "Error: bad");
});

test("toastNotifications maps toasts to notify arguments with the family icon", () => {
  const report = { providers: [{ providerId: "claude-2", family: "claude" }, { providerId: "odd", family: "zzz" }] };
  const toasts = [
    { providerId: "claude-2", title: "Session limit · work", body: "20% remaining", level: "warning" },
    { providerId: "odd", title: "t", body: "b", level: "error" },
  ];
  const out = toastNotifications(toasts, report, undefined);
  assert.deepEqual(out[0], { title: "Session limit · work", body: "20% remaining", level: "warning", icon: FAMILIES.claude.icon, action: { name: OPEN_COMMAND } });
  assert.equal(out[1].icon, undefined);
  assert.equal(toastNotifications(toasts, report, "custom.open")[0].action.name, "custom.open");
  assert.deepEqual(toastNotifications(undefined, report), []);
});

// A window on another computer (Windows, or any desktop attached to a remote
// core) runs usagebar on the machine the agents live on.
test("usagePaths defaults to this computer's home, or to ~ on a named machine", () => {
  assert.deepEqual(usagePaths({}, "/home/u"), {
    binary: "/home/u/.local/bin/usagebar", configDir: "/home/u/.config/agent-usage", machine: null,
  });
  assert.deepEqual(usagePaths({ machine: "dev-box" }, "C:\\Users\\u"), {
    binary: "~/.local/bin/usagebar", configDir: "~/.config/agent-usage", machine: "dev-box",
  });
  const custom = usagePaths({ machine: "dev-box", binary: "/opt/usagebar", openCommand: "x.open" }, "C:\\Users\\u");
  assert.equal(custom.binary, "/opt/usagebar");
  assert.equal(custom.openCommand, "x.open");
});

test("usagebarExec keeps the env form here and targets the machine when one is named", () => {
  const local = usagebarExec(usagePaths({}, "/home/u"), ["collect", "--format", "v1"]);
  assert.deepEqual(local, {
    command: "/usr/bin/env",
    args: ["HERDR_PLUGIN_CONFIG_DIR=/home/u/.config/agent-usage", "/home/u/.local/bin/usagebar", "collect", "--format", "v1"],
  });
  const remote = usagebarExec(usagePaths({ machine: "dev-box" }, "C:\\Users\\u"), ["notify", "--json", "--panes", '[{"a":"it\'s"}]']);
  assert.equal(remote.command, "/bin/sh");
  assert.deepEqual(remote.options, { on: "dev-box" });
  assert.deepEqual(remote.args.slice(2), ["usagebar", "~/.config/agent-usage", "~/.local/bin/usagebar", "notify", "--json", "--panes", '[{"a":"it\'s"}]']);
});

test("the machine-side script expands ~, sets the config dir and passes arguments through untouched", { skip: process.platform === "win32" }, () => {
  const fakeHome = mkdtempSync(join(tmpdir(), "agent-usage-home-"));
  try {
    mkdirSync(join(fakeHome, ".local", "bin"), { recursive: true });
    const binary = join(fakeHome, ".local", "bin", "usagebar");
    writeFileSync(binary, '#!/bin/sh\nprintf "%s\\n" "$HERDR_PLUGIN_CONFIG_DIR" "$#" "$@"\n', { mode: 0o755 });
    const panes = '[{"label":"it\'s a $HOME \\"tab\\"","cwd":"/w x"}]';
    const call = usagebarExec(usagePaths({ machine: "dev-box" }, "C:\\Users\\u"), ["collect", "--panes", panes]);
    const out = execFileSync(call.command, call.args, { env: { HOME: fakeHome, PATH: process.env.PATH }, encoding: "utf8" });
    assert.deepEqual(out.split("\n").slice(0, 5), [`${fakeHome}/.config/agent-usage`, "3", "collect", "--panes", panes]);

    const absolute = usagebarExec(usagePaths({ machine: "dev-box", binary, configDir: "/etc/agent usage" }, ""), ["status"]);
    const out2 = execFileSync(absolute.command, absolute.args, { env: { HOME: "/nowhere", PATH: process.env.PATH }, encoding: "utf8" });
    assert.deepEqual(out2.split("\n").slice(0, 3), ["/etc/agent usage", "1", "status"]);

    const missing = usagebarExec(usagePaths({ machine: "dev-box", binary: "~/nope/usagebar" }, ""), ["status"]);
    const failed = spawnSync(missing.command, missing.args, { env: { HOME: fakeHome, PATH: process.env.PATH }, encoding: "utf8" });
    assert.notEqual(failed.status, 0);
    assert.match(errorText(failed.stderr, "~/nope/usagebar", fakeHome, "dev-box"), /^usagebar not found at ~\/nope\/usagebar on dev-box: run scripts\/herdr-app-install\.sh install-host there$/);
  } finally {
    rmSync(fakeHome, { recursive: true, force: true });
  }
});

test("openPanes lists only the panes of the machine usagebar runs on", () => {
  const spaces = [{ id: "s1", machine: null }, { id: "dev-box/s2", machine: "dev-box" }];
  const agents = [
    { address: "t1", pane: "p1", space: "s1", space_name: "here", tab_name: "1", program: { key: "claude" } },
    { address: "dev-box/t2", pane: "dev-box/p2", space: "dev-box/s2", space_name: "api", tab_name: "fix", program: { key: "codex" } },
  ];
  const panes = [{ pane: "p1", cwd: "C:\\work" }, { pane: "dev-box/p2", cwd: "/home/u/api" }];
  assert.deepEqual(openPanes(agents, panes, spaces, "dev-box"), [{ paneId: "t2", agent: "codex", label: "fix", cwd: "/home/u/api" }]);
  assert.deepEqual(openPanes(agents, panes, spaces, null), [{ paneId: "t1", agent: "claude", label: "here 1", cwd: "C:\\work" }]);
  // Without spaces (an older caller) nothing is filtered.
  assert.equal(openPanes(agents, panes).length, 2);
});

test("a Windows window needs a machine; other setups do not", () => {
  assert.match(unsupportedText("windows", null), /set "machine" in mods\/agent-usage\/local\.json/);
  assert.equal(unsupportedText("windows", "dev-box"), null);
  assert.equal(unsupportedText("linux", null), null);
  assert.equal(unsupportedText(undefined, null), null);
});

test("remoteHomeExec asks the machine for its home", () => {
  assert.deepEqual(remoteHomeExec("dev-box").options, { on: "dev-box" });
});

// An Antigravity report as usagebar writes it: the weekly buckets in the
// primary/secondary slots, the 5-hour ones as extra windows, each named.
const agyWindow = (slot, id, group, label, tag, windowMinutes, remainingPercent) =>
  ({ slot, id, group, label, tag, windowMinutes, remainingPercent, displayPercent: remainingPercent, band: "high", barFill: remainingPercent / 100 });
const agyReport = () => row({
  providerId: "agy", family: "agy",
  windows: [
    agyWindow("primary", "gemini-weekly", "gem", "Gemini weekly", "7d", 10080, 73),
    agyWindow("secondary", "3p-weekly", "3p", "third-party weekly", "7d", 10080, 90),
  ],
  extraWindows: [
    agyWindow("extra", "gemini-5h", "gem", "Gemini 5-hour", "5h", 300, 96),
    agyWindow("extra", "3p-5h", "3p", "third-party 5-hour", "5h", 300, 50),
  ],
});

test("windowTag names a pool's window by pool and duration, from the window's own fields", () => {
  const agy = agyReport();
  assert.deepEqual(displayWindows(agy).map((w) => windowTag(agy, w)), ["gem 5h", "gem 7d", "3p 5h", "3p 7d"]);
  // The slot no longer names anything: a pool's window in any slot reads the same.
  assert.equal(windowTag(agy, { slot: "secondary", id: "gemini-weekly", group: "gem", tag: "7d" }), "gem 7d");
  // A bucket of unknown length is tagged by its id alone, not "id id".
  assert.equal(windowTag(agy, { slot: "extra", id: "imagen-burst", group: "imagen-burst", tag: "imagen-burst" }), "imagen-burst");
  // Single-pool providers keep their duration tag.
  assert.equal(windowTag(row(), { slot: "primary", tag: "5h" }), "5h");
  assert.equal(windowTag(row({ providerId: "codex", family: "codex" }), { slot: "secondary", tag: "7d" }), "7d");
});

test("windowHint spells out a pool's window and is null for a plain duration tag", () => {
  const agy = agyReport();
  assert.deepEqual(displayWindows(agy).map((w) => windowHint(agy, w)), ["Gemini 5-hour", "Gemini weekly", "third-party 5-hour", "third-party weekly"]);
  assert.equal(windowHint(row(), { slot: "primary", tag: "5h" }), null);
});

test("displayWindows groups a pool's windows shortest first and leaves single-pool accounts alone", () => {
  assert.deepEqual(displayWindows(agyReport()).map((w) => w.id), ["gemini-5h", "gemini-weekly", "3p-5h", "3p-weekly"]);
  // An older report (weekly buckets only) still shows both.
  assert.deepEqual(displayWindows({ ...agyReport(), extraWindows: undefined }).map((w) => w.id), ["gemini-weekly", "3p-weekly"]);
  const claude = row({ windows: [{ slot: "primary", tag: "5h" }, { slot: "secondary", tag: "7d" }] });
  assert.deepEqual(displayWindows(claude), claude.windows);
  assert.deepEqual(displayWindows(row({ windows: [] })), []);
});

test("compactWindows keeps the window closest to empty per pool", () => {
  const agy = agyReport();
  assert.deepEqual(compactWindows(agy).map((w) => windowTag(agy, w)), ["gem 7d", "3p 5h"]);
  const claude = row({ windows: [{ slot: "primary", tag: "5h", remainingPercent: 90 }, { slot: "secondary", tag: "7d", remainingPercent: 10 }] });
  assert.deepEqual(compactWindows(claude), claude.windows);
});

test("tagColumnWidth widens only for longer pool tags", () => {
  const claude = row({ windows: [{ slot: "primary", tag: "5h" }, { slot: "tertiary", tag: "30d" }] });
  assert.equal(tagColumnWidth(claude, displayWindows(claude)), 24);
  const agy = agyReport();
  assert.equal(tagColumnWidth(agy, displayWindows(agy)), 42);
});

test("an account with only extra windows reads as updated", () => {
  const p = { ...agyReport(), windows: [], source: "antigravity statusLine", fetchedAtMs: 0 };
  assert.match(metaText(p, 0, "/home/u"), /updated just now/);
});

// A Claude report with a per-model weekly limit: the account-wide 5h and 7d
// windows in their slots (no pool), the model's own week as an extra window.
const claudeModelReport = () => row({
  windows: [
    agyWindow("primary", undefined, undefined, undefined, "5h", 300, 63),
    agyWindow("secondary", undefined, undefined, undefined, "7d", 10080, 32),
  ],
  extraWindows: [agyWindow("extra", "fable-weekly", "fab", "Fable weekly, cached 4m ago", "7d", 10080, 0)],
});

test("a Claude model's weekly window is tagged by model and hints that it is cached", () => {
  const claude = claudeModelReport();
  const windows = displayWindows(claude);
  assert.deepEqual(windows.map((w) => windowTag(claude, w)), ["5h", "7d", "fab 7d"]);
  assert.deepEqual(windows.map((w) => windowHint(claude, w)), [null, null, "Fable weekly, cached 4m ago"]);
  // Several models each get their own row, after the account-wide windows.
  const two = { ...claude, extraWindows: [...claude.extraWindows,
    agyWindow("extra", "opus-weekly", "opu", "Opus weekly, stale ~150m ago", "7d", 10080, 80)] };
  assert.deepEqual(displayWindows(two).map((w) => windowTag(two, w)), ["5h", "7d", "fab 7d", "opu 7d"]);
  assert.equal(windowHint(two, displayWindows(two)[3]), "Opus weekly, stale ~150m ago");
});

test("the compact view keeps one window per Claude model and both account windows", () => {
  const claude = claudeModelReport();
  assert.deepEqual(compactWindows(claude).map((w) => windowTag(claude, w)), ["5h", "7d", "fab 7d"]);
});

test("one tag column fits a Claude model tag, so every row of the account aligns", () => {
  const claude = claudeModelReport();
  assert.equal(tagColumnWidth(claude, displayWindows(claude)), 42);
  assert.equal(tagColumnWidth(claude, displayWindows({ ...claude, extraWindows: undefined })), 24);
});

test("two Claude models with distinct groups both stay in the compact view", () => {
  const claude = { ...claudeModelReport(), extraWindows: [
    agyWindow("extra", "fable-weekly", "fable", "Fable weekly, cached 4m ago", "7d", 10080, 0),
    agyWindow("extra", "fab-weekly", "fab", "Fab weekly, cached 4m ago", "7d", 10080, 60),
  ] };
  assert.deepEqual(compactWindows(claude).map((w) => windowTag(claude, w)), ["5h", "7d", "fable 7d", "fab 7d"]);
  assert.equal(tagColumnWidth(claude, displayWindows(claude)), 56);
});
