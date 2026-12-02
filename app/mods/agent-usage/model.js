// Pure logic of the Agent Usage panel: report data in, display data out.
// No herdr or gpui imports, so `node --test` can run it (model.test.js).
// main.js holds the view and the herdr calls.

// The command a toast runs to open this panel: the tab bar mod that hosts the
// Usage button. local.json `openCommand` overrides it for layouts whose tab bar
// is another clone (e.g. one combined with other mods).
export const OPEN_COMMAND = "agent-usage-tabs.open-usage";

// Provider families as usagebar names them; icons from herdr-app's program table.
export const FAMILIES = {
  claude: { name: "Claude", icon: "icons/claude.svg", tint: false },
  codex: { name: "Codex", icon: "icons/codex.svg", tint: false },
  opencode: { name: "OpenCode", icon: "icons/opencode.svg", tint: true },
  grok: { name: "Grok", icon: "icons/grok.svg", tint: true },
  agy: { name: "Antigravity", icon: "icons/antigravity.svg", tint: false },
  kilo: { name: "Kilo Code", icon: "mods/agent-usage/usage.svg", tint: true },
  devin: { name: "Devin", icon: "mods/agent-usage/usage.svg", tint: true },
};
// herdr-app program keys that differ from usagebar's agent ids.
export const AGENT_IDS = { antigravity: "agy", "cursor-agent": "cursor" };

// Bar colours by the report's colour band.
export const bandColors = (t) => ({ high: t.ansi2, mid: t.ansi3, low: t.ansi1 });

// An account that meters several pools on the same durations (Antigravity:
// its own Gemini models and third-party models, each on a 5h and a weekly
// window; Claude: a model's own weekly limit beside the account-wide 5h and
// 7d) names each window's pool in `group`, its id in `id` and its meaning
// in `label`; windows beyond the three slots come in `extraWindows`
// (docs/collect-json-v1.md). Nothing here depends on which provider it is.

// The tag drawn for a window: its pool and duration ("gem 5h") when it names
// a pool, else the report's duration tag. A window of unknown length is
// tagged by its id alone, which already names the pool.
export function windowTag(p, w) {
  if (!w.group || w.tag === w.group || w.tag === w.id) return w.tag;
  return `${w.group} ${w.tag}`;
}

// What a window is, shown on hover; null for a plain duration tag.
export const windowHint = (p, w) => w.label || null;

const byLength = (a, b) => (a.windowMinutes ?? Infinity) - (b.windowMinutes ?? Infinity);

// Every window of an account in display order. Windows of one pool sit
// together, shortest first, pools in the order they first appear; windows
// without a pool keep the report's order. Single-pool accounts are unchanged.
export function displayWindows(p) {
  const all = [...(p.windows ?? []), ...(p.extraWindows ?? [])];
  if (!all.some((w) => w.group)) return all;
  const pools = new Map();
  for (const w of all) {
    const key = w.group ? `pool:${w.group}` : `slot:${pools.size}`;
    pools.set(key, [...(pools.get(key) ?? []), w]);
  }
  return [...pools.values()].flatMap((ws) => (ws[0].group ? [...ws].sort(byLength) : ws));
}

// The compact view's windows: per pool only the one closest to empty (the
// limit that binds first), so a multi-pool account stays one short line.
export function compactWindows(p) {
  const out = [];
  const index = new Map();
  for (const w of displayWindows(p)) {
    if (!w.group) { out.push(w); continue; }
    if (!index.has(w.group)) { index.set(w.group, out.length); out.push(w); continue; }
    const i = index.get(w.group);
    if (w.remainingPercent < out[i].remainingPercent) out[i] = w;
  }
  return out;
}

// Width of the full view's tag column: 24px fits "5h"/"30d"; longer pool
// tags ("gem 5h") widen it for that account only, at ~7px a character.
export const tagColumnWidth = (p, windows) =>
  Math.max(24, ...windows.map((w) => Math.ceil(windowTag(p, w).length * 7)));

// A bar's fill as a width; the report's fraction is clamped to 0-100%.
export const fillWidth = (w) => `${Math.round(Math.max(0, Math.min(1, w.barFill)) * 1000) / 10}%`;

// The report's empty-list wording ("(no agent panes open)") as a title.
export const emptyTitle = (message) => message.replace(/^\((.*)\)$/, "$1").replace(/^./, (c) => c.toUpperCase());

export const clock = (ms) => new Date(ms).toTimeString().slice(0, 5);
export const tilde = (path, homeDir) => (path && homeDir && path.startsWith(homeDir) ? "~" + path.slice(homeDir.length) : path ?? "");
export const sourceText = (source, homeDir) => (!source || source === "none" ? "no source" : tilde(source, homeDir));

export function ago(ms, now) {
  const min = Math.max(0, Math.round((now - ms) / 60000));
  if (min < 1) return "just now";
  if (min < 60) return `${min}m ago`;
  const h = Math.floor(min / 60);
  return h < 48 ? `${h}h ago` : `${Math.floor(h / 24)}d ago`;
}

// The open agent panes, in the shape `--panes` takes. `agents` and `panes`
// are herdr-app's agents() and panes() lists. With `spaces` (herdr-app's
// spaces()), only the panes on `machine` are listed (null: this computer):
// usagebar reads one machine's files, so another machine's panes mean nothing
// to it. Ids of a remote machine carry a "<machine>/" prefix that the machine
// itself does not use, so it is dropped.
export function openPanes(agents, panes, spaces, machine) {
  const byPane = new Map(panes.map((p) => [p.pane, p]));
  const here = machine || null;
  const machineOf = new Map((spaces ?? []).map((s) => [s.id, s.machine || null]));
  const prefix = here ? `${here}/` : "";
  return agents.filter((a) => !spaces || (machineOf.get(a.space) ?? null) === here).map((a) => {
    const key = a.program?.key ?? a.app ?? "";
    // The pane share names a pane by its tab (or space and tab number when
    // the tab is unnamed); usagebar adds the short terminal address only to
    // tell two panes of one tab apart.
    const label = /^\d+$/.test(a.tab_name ?? "") ? `${a.space_name} ${a.tab_name}` : a.tab_name || a.space_name;
    const address = prefix && String(a.address).startsWith(prefix) ? String(a.address).slice(prefix.length) : a.address;
    return { paneId: address, agent: AGENT_IDS[key] ?? key, label, cwd: byPane.get(a.pane)?.cwd ?? null };
  }).filter((p) => p.agent);
}

// Where usagebar and its config live. local.json (written by the installer)
// may set `binary`, `configDir` and `machine`. `machine` names the herdr
// machine the agents run on (a space's `machine`), for a window whose own
// computer has no usagebar: Windows, or any desktop that only attaches to a
// remote core. Without it the paths are under this computer's home; with it
// they default to "~/..." and are expanded on that machine.
export function usagePaths(local, homeDir) {
  const machine = local?.machine || null;
  const base = machine ? "~" : homeDir;
  return { binary: `${base}/.local/bin/usagebar`, configDir: `${base}/.config/agent-usage`, ...local, machine };
}

// Run by /bin/sh on the machine: $1 is the config dir, $2 the binary, the
// rest usagebar's arguments. A leading "~/" becomes that machine's home.
const REMOTE_SCRIPT = [
  'expand() { case "$1" in "~/"*) printf "%s" "$HOME/${1#??}" ;; *) printf "%s" "$1" ;; esac; }',
  'config=$(expand "$1"); binary=$(expand "$2"); shift 2',
  'HERDR_PLUGIN_CONFIG_DIR="$config" exec "$binary" "$@"',
].join("\n");

// One usagebar run as herdr-app exec() arguments. Here it is started through
// env, which sets the config dir. On another machine herdr-core starts it
// there; every value travels as its own argument, so nothing needs quoting.
export function usagebarExec(paths, args) {
  if (!paths.machine) {
    return { command: "/usr/bin/env", args: [`HERDR_PLUGIN_CONFIG_DIR=${paths.configDir}`, paths.binary, ...args] };
  }
  return {
    command: "/bin/sh",
    args: ["-c", REMOTE_SCRIPT, "usagebar", paths.configDir, paths.binary, ...args],
    options: { on: paths.machine },
  };
}

// The command that prints a machine's home folder, to shorten its paths to "~".
export const remoteHomeExec = (machine) => ({ command: "/bin/sh", args: ["-c", 'printf "%s" "$HOME"'], options: { on: machine } });

// usagebar has no Windows build: a Windows window can only show a machine's
// usage. Null when the setup can work.
export function unsupportedText(platform, machine) {
  return platform === "windows" && !machine
    ? 'usagebar does not run on Windows: set "machine" in mods/agent-usage/local.json to the machine your agents run on (scripts/herdr-app-install.ps1 does)'
    : null;
}

// Entries shown as rows (a second dir signed into an account already
// listed folds into that row), grouped by family when 2+ share it.
export function groupAccounts(report) {
  // Providers with nothing on this machine (usagebar's inUse) never show.
  const providers = (report?.providers ?? []).filter((p) => p.inUse !== false);
  const alsoIn = new Map();
  for (const p of providers) {
    if (!p.sameAccountAs) continue;
    alsoIn.set(p.sameAccountAs, [...(alsoIn.get(p.sameAccountAs) ?? []), p.profileLabel || p.label]);
  }
  const groups = [];
  for (const p of providers.filter((p) => !p.sameAccountAs)) {
    const last = groups[groups.length - 1];
    const row = { ...p, alsoIn: alsoIn.get(p.providerId) ?? [] };
    if (last && last.family === p.family) last.members.push(row);
    else groups.push({ family: p.family, members: [row] });
  }
  return groups;
}

// A lone account is headed by its provider (a profile label such as
// "codex" is just the account's name and adds nothing on its own).
export function groupName(g) {
  const first = g.members[0];
  return g.members.length > 1 ? first.groupLabel || FAMILIES[g.family]?.name || first.label : FAMILIES[g.family]?.name ?? first.label;
}

export const accountTitle = (p) => p.profileLabel || p.accountLabel || p.label;

// The line right of an account: its login or home, and the dirs sharing it.
export function hint(p, homeDir) {
  const identity = p.family === "claude" || p.identity?.includes("@") ? p.identity : tilde(p.identity, homeDir);
  return [identity, ...p.alsoIn.map((label) => `also ${label}`)].filter(Boolean).join(" · ");
}

export const percentWord = (report) => (report?.limitPercent === "used" ? "used" : "left");

// The per-pane token split line, or null when there is nothing to show.
export function shareLine(p, enabled) {
  const share = enabled ? (p.paneActivity?.panes ?? []) : [];
  if (!share.length) return null;
  return { tag: `${p.paneActivity.tag} share`, text: share.map((s) => `${s.label} ${Math.round(s.sharePercent)}%`).join(" · ") };
}

// Nothing recorded yet is a normal state, not a problem: say when it fills in.
export function noDataText(p, homeDir) {
  const agent = FAMILIES[p.family]?.name ?? p.label;
  return p.home ? `No usage yet · updates when ${agent} runs in ${tilde(p.home, homeDir)}` : "No usage yet";
}

// The source / freshness line under an account.
export function metaText(p, now, homeDir) {
  const stale = p.status === "stale";
  const parts = stale
    ? [`stale ~${p.staleMinutes}m ago`, sourceText(p.source, homeDir)]
    : displayWindows(p).length ? [sourceText(p.source, homeDir), `updated ${ago(p.fetchedAtMs, now)}`] : [sourceText(p.source, homeDir)];
  return parts.join(" · ");
}

// A note split into text and `code` parts: odd entries are code.
export const calloutParts = (note) => note.split("`");

// The one-line account name in the compact view.
export function compactName(p, g) {
  const family = FAMILIES[g.family]?.name ?? p.label;
  return g.members.length > 1 ? `${family} ${accountTitle(p)}` : p.planType ? `${p.label} ${p.planType}` : p.label;
}

// What the compact view says for an account with no window.
export const compactPlaceholder = (p) => (p.status === "needs-login" ? `run ${p.action}` : p.status === "no-data" ? "no usage yet" : "no data");

export const lowCacheText = (report) =>
  "⚠ low cache performance: " + (report?.lowCachePanes ?? []).map((p) => `${p.label} ${p.hitPercent.toFixed(1)}%`).join(", ");

// The title of the empty state.
export function emptyStateTitle(report, error, all) {
  if (!report) return error ? "No data" : "Loading…";
  if (report.emptyMessage) return emptyTitle(report.emptyMessage);
  return all ? "No usage data yet" : "No agent panes open";
}

export function footerText(updatedAt, busy, everyMs) {
  return updatedAt ? `Updated ${clock(updatedAt)} · every ${everyMs / 1000}s` : busy ? "Loading…" : "";
}

// A failed usagebar run as a one-line message. A missing binary reads
// "No such file" from env and "not found" from a machine's sh.
export function errorText(message, binary, homeDir, machine) {
  if (!/No such file|not found/.test(String(message))) return String(message);
  return machine
    ? `usagebar not found at ${tilde(binary, homeDir)} on ${machine}: run scripts/herdr-app-install.sh install-host there`
    : `usagebar not found at ${tilde(binary, homeDir)}: run scripts/herdr-app-install.sh`;
}

// The toasts of `notify --json` as herdr-app notify() arguments. `report` is
// the last collect report (it maps a provider to its family icon).
export function toastNotifications(toasts, report, openCommand) {
  const families = new Map((report?.providers ?? []).map((p) => [p.providerId, p.family]));
  return (toasts ?? []).map((toast) => ({
    title: toast.title,
    body: toast.body,
    level: toast.level,
    icon: FAMILIES[families.get(toast.providerId)]?.icon,
    action: { name: openCommand ?? OPEN_COMMAND },
  }));
}
