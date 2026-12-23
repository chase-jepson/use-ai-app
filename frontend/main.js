// All rendering builds DOM nodes with textContent — no innerHTML with data.

let snapshot = null;

function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function stateClass(percent) {
  if (percent >= 90) return "state-critical";
  if (percent >= 75) return "state-warning";
  return "state-ok";
}

function countdown(iso) {
  const target = new Date(iso).getTime();
  if (Number.isNaN(target)) return "";
  const ms = target - Date.now();
  if (ms <= 0) return "";
  const totalMinutes = Math.floor(ms / 60000);
  const days = Math.floor(totalMinutes / 1440);
  const hours = Math.floor((totalMinutes % 1440) / 60);
  const minutes = totalMinutes % 60;
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
}

// clockTime is "2:14 PM", with the date in front if that is not today.
function clockTime(iso) {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return "";
  const time = at.toLocaleTimeString("en-US", { hour: "numeric", minute: "2-digit" });
  if (at.toDateString() === new Date().toDateString()) return time;
  return `${at.toLocaleDateString("en-US", { month: "short", day: "numeric" })}, ${time}`;
}

// hasEnded: the limit has reset since its percentage was measured, so the
// percentage says nothing about now. Checked here too, because a card can stay
// on screen past the reset time.
function hasEnded(win) {
  return win.ended || new Date(win.resetsAt).getTime() <= Date.now();
}

// Abbreviate a token count: 5101555766 -> "5.1b", 1237000 -> "1.24m",
// 947200 -> "947k".
function formatTokens(tokens) {
  if (!tokens || tokens <= 0) return "";
  const trim = (n, digits) => n.toFixed(digits).replace(/\.?0+$/, "");
  if (tokens >= 1e9) return `${trim(tokens / 1e9, 1)}b`;
  if (tokens >= 1e6) return `${trim(tokens / 1e6, 2)}m`;
  if (tokens >= 1000) return `${Math.round(tokens / 1000)}k`;
  return String(tokens);
}

// --- Themes ---
// "coral-dark" is the stylesheet's own values (null = remove overrides).
// Other palettes come from the Landrace Ops theme reference.
const THEMES = {
  "coral-dark": null,
  // Aurora Dark: the two bright accents share the stage — orange leads
  // (chips, buttons, today's spark bar), mint fills the usage bars.
  "aurora-dark": {
    "--bg": "#0d0f17",
    "--card": "#21242c",
    "--card-border": "rgba(255,255,255,0.09)",
    "--text": "#f1f3f8",
    "--muted": "#8890a5",
    "--accent": "#ff7a1a",
    "--ok": "#4dffbb",
    "--warning": "#f5a124",
    "--critical": "#ef4444",
    "--track": "#2a2e38",
    "--overlay": "rgba(13,15,23,0.92)",
    "--accent-contrast": "#0d0f17",
  },
  // Harbor Light: navy leads on cool paper, forest green fills the bars.
  "harbor-light": {
    "--bg": "#f7f8fb",
    "--card": "#eef1f6",
    "--card-border": "rgba(16,28,56,0.12)",
    "--text": "#0f1a33",
    "--muted": "#4b5875",
    "--accent": "#1e3a8a",
    "--ok": "#1f5d3a",
    "--warning": "#9a5210",
    "--critical": "#b91c1c",
    "--track": "#d5dbe6",
    "--overlay": "rgba(255,255,255,0.9)",
    "--accent-contrast": "#ffffff",
  },
};

const THEME_VARS = [
  "--bg", "--card", "--card-border", "--text", "--muted", "--accent",
  "--ok", "--warning", "--critical", "--track", "--overlay", "--accent-contrast",
];

let currentTheme = "coral-dark";

function applyTheme(name) {
  const theme = THEMES[name] !== undefined ? name : "coral-dark";
  if (theme === currentTheme) return;
  currentTheme = theme;

  const root = document.documentElement.style;
  const values = THEMES[theme];
  for (const varName of THEME_VARS) {
    if (values && values[varName]) {
      root.setProperty(varName, values[varName]);
    } else {
      root.removeProperty(varName);
    }
  }
}

const DEFAULT_DISPLAY = {
  session: true,
  weekly: true,
  modelWeekly: true,
  tokens: true,
  mix: true,
  sparkline: true,
  status: true,
};

function displayConfig() {
  return snapshot && snapshot.display ? snapshot.display : DEFAULT_DISPLAY;
}

function windowRow(name, win) {
  const ended = hasEnded(win);
  const row = el("div", `window-row ${ended ? "state-ended" : stateClass(win.percent)}`);

  const top = el("div", "row-top");
  top.appendChild(el("span", "window-name", name));
  const right = el("span", "row-values");
  if (!ended) {
    if (displayConfig().tokens && (win.tokensIn || win.tokensOut)) {
      const pair = `${formatTokens(win.tokensIn) || "0"} / ${formatTokens(win.tokensOut) || "0"}`;
      right.appendChild(el("span", "tokens", pair));
      right.appendChild(el("span", "value-sep", "|"));
    }
    right.appendChild(el("span", "percent", `${win.percent}%`));
  }
  top.appendChild(right);
  row.appendChild(top);

  const bar = el("div", "bar");
  const fill = el("div", "bar-fill");
  fill.style.width = ended ? "0" : `${Math.min(win.percent, 100)}%`;
  bar.appendChild(fill);
  row.appendChild(bar);

  row.appendChild(el("div", "resets", ended ? endedText(win) : ageText(win)));
  return row;
}

// asOfText is "as of 2:14 PM", or "as of about …" when the source gave no time.
function asOfText(win) {
  const measured = clockTime(win.asOf);
  if (!measured) return "";
  return `as of ${win.asOfEstimated ? "about " : ""}${measured}`;
}

function endedText(win) {
  return `reset at ${clockTime(win.resetsAt)} · no newer numbers yet`;
}

function ageText(win) {
  const parts = [];
  const remaining = countdown(win.resetsAt);
  if (remaining) parts.push(`resets in ${remaining}`);
  const measured = asOfText(win);
  if (measured) parts.push(measured);
  return parts.join(" · ");
}

function collapsedSet() {
  return new Set((snapshot && snapshot.collapsed) || []);
}

function toggleCollapsed(id, nowCollapsed) {
  // Optimistic local update so the click feels instant; the backend echoes a
  // fresh snapshot which becomes the source of truth.
  if (snapshot) {
    const next = new Set(snapshot.collapsed || []);
    if (nowCollapsed) next.add(id);
    else next.delete(id);
    snapshot = { ...snapshot, collapsed: [...next] };
    render();
  }
  if (!window.go) return;
  window.go.main.App.SetCollapsed(id, nowCollapsed).catch((err) => {
    // Undo just this toggle, on whatever snapshot is current now. Restoring a
    // snapshot captured before the click would also discard any usage
    // refresh that landed while the save was in flight (refreshLoop's
    // interval can be well under 60s near a window reset, and a token-scan
    // completion or SetCollapsed's own echo can land here too) — that would
    // silently roll the UI back to stale percentages, not just stale
    // collapse state.
    console.error("SetCollapsed failed:", err);
    if (!snapshot) return;
    const next = new Set(snapshot.collapsed || []);
    if (nowCollapsed) next.delete(id);
    else next.add(id);
    snapshot = { ...snapshot, collapsed: [...next] };
    render();
  });
}

// summaryLine condenses a collapsed card to "S 12% · W 34% · as of 2:14 PM". If
// the two numbers differ in age, each gets its own.
function summaryLine(account) {
  const windows = [["S", account.session], ["W", account.weekly]].filter(([, win]) => win);
  const current = windows.filter(([, win]) => !hasEnded(win));
  if (current.length === 0) return windows.length > 0 ? "reset since · no newer numbers yet" : "";

  const numbers = current.map(([letter, win]) => `${letter} ${win.percent}%`);
  const ages = current.map(([, win]) => asOfText(win));
  if (ages.every((age) => age === ages[0])) return [...numbers, ages[0]].filter(Boolean).join(" · ");
  return numbers.map((number, i) => `${number} ${ages[i]}`.trim()).join(" · ");
}

function accountCard(account, collapsed) {
  const card = el("div", collapsed ? "card collapsed" : "card");

  const header = el("div", "card-header clickable");
  header.appendChild(el("span", "caret", collapsed ? "▸" : "▾"));
  header.appendChild(el("span", "account-label", account.label));
  if (account.plan) header.appendChild(el("span", "plan-chip", account.plan));
  if (!account.ok) {
    header.appendChild(el("span", "badge error", "error"));
  } else if (account.stale) {
    header.appendChild(el("span", "badge stale", "stale"));
  }
  if (account.duplicate) {
    header.appendChild(el("span", "badge duplicate", "duplicate"));
  }
  header.addEventListener("click", () => toggleCollapsed(account.id, !collapsed));
  card.appendChild(header);

  if (collapsed) {
    // A collapsed card must still signal trouble, so the error line stays.
    const summary = summaryLine(account);
    if (summary) card.appendChild(el("div", "card-summary", summary));
    if (!summary && account.notice) card.appendChild(el("div", "card-summary", "no numbers yet"));
    if (!account.ok && account.error) {
      card.appendChild(el("div", "card-error", account.error));
    }
    return card;
  }

  if (account.notice) card.appendChild(el("div", "card-notice", account.notice));

  const display = displayConfig();
  if (display.session && account.session) {
    card.appendChild(windowRow("Session", account.session));
  }
  if (display.weekly && account.weekly) {
    card.appendChild(windowRow("Weekly · all models", account.weekly));
  }
  if (display.mix && account.weeklyMix && account.weeklyMix.length > 0) {
    const mix = account.weeklyMix
      .map((entry) => `${formatTokens(entry.tokens)} ${entry.family}`)
      .join(" · ");
    card.appendChild(el("div", "mix-line", mix));
  }
  if (display.modelWeekly && account.weeklyModel) {
    card.appendChild(windowRow(`Weekly · ${account.weeklyModelName || "model"}`, account.weeklyModel));
  }
  if (display.sparkline && account.spark && account.spark.some((v) => v > 0)) {
    card.appendChild(sparkline(account.spark));
  }

  if (!account.ok && account.error) {
    card.appendChild(el("div", "card-error", account.error));
  }
  return card;
}

// sparkline renders 7 daily-usage bars, oldest first; heights scale to the
// busiest day and the rightmost (today) bar is accented.
function sparkline(days) {
  const max = Math.max(...days);
  const wrap = el("div", "spark");
  for (const value of days) {
    const bar = el("span", "spark-bar");
    bar.style.height = `${max ? Math.max(2, Math.round((value / max) * 14)) : 2}px`;
    wrap.appendChild(bar);
  }
  return wrap;
}

function relativeTime(iso) {
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return "";
  const minutes = Math.floor((Date.now() - then) / 60000);
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  return `${Math.floor(hours / 24)}d ago`;
}

function statusLine(status) {
  const row = el("div", `status-line state-${status.level || "ok"}`);
  row.appendChild(el("span", "status-dot", "●"));

  const text = el("div", "status-text");
  const headline = status.incident ? status.incident.name : status.description;
  text.appendChild(el("span", "status-headline", `${status.label}: ${headline}`));

  if (status.incident) {
    const parts = [];
    if (status.incident.status) parts.push(status.incident.status);
    if (status.incident.updatedAt) parts.push(relativeTime(status.incident.updatedAt));
    if (parts.length) text.appendChild(el("span", "status-detail", parts.join(" · ")));
  } else if (status.stale) {
    text.appendChild(el("span", "status-detail", "stale"));
  }

  row.appendChild(text);
  return row;
}

const PROVIDER_LABELS = { claude: "Claude", codex: "Codex" };
const PROVIDER_ORDER = ["claude", "codex"];

function render() {
  if (snapshot) applyTheme(snapshot.theme);

  const main = document.getElementById("accounts");
  main.replaceChildren();

  if (!snapshot) {
    main.appendChild(el("div", "empty-state", "Loading…"));
    syncWindowSize();
    return;
  }
  const accounts = snapshot.accounts || [];
  if (accounts.length === 0) {
    main.appendChild(el("div", "empty-state", "No accounts configured"));
    syncWindowSize();
    return;
  }

  const display = displayConfig();
  const statuses = snapshot.status || [];

  for (const provider of PROVIDER_ORDER) {
    const group = accounts.filter((a) => (a.provider || "claude") === provider);
    const status = statuses.find((s) => s.provider === provider);
    if (group.length === 0) continue;

    const collapsed = collapsedSet();
    const sectionID = `${provider}:`;
    const sectionCollapsed = collapsed.has(sectionID);

    const section = el("div", "provider-section");
    const head = el("div", "provider-header clickable");
    head.appendChild(el("span", "caret", sectionCollapsed ? "▸" : "▾"));
    head.appendChild(el("span", null, PROVIDER_LABELS[provider] || provider));
    head.addEventListener("click", () => toggleCollapsed(sectionID, !sectionCollapsed));
    section.appendChild(head);

    if (!sectionCollapsed) {
      for (const account of group) {
        section.appendChild(accountCard(account, collapsed.has(account.id)));
      }
      if (display.status && status) section.appendChild(statusLine(status));
    }
    main.appendChild(section);
  }

  syncWindowSize();
}

// --- Window sizing: the frameless window hugs the content ---

const WINDOW_WIDTH = 300;
const SETTINGS_HEIGHT = 740;
let lastHeight = 0;

function syncWindowSize() {
  if (!window.runtime || !window.runtime.WindowSetSize) return;

  const settingsOpen = !document.getElementById("settings").hidden;
  const height = settingsOpen
    ? SETTINGS_HEIGHT
    : Math.max(100, document.getElementById("shell").offsetHeight);

  if (Math.abs(height - lastHeight) > 2) {
    lastHeight = height;
    window.runtime.WindowSetSize(WINDOW_WIDTH, height);
  }
}

function bindBackend() {
  if (!window.go || !window.runtime) {
    setTimeout(bindBackend, 100);
    return;
  }

  window.runtime.EventsOn("usage", (s) => {
    snapshot = s;
    render();
  });

  // The first backend refresh may finish before this page subscribes, so poll
  // until the first snapshot lands.
  const warmup = setInterval(() => {
    if (snapshot) {
      clearInterval(warmup);
      return;
    }
    window.go.main.App.GetUsage().then((s) => {
      if (s && s.accounts && s.accounts.length > 0) {
        snapshot = s;
        render();
      }
    });
  }, 1000);

  window.runtime.EventsOn("open-settings", openSettings);
  document.getElementById("settings-cancel").addEventListener("click", closeSettings);
  document.getElementById("settings-save").addEventListener("click", saveSettings);
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !document.getElementById("settings").hidden) {
      closeSettings();
    }
  });
}

// --- Settings panel ---

let editingConfig = null;

function openSettings() {
  Promise.all([
    window.go.main.App.GetConfig(),
    window.go.main.App.GetLaunchAtLogin(),
  ]).then(([cfg, launchAtLogin]) => {
    editingConfig = cfg;
    document.getElementById("set-poll").value = cfg.pollSeconds;
    document.getElementById("set-alert-session").checked = cfg.alerts.session;
    document.getElementById("set-alert-weekly").checked = cfg.alerts.weekly;
    document.getElementById("set-thresholds").value = (cfg.alerts.thresholds || []).join(", ");
    const quiet = cfg.alerts.quietHours || {};
    document.getElementById("set-quiet-enabled").checked = !!quiet.enabled;
    document.getElementById("set-quiet-start").value = quiet.start || "23:00";
    document.getElementById("set-quiet-end").value = quiet.end || "08:00";
    document.getElementById("set-login-launch").checked = launchAtLogin;
    document.getElementById("set-start-hidden").checked = !!cfg.startHidden;
    document.getElementById("set-theme").value =
      THEMES[cfg.theme] !== undefined ? cfg.theme : "coral-dark";
    const display = cfg.display || DEFAULT_DISPLAY;
    document.getElementById("set-show-session").checked = display.session;
    document.getElementById("set-show-weekly").checked = display.weekly;
    document.getElementById("set-show-model-weekly").checked = display.modelWeekly;
    document.getElementById("set-show-tokens").checked = display.tokens;
    document.getElementById("set-show-mix").checked = display.mix;
    document.getElementById("set-show-sparkline").checked = display.sparkline;
    document.getElementById("set-show-status").checked = display.status !== false;
    showSettingsError("");
    document.getElementById("settings").hidden = false;
    syncWindowSize();
  });
}

function closeSettings() {
  document.getElementById("settings").hidden = true;
  editingConfig = null;
  syncWindowSize();
}

function showSettingsError(message) {
  const node = document.getElementById("settings-error");
  node.textContent = message;
  node.hidden = message === "";
}

function parseList(value) {
  return value
    .split(",")
    .map((s) => s.trim())
    .filter((s) => s.length > 0);
}

function saveSettings() {
  if (!editingConfig) return;

  const thresholds = parseList(document.getElementById("set-thresholds").value).map(Number);
  if (thresholds.some(Number.isNaN)) {
    showSettingsError("Thresholds must be numbers, e.g. 75, 90");
    return;
  }

  const cfg = {
    ...editingConfig,
    pollSeconds: Number(document.getElementById("set-poll").value),
    startHidden: document.getElementById("set-start-hidden").checked,
    theme: document.getElementById("set-theme").value,
    display: {
      session: document.getElementById("set-show-session").checked,
      weekly: document.getElementById("set-show-weekly").checked,
      modelWeekly: document.getElementById("set-show-model-weekly").checked,
      tokens: document.getElementById("set-show-tokens").checked,
      mix: document.getElementById("set-show-mix").checked,
      sparkline: document.getElementById("set-show-sparkline").checked,
      status: document.getElementById("set-show-status").checked,
    },
    alerts: {
      session: document.getElementById("set-alert-session").checked,
      weekly: document.getElementById("set-alert-weekly").checked,
      thresholds,
      quietHours: {
        enabled: document.getElementById("set-quiet-enabled").checked,
        start: document.getElementById("set-quiet-start").value,
        end: document.getElementById("set-quiet-end").value,
      },
    },
  };

  const launchAtLogin = document.getElementById("set-login-launch").checked;
  window.go.main.App.SaveConfig(cfg)
    .then(() => window.go.main.App.SetLaunchAtLogin(launchAtLogin))
    .then(closeSettings)
    .catch((err) => {
      showSettingsError(String(err));
    });
}

document.addEventListener("DOMContentLoaded", () => {
  bindBackend();
  // Countdown labels tick locally; data refreshes arrive as events.
  setInterval(render, 1000);
});
