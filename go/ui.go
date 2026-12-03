package main

const statusPageHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Codex Quota Warmer</title>
  <style>
    :root { color-scheme: light dark; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; }
    body { margin: 0; background: #f7f8fa; color: #1f2937; }
    main { max-width: 1100px; margin: 0 auto; padding: 28px 18px 48px; }
    h1 { margin: 0; font-size: 28px; } h2 { margin: 0 0 14px; font-size: 18px; }
    .subtitle { color: #5f6b7a; margin: 8px 0 24px; }
    .card { background: #fff; border: 1px solid #e3e7ed; border-radius: 12px; padding: 18px; margin: 16px 0; box-shadow: 0 1px 2px rgba(0,0,0,.03); }
    .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(190px, 1fr)); gap: 12px; }
    .field { display: grid; gap: 6px; } label { font-weight: 600; font-size: 14px; } input, textarea, button { font: inherit; }
    input, textarea { box-sizing: border-box; width: 100%; padding: 9px 10px; border: 1px solid #c9d1dc; border-radius: 7px; background: #fff; color: #1f2937; }
    textarea { min-height: 76px; resize: vertical; } button { padding: 8px 12px; border: 1px solid #2867c8; border-radius: 7px; background: #2867c8; color: #fff; cursor: pointer; }
    button.secondary { background: #fff; color: #24579f; } button.danger { border-color: #b42318; background: #fff; color: #b42318; } button:disabled { opacity: .55; cursor: default; }
    .row { display: flex; gap: 10px; align-items: end; flex-wrap: wrap; } .grow { flex: 1 1 220px; }
    .hint, .muted { color: #657181; font-size: 13px; } .notice { margin-top: 12px; min-height: 20px; } .notice.error { color: #b42318; } .notice.success { color: #027a48; }
    table { width: 100%; border-collapse: collapse; font-size: 14px; } th, td { padding: 10px 8px; border-bottom: 1px solid #e7ebf0; text-align: left; vertical-align: top; } th { color: #5f6b7a; font-weight: 600; }
    code { padding: 2px 4px; background: #f2f4f7; border-radius: 4px; } pre { margin: 0; white-space: pre-wrap; word-break: break-word; }
    .status { font-weight: 600; } .ok { color: #027a48; } .failed { color: #b42318; } .tag { display: inline-block; border-radius: 100px; padding: 2px 8px; background: #eff4ff; color: #175cd3; font-size: 12px; }
    .schedule-row input[type="time"] { width: 130px; } .schedule-row input[type="text"] { width: 180px; }
    @media (prefers-color-scheme: dark) { body { background: #111827; color: #e5e7eb; } .card { background: #182230; border-color: #344054; } input, textarea, button.secondary { background: #101828; color: #e5e7eb; border-color: #475467; } .subtitle, .muted, .hint, th { color: #a6b1c2; } td, th { border-color: #344054; } code { background: #293548; } }
  </style>
</head>
<body>
<main>
  <h1>Codex Quota Warmer</h1>
  <p class="subtitle">Send a daily ping through each enabled Codex account.</p>

  <section class="card">
    <div class="row">
      <div id="notice" class="notice grow" role="status"></div>
      <a id="management-link" href="/management.html" target="_top" hidden>Open Management Center</a>
      <button id="reload" type="button" class="secondary">Reload dashboard</button>
    </div>
  </section>

  <div id="dashboard" hidden>
  <section class="card">
    <div class="row"><h2 class="grow">Status</h2><button id="run-now" type="button" disabled>Run now</button></div>
    <div id="summary" class="grid muted"></div>
    <div style="margin-top:16px"><h3>Next scheduled pings</h3><div id="next-runs" class="muted">No data yet</div></div>
    <div style="margin-top:16px"><h3>Latest results</h3><div id="last-results" class="muted">No data yet</div></div>
  </section>

  <section class="card">
    <h2>Ping settings</h2>
    <div class="grid">
      <div class="field"><label for="model">Model</label><input id="model" type="text" maxlength="256" required></div>
      <div class="field"><label for="timezone">Time zone</label><input id="timezone" type="text" maxlength="128" required placeholder="Europe/Berlin"></div>
      <div class="field"><label for="max-logs">Log entry limit</label><input id="max-logs" type="number" min="1" max="2000"></div>
    </div>
    <div class="field" style="margin-top:12px"><label for="prompt">Ping message</label><textarea id="prompt" maxlength="4096" required></textarea></div>
    <div style="margin-top:20px"><h3>Daily schedule</h3><p class="hint">Times use the time zone above. Each scheduled run starts after a random delay of 1–10 minutes.</p><div id="schedules"></div>
      <div class="row" style="margin-top:12px"><button id="add-schedule" type="button" disabled class="secondary">Add time</button><button id="save-settings" type="button" disabled>Save settings</button></div>
    </div>
  </section>

  <section class="card">
    <div class="row"><h2 class="grow">Activity log</h2><button id="load-logs" type="button" class="secondary">Refresh log</button></div>
    <div id="logs" class="muted">No data yet</div>
  </section>
  </div>
</main>
<script>
(() => {
  const pluginID = "codex-5h-quota-warmer";
  const base = "/v0/management/plugins/" + pluginID;
  const configPath = base + "/config";
  const dashboardAuthStorage = "cli-proxy-auth";
  const dashboardSignIn = "Sign in to the Management Center on this address with Remember password enabled.";
  const elements = {
    notice: document.querySelector("#notice"), dashboard: document.querySelector("#dashboard"),
    managementLink: document.querySelector("#management-link"), reload: document.querySelector("#reload"),
    summary: document.querySelector("#summary"), nextRuns: document.querySelector("#next-runs"), results: document.querySelector("#last-results"),
    model: document.querySelector("#model"), timezone: document.querySelector("#timezone"), prompt: document.querySelector("#prompt"), maxLogs: document.querySelector("#max-logs"),
    schedules: document.querySelector("#schedules"), logs: document.querySelector("#logs"), runNow: document.querySelector("#run-now"),
    addSchedule: document.querySelector("#add-schedule"), save: document.querySelector("#save-settings")
  };
  let configuration = null;
  // Clear keys left by older versions of this plugin only.
  try { sessionStorage.removeItem(pluginID + ".management-key"); } catch (_) {}
  try { localStorage.removeItem(pluginID + ".management-key"); } catch (_) {}

  function managementKey() {
    try {
      if (localStorage.getItem("isLoggedIn") !== "true") return "";
      const stored = localStorage.getItem(dashboardAuthStorage);
      const prefix = "enc::v2::";
      if (!stored || !stored.startsWith(prefix)) return "";
      // The Management Center uses reversible, host-bound obfuscation for remembered sessions.
      const mask = new TextEncoder().encode("cli-proxy-api-webui::secure-storage|" + location.host);
      const bytes = Uint8Array.from(atob(stored.slice(prefix.length)), (byte, index) => byte.charCodeAt(0) ^ mask[index % mask.length]);
      const { state } = JSON.parse(new TextDecoder().decode(bytes));
      if (!state?.rememberPassword || new URL(state.apiBase).origin !== location.origin) return "";
      return typeof state.managementKey === "string" ? state.managementKey.trim() : "";
    } catch (_) { return ""; }
  }
  function signInRequired() {
    elements.dashboard.hidden = true;
    elements.managementLink.hidden = false;
    return new Error(dashboardSignIn);
  }
  function showNotice(text, type) { elements.notice.textContent = text || ""; elements.notice.className = "notice " + (type || ""); }
  function escapeText(value) { return String(value == null ? "" : value); }
  function formatTime(value, timezone) {
    if (!value || String(value).startsWith("0001-01-01")) return "—";
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return escapeText(value);
    const options = timezone && timezone !== "Local" ? { timeZone: timezone, timeZoneName: "short" } : undefined;
    try { return date.toLocaleString(undefined, options); }
    catch (_) { return escapeText(value); }
  }
  async function request(path, options = {}) {
    const key = managementKey();
    if (!key) throw signInRequired();
    const url = new URL(path, location.origin);
    if (url.origin !== location.origin || !url.pathname.startsWith(base + "/")) throw new Error("Invalid plugin request.");
    const headers = new Headers(options.headers || {});
    headers.set("Authorization", "Bearer " + key);
    if (options.body) headers.set("Content-Type", "application/json");
    const response = await fetch(url, { ...options, headers, credentials: "same-origin", redirect: "error", cache: "no-store" });
    if (response.status === 401 || response.status === 403 || managementKey() !== key) throw signInRequired();
    const payload = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(payload.message || payload.error || ("Request failed (HTTP " + response.status + ")"));
    return payload;
  }
  function cell(text) { const node = document.createElement("td"); node.textContent = escapeText(text); return node; }
  function button(text, className, onClick) { const node = document.createElement("button"); node.type = "button"; node.textContent = text; node.className = className || "secondary"; node.addEventListener("click", onClick); return node; }
  function enabledSchedule(schedule) { return schedule.enabled !== false; }
  function renderSchedules() {
    const list = Array.isArray(configuration && configuration.schedules) ? configuration.schedules : [];
    elements.schedules.replaceChildren();
    if (!list.length) { const empty = document.createElement("p"); empty.className = "muted"; empty.textContent = "No times scheduled."; elements.schedules.append(empty); return; }
    list.forEach((schedule, index) => {
      const row = document.createElement("div"); row.className = "row schedule-row"; row.style.marginTop = "8px";
      const id = document.createElement("input"); id.type = "text"; id.value = schedule.id || ""; id.placeholder = "Schedule name"; id.maxLength = 64; id.setAttribute("aria-label", "Schedule name");
      const at = document.createElement("input"); at.type = "time"; at.value = schedule.at || ""; at.setAttribute("aria-label", "Daily ping time");
      const enabled = document.createElement("input"); enabled.type = "checkbox"; enabled.checked = enabledSchedule(schedule);
      id.addEventListener("input", () => { configuration.schedules[index].id = id.value; });
      at.addEventListener("input", () => { configuration.schedules[index].at = at.value; });
      enabled.addEventListener("change", () => { configuration.schedules[index].enabled = enabled.checked; });
      const enabledLabel = document.createElement("label"); enabledLabel.className = "muted"; enabledLabel.append(enabled, document.createTextNode(" Enabled"));
      row.append(id, at, enabledLabel, button("Remove", "danger", () => { configuration.schedules.splice(index, 1); renderSchedules(); }));
      elements.schedules.append(row);
    });
  }
  function fillConfiguration(config) {
    configuration = { ...config, schedules: Array.isArray(config.schedules) ? config.schedules.map(item => ({ ...item })) : [] };
    elements.model.value = configuration.model || "gpt-5.6-luna";
    elements.timezone.value = configuration.timezone || "Asia/Singapore";
    elements.prompt.value = configuration.prompt || "Reply with exactly: quota window activated";
    elements.maxLogs.value = configuration.max_log_entries || 200;
    renderSchedules();
    elements.addSchedule.disabled = false;
    elements.save.disabled = false;
    elements.runNow.disabled = false;
  }
  function renderStatus(status) {
    elements.summary.replaceChildren();
    const fields = [["Status", status.running ? "Running" : "Idle"], ["Model", status.model], ["Time zone", status.timezone], ["Last run", formatTime(status.last_run)], ["Triggered by", status.last_source || "—"], ["Log entries", status.log_count], ["History storage", status.state_error || "OK"]];
    fields.forEach(([label, value]) => { const item = document.createElement("div"); item.innerHTML = "<strong></strong><br>"; item.querySelector("strong").textContent = label; item.append(document.createTextNode(escapeText(value))); elements.summary.append(item); });
    const runs = Array.isArray(status.schedules) ? status.schedules : [];
    elements.nextRuns.replaceChildren();
    if (!runs.length) elements.nextRuns.textContent = "No times scheduled.";
    else runs.forEach(run => { const item = document.createElement("div"); item.textContent = run.id + " · " + formatTime(run.time, status.timezone); elements.nextRuns.append(item); });
    renderResults(status.last_results || []);
  }
  function renderResults(results) {
    elements.results.replaceChildren();
    if (!results.length) { elements.results.textContent = "No results yet."; return; }
    const table = document.createElement("table"), head = document.createElement("thead"), header = document.createElement("tr"); ["Account", "Model", "Result", "HTTP status", "Error"].forEach(value => { const node = document.createElement("th"); node.textContent = value; header.append(node); }); head.append(header); table.append(head);
    const body = document.createElement("tbody"); results.forEach(result => { const row = document.createElement("tr"); row.append(cell(result.label || result.auth_id || ("Account #" + (result.credential_number || "?"))), cell(result.model), cell(result.success ? "OK" : "Failed"), cell(result.status_code || "—"), cell(result.error || "—")); body.append(row); }); table.append(body); elements.results.append(table);
  }
  function renderLogs(entries) {
    elements.logs.replaceChildren();
    if (!entries.length) { elements.logs.textContent = "No log entries yet."; return; }
    const table = document.createElement("table"), head = document.createElement("thead"), header = document.createElement("tr"); ["Time", "Level", "Event", "Message", "Details"].forEach(value => { const node = document.createElement("th"); node.textContent = value; header.append(node); }); head.append(header); table.append(head);
    const body = document.createElement("tbody"); entries.slice().reverse().forEach(entry => { const row = document.createElement("tr"); row.append(cell(formatTime(entry.time)), cell(entry.level), cell(entry.event), cell(entry.message), cell(JSON.stringify(entry.fields || {}))); body.append(row); }); table.append(body); elements.logs.append(table);
  }
  async function loadAll() {
    try {
      elements.reload.disabled = true;
      showNotice("Loading dashboard…");
      const status = await request(base + "/status");
      const [config, logs] = await Promise.all([request(configPath), request(base + "/logs")]);
      renderStatus(status); fillConfiguration(config); renderLogs(logs.logs || []); showNotice("Dashboard loaded.", "success");
      elements.managementLink.hidden = true;
      elements.dashboard.hidden = false;
    } catch (error) { showNotice(error.message, "error"); }
    finally { elements.reload.disabled = false; }
  }
  async function saveSettings() {
    try {
      elements.save.disabled = true;
      const settings = {
        model: elements.model.value.trim(),
        timezone: elements.timezone.value.trim(),
        prompt: elements.prompt.value.trim(),
        max_log_entries: Number(elements.maxLogs.value || 200),
        schedules: configuration.schedules.map(schedule => ({ ...schedule, id: schedule.id.trim() }))
      };
      validateSettings(settings);
      await request(configPath, { method: "PATCH", body: JSON.stringify(settings) });
      showNotice("Settings saved.", "success");
      window.setTimeout(refreshStatus, 800);
    } catch (error) { showNotice(error.message, "error"); }
    finally { elements.save.disabled = false; }
  }
  function validateSettings(settings) {
    const size = value => new TextEncoder().encode(value).length;
    if (!settings.model || size(settings.model) > 256) throw new Error("Enter a model name up to 256 bytes.");
    if (!settings.prompt || size(settings.prompt) > 4096) throw new Error("Enter a ping message up to 4096 bytes.");
    if (!settings.timezone || size(settings.timezone) > 128) throw new Error("Enter an IANA time zone such as Europe/Berlin.");
    if (settings.timezone !== "Local") {
      try { new Intl.DateTimeFormat(undefined, { timeZone: settings.timezone }); }
      catch (_) { throw new Error("Enter an IANA time zone such as Europe/Berlin."); }
    }
    if (!Number.isInteger(settings.max_log_entries) || settings.max_log_entries < 1 || settings.max_log_entries > 2000) {
      throw new Error("Enter a log entry limit from 1 to 2000.");
    }
    if (settings.schedules.length > 48) throw new Error("You can save up to 48 schedule rows.");
    const names = new Set();
    const times = new Set();
    for (const schedule of settings.schedules) {
      if (!schedule.id || size(schedule.id) > 64 || names.has(schedule.id)) throw new Error("Give each schedule a unique name of up to 64 bytes.");
      names.add(schedule.id);
      if (!/^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(schedule.at)) throw new Error("Choose a time for each schedule.");
      if (enabledSchedule(schedule)) {
        if (times.has(schedule.at)) throw new Error("Choose a different time for each enabled schedule.");
        times.add(schedule.at);
      }
    }
  }
  async function refreshStatus() {
    try { renderStatus(await request(base + "/status")); }
    catch (error) { showNotice(error.message, "error"); }
  }
  async function runNow() {
    try { elements.runNow.disabled = true; showNotice("Sending pings…"); const payload = await request(base + "/run", { method: "POST", body: "{}" }); renderResults(payload.results || []); renderStatus(payload.status || {}); showNotice("Ping run complete.", "success"); await loadLogs(); } catch (error) { showNotice(error.message, "error"); } finally { elements.runNow.disabled = false; }
  }
  async function loadLogs() { try { const payload = await request(base + "/logs"); renderLogs(payload.logs || []); } catch (error) { showNotice(error.message, "error"); } }
  elements.reload.addEventListener("click", loadAll); document.querySelector("#run-now").addEventListener("click", runNow); document.querySelector("#save-settings").addEventListener("click", saveSettings); document.querySelector("#load-logs").addEventListener("click", loadLogs);
  elements.addSchedule.addEventListener("click", () => {
    if (configuration.schedules.length >= 48) {
      showNotice("You can save up to 48 schedule rows.", "error");
      return;
    }
    let number = configuration.schedules.length + 1;
    while (configuration.schedules.some(schedule => schedule.id === "Daily " + number)) number++;
    configuration.schedules.push({ id: "Daily " + number, at: "", enabled: true });
    renderSchedules();
    elements.schedules.lastElementChild.querySelector('input[type="time"]').focus();
  });
  window.addEventListener("storage", event => {
    if ((event.key === null || event.key === "isLoggedIn" || event.key === dashboardAuthStorage) && !managementKey()) {
      showNotice(signInRequired().message, "error");
    }
  });
  loadAll();
})();
</script>
</body>
</html>`
