(() => {
  "use strict";

  const app = document.getElementById("app");
  const modal = document.getElementById("modal");
  const toast = document.getElementById("toast");
  const state = {
    timer: 0,
    toastTimer: 0,
    dashboard: { issues: [], filter: "", deviceType: "all", showMaintenance: true, sort: "age", direction: "desc", pageSizes: { unacknowledged: 16, acknowledged: 16 }, pages: {} },
    rooms: { list: [], filter: "", onlyMaintenance: false },
    room: { id: "", issue: null, maintenance: {}, issueTypes: {}, alertSort: "start", alertDirection: "desc" },
    commands: []
  };

  const esc = value => String(value ?? "").replace(/[&<>"']/g, char => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
  const toDate = value => value ? new Date(value) : null;
  const alertDeviceType = alert => {
    const deviceID = String(alert?.device?.id || alert?.device?.name || "");
    const suffix = deviceID.split("-").pop();
    return suffix.match(/^([A-Za-z]+)\d*$/)?.[1].toUpperCase() || "OTHER";
  };
  const dateText = (value, options = {}) => {
    const date = toDate(value);
    return date && !Number.isNaN(date.getTime()) ? new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short", ...options }).format(date) : "—";
  };
  const localInputDate = value => {
    const date = toDate(value);
    if (!date || Number.isNaN(date.getTime())) return "";
    const shifted = new Date(date.getTime() - date.getTimezoneOffset() * 60000);
    return shifted.toISOString().slice(0, 16);
  };
  const isInMaintenance = item => {
    const now = Date.now();
    return Boolean(item?.maintenanceStart && item?.maintenanceEnd && now >= new Date(item.maintenanceStart).getTime() && now <= new Date(item.maintenanceEnd).getTime());
  };
  const activeAlerts = issue => Object.values(issue?.alerts || {}).filter(alert => !alert.end);
  const dashboardActiveAlerts = issue => activeAlerts(issue).filter(alert =>
    state.dashboard.deviceType === "all" || alertDeviceType(alert) === state.dashboard.deviceType);
  const latestActiveAlertStart = issue => dashboardActiveAlerts(issue)
    .map(alert => toDate(alert.start))
    .filter(date => date && !Number.isNaN(date.getTime()))
    .reduce((latest, date) => !latest || date > latest ? date : latest, null);
  const issueAge = issue => {
    const start = latestActiveAlertStart(issue) || toDate(issue?.start);
    if (!start) return "—";
    const seconds = Math.max(0, Math.floor((Date.now() - start.getTime()) / 1000));
    if (seconds < 60) return `${seconds}s ago`;
    if (seconds < 3600) return `${Math.floor(seconds / 60)}m ago`;
    if (seconds < 86400) return `${Math.floor(seconds / 3600)}h ${Math.floor(seconds % 3600 / 60)}m ago`;
    return `${Math.floor(seconds / 86400)}d ${Math.floor(seconds % 86400 / 3600)}h ago`;
  };

  async function request(path, options = {}) {
    const headers = new Headers(options.headers || {});
    if (options.body && !headers.has("Content-Type")) headers.set("Content-Type", "application/json");
    const response = await fetch(path, { credentials: "same-origin", ...options, headers });
    if (response.status === 204) return null;
    const text = await response.text();
    let data = text;
    if (text && (response.headers.get("content-type") || "").includes("json")) {
      try { data = JSON.parse(text); } catch (_) { /* return the response text */ }
    }
    if (!response.ok) {
      const message = typeof data === "string" ? data : (data?.error || response.statusText);
      const error = new Error(message || `Request failed (${response.status})`);
      error.status = response.status;
      throw error;
    }
    return data;
  }

  function showToast(message, isError = false) {
    toast.textContent = message || "";
    toast.classList.toggle("error", isError);
    toast.classList.add("visible");
    clearTimeout(state.toastTimer);
    state.toastTimer = window.setTimeout(() => toast.classList.remove("visible"), 5000);
  }

  function decodeUser() {
    const entry = document.cookie.split(";").map(part => part.trim()).find(part => part.startsWith("smee="));
    if (!entry) return "";
    try {
      const token = decodeURIComponent(entry.slice(5));
      const part = token.split(".")[1];
      const payload = JSON.parse(decodeURIComponent(Array.from(atob(part.replace(/-/g, "+").replace(/_/g, "/"))).map(char => `%${char.charCodeAt(0).toString(16).padStart(2, "0")}`).join("")));
      return payload.user || "";
    } catch (_) {
      return "";
    }
  }

  function shell(route) {
    document.getElementById("user-name").textContent = decodeUser();
    for (const link of document.querySelectorAll("[data-nav]")) {
      const active = route === link.dataset.nav || (route === "room" && link.dataset.nav === "rooms");
      link.classList.toggle("active", active);
      if (active) link.setAttribute("aria-current", "page"); else link.removeAttribute("aria-current");
    }
  }

  function navigate(path) {
    if (path !== location.pathname) history.pushState({}, "", path);
    renderRoute();
  }

  function stopTimer() {
    clearInterval(state.timer);
    state.timer = 0;
  }

  function renderRoute() {
    stopTimer();
    document.getElementById("user-dropdown").hidden = true;
    const path = decodeURI(location.pathname).replace(/\/$/, "") || "/";
    if (path === "/logout") {
      document.cookie = "smee=; Max-Age=0; path=/";
      location.href = "https://api.byu.edu/logout";
      return;
    }
    if (path === "/" || path === "/dashboard") return renderDashboard();
    if (path === "/rooms") return renderRooms();
    if (path.startsWith("/rooms/")) return renderRoom(decodeURIComponent(path.slice("/rooms/".length)));
    if (path === "/commands") return renderCommands();
    shell("");
    app.innerHTML = `<section class="page"><div class="error-banner">Page not found.</div><a href="/dashboard" data-link>Return to Dashboard</a></section>`;
  }

  function pageHeading(title, detail = "") {
    return `<div class="page-heading"><div><h1>${esc(title)}</h1>${detail ? `<p>${esc(detail)}</p>` : ""}</div></div>`;
  }

  function activeCount(issue) { return dashboardActiveAlerts(issue).length; }
  function oldEnoughToShow(issue) {
    return dashboardActiveAlerts(issue).some(alert => Date.now() - new Date(alert.start).getTime() >= 120000);
  }
  function issueSearchText(issue) {
    const values = [issue?.room?.id, issue?.room?.name];
    for (const alert of Object.values(issue?.alerts || {})) {
      if (state.dashboard.deviceType !== "all" && alertDeviceType(alert) !== state.dashboard.deviceType) continue;
      values.push(alert.device?.id, alert.device?.name, alert.type);
    }
    return values.join(" ").toLowerCase();
  }
  function matchesDashboard(issue) {
    if (!state.dashboard.showMaintenance && isInMaintenance(issue)) return false;
    if (!oldEnoughToShow(issue)) return false;
    const term = state.dashboard.filter.trim().toLowerCase();
    if (!term) return true;
    const data = issueSearchText(issue);
    if (term.startsWith("-")) return !data.includes(term.slice(1).trim());
    return term.split(/\s+/).every(word => data.includes(word));
  }
  function compare(a, b, key) {
    let left, right;
    if (key === "room") { left = a.room?.name || a.room?.id || ""; right = b.room?.name || b.room?.id || ""; }
    else if (key === "count") { left = activeCount(a); right = activeCount(b); }
    else {
      left = (latestActiveAlertStart(a) || toDate(a.start) || new Date(0)).getTime();
      right = (latestActiveAlertStart(b) || toDate(b.start) || new Date(0)).getTime();
    }
    if (left < right) return -1;
    if (left > right) return 1;
    return 0;
  }
  function sortIndicator(key) {
    if (state.dashboard.sort !== key) return "";
    return state.dashboard.direction === "asc" ? " ↑" : " ↓";
  }
  function maintenanceCell(issue) {
    return isInMaintenance(issue) ? `<span class="maintenance-tag">Until ${esc(dateText(issue.maintenanceEnd))}</span>` : "";
  }
  function alertOverview(issue) {
    const grouped = new Map();
    for (const alert of dashboardActiveAlerts(issue)) {
      const label = alert.device?.name || alert.device?.id || "Unknown device";
      const name = label.split("-").length === 3 ? label.split("-")[2] : label;
      if (!grouped.has(alert.type)) grouped.set(alert.type, []);
      grouped.get(alert.type).push(name);
    }
    return [...grouped.entries()].map(([type, names]) => `${type} (${names.join(", ")})`).join(", ") || "No active alerts";
  }
  function firstIncident(issue) {
    return Object.values(issue?.incidents || {})[0] || null;
  }
  function incidentCell(issue) {
    const incident = firstIncident(issue);
    if (!incident) return `<button class="text-button" data-action="create-incident" data-id="${esc(issue.id)}">Create</button><button class="text-button" data-action="link-incident" data-id="${esc(issue.id)}">Link</button>`;
    const href = `https://support.byu.edu/nav_to.do?uri=task.do?sys_id=${encodeURIComponent(incident.id)}`;
    return `<a href="${esc(href)}" target="_blank" rel="noopener noreferrer">${esc(incident.name || "Incident")}</a>`;
  }

  function renderDashboard() {
    shell("dashboard");
    app.innerHTML = `<section class="page">${pageHeading("Dashboard", "Current room issues and alerts")}
      <div class="totals" id="dashboard-totals"><span class="loading">Loading issues…</span></div>
      <section class="building-summary" id="building-summary" aria-labelledby="building-summary-title"></section>
      <div class="toolbar-row"><input class="search-input" id="dashboard-filter" type="search" placeholder="Filter by room, device, or alert type" aria-label="Filter issues">
      <label class="device-type-field" for="device-type-filter">Device type <select id="device-type-filter" class="device-type-select"></select></label>
      <span class="spacer"></span><label class="check-field"><input id="show-maintenance" type="checkbox" checked> Show maintenance</label></div>
      <h2 class="subheading">Unacknowledged Issues</h2><div id="unacknowledged-table"></div>
      <h2 class="subheading">Acknowledged Issues</h2><div id="acknowledged-table"></div>
    </section>`;
    state.dashboard.filter = "";
    state.dashboard.deviceType = "all";
    state.dashboard.showMaintenance = true;
    const filter = document.getElementById("dashboard-filter");
    filter.addEventListener("input", () => { state.dashboard.filter = filter.value; state.dashboard.pages = {}; renderDashboardTables(); });
    document.getElementById("device-type-filter").addEventListener("change", event => {
      state.dashboard.deviceType = event.target.value;
      state.dashboard.pages = {};
      renderDashboardTables();
    });
    document.getElementById("show-maintenance").addEventListener("change", event => {
      state.dashboard.showMaintenance = event.target.checked;
      state.dashboard.pages = {};
      renderDashboardTables();
    });
    refreshDashboard(true);
    state.timer = window.setInterval(() => refreshDashboard(false), 10000);
  }

  async function refreshDashboard(initial) {
    try {
      const issues = await request("/api/v1/issues");
      state.dashboard.issues = Array.isArray(issues) ? issues : [];
      renderDashboardTables();
    } catch (error) {
      if (initial || !document.querySelector("#dashboard-error")) {
        document.getElementById("dashboard-totals").innerHTML = `<div class="error-banner" id="dashboard-error">Unable to load issues: ${esc(error.message)}</div>`;
      }
    }
  }

  function tableRows(issues, unacknowledged) {
    if (!issues.length) return `<tr><td class="empty-state" colspan="${unacknowledged ? 6 : 7}">${unacknowledged ? "No unacknowledged issues" : "No acknowledged issues"}</td></tr>`;
    return issues.map(issue => `<tr>
      <td class="room-column"><a class="table-link" href="/rooms/${encodeURIComponent(issue.room?.id || "")}" data-link>${esc(issue.room?.name || issue.room?.id || "Unknown room")}</a></td>
      <td class="maintenance-column">${maintenanceCell(issue)}</td>
      <td class="count-column">${activeCount(issue)}</td><td class="alerts-column">${esc(alertOverview(issue))}</td>
      <td class="age-column">${esc(issueAge(issue))}</td>
      ${unacknowledged ? `<td class="actions-column"><button class="button-success button-small" data-action="acknowledge" data-id="${esc(issue.id)}">Acknowledge</button></td>` : `<td class="incident-column">${incidentCell(issue)}</td><td class="status-column">${issue.status ? `<span class="status-chip">${esc(issue.status)}</span>` : ""}</td>`}
      </tr>`).join("");
  }

  function renderOneIssueTable(containerID, issues, unacknowledged) {
    const pageKey = unacknowledged ? "unacknowledged" : "acknowledged";
    const pageSize = state.dashboard.pageSizes[pageKey];
    const filtered = issues.filter(matchesDashboard).sort((a, b) => compare(a, b, state.dashboard.sort) * (state.dashboard.direction === "asc" ? 1 : -1));
    const pageCount = Math.max(1, Math.ceil(filtered.length / pageSize));
    const page = Math.min(state.dashboard.pages[pageKey] || 0, pageCount - 1);
    state.dashboard.pages[pageKey] = page;
    const rows = filtered.slice(page * pageSize, (page + 1) * pageSize);
    const cols = unacknowledged
      ? `<th class="room-column sortable" data-sort="room">Room${sortIndicator("room")}</th><th class="maintenance-column">Maintenance</th><th class="count-column sortable" data-sort="count">Active Alerts${sortIndicator("count")}</th><th>Alerts</th><th class="age-column sortable" data-sort="age">Latest Alert Age${sortIndicator("age")}</th><th class="actions-column">Acknowledge</th>`
      : `<th class="room-column sortable" data-sort="room">Room${sortIndicator("room")}</th><th class="maintenance-column">Maintenance</th><th class="count-column sortable" data-sort="count">Active Alerts${sortIndicator("count")}</th><th>Alerts</th><th class="age-column sortable" data-sort="age">Latest Alert Age${sortIndicator("age")}</th><th class="incident-column">Incident</th><th class="status-column">Status</th>`;
    document.getElementById(containerID).innerHTML = `<div class="table-card"><div class="table-scroll"><table><thead><tr>${cols}</tr></thead><tbody>${tableRows(rows, unacknowledged)}</tbody></table></div>
      <div class="pager"><label>Rows per page <select data-page-size data-list="${pageKey}"><option ${pageSize === 16 ? "selected" : ""}>16</option><option ${pageSize === 32 ? "selected" : ""}>32</option><option ${pageSize === 64 ? "selected" : ""}>64</option></select></label>
      <span>${filtered.length ? `${page * pageSize + 1}–${Math.min((page + 1) * pageSize, filtered.length)} of ${filtered.length}` : "0 of 0"}</span>
      <button type="button" aria-label="Previous page" data-page="prev" data-list="${pageKey}" ${page === 0 ? "disabled" : ""}>‹</button><button type="button" aria-label="Next page" data-page="next" data-list="${pageKey}" ${page + 1 >= pageCount ? "disabled" : ""}>›</button></div></div>`;
  }

  function renderDashboardTables() {
    const all = state.dashboard.issues;
    renderBuildingSummary(all);
    const deviceTypeFilter = document.getElementById("device-type-filter");
    if (deviceTypeFilter) {
      const deviceTypes = new Set();
      for (const issue of all) {
        for (const alert of activeAlerts(issue)) deviceTypes.add(alertDeviceType(alert));
      }
      const selectedType = state.dashboard.deviceType;
      if (selectedType !== "all") deviceTypes.add(selectedType);
      deviceTypeFilter.innerHTML = `<option value="all">All device types</option>${[...deviceTypes].sort().map(type => `<option value="${esc(type)}">${esc(type)}</option>`).join("")}`;
      deviceTypeFilter.value = selectedType;
    }

    const matchingIssues = state.dashboard.deviceType === "all"
      ? all
      : all.filter(issue => dashboardActiveAlerts(issue).length > 0);
    const visible = matchingIssues.filter(oldEnoughToShow);
    const totalAlerts = matchingIssues.reduce((sum, issue) => sum + activeCount(issue), 0);
    document.getElementById("dashboard-totals").innerHTML = `<strong>Total Issues:</strong> ${matchingIssues.length}<span class="muted"> &nbsp; · &nbsp; </span><strong>Total Active Alerts:</strong> ${totalAlerts}${visible.length < matchingIssues.length ? `<span class="hint"> &nbsp; (${matchingIssues.length - visible.length} issue${matchingIssues.length - visible.length === 1 ? "" : "s"} hidden until an alert is 2 minutes old)</span>` : ""}`;
    const unacknowledged = all.filter(issue => !issue.acknowledgedTime);
    const acknowledged = all.filter(issue => Boolean(issue.acknowledgedTime));
    renderOneIssueTable("unacknowledged-table", unacknowledged, true);
    renderOneIssueTable("acknowledged-table", acknowledged, false);
  }

  function renderBuildingSummary(issues) {
    const counts = new Map();
    for (const issue of issues) {
      if (isInMaintenance(issue) || dashboardActiveAlerts(issue).length === 0) continue;
      const roomID = String(issue.room?.id || issue.room?.name || "").trim();
      const building = roomID.split("-")[0].trim().toUpperCase();
      if (building) counts.set(building, (counts.get(building) || 0) + 1);
    }

    const entries = [...counts.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
    const list = entries.length
      ? `<ul class="building-summary-list">${entries.map(([building, count]) => `<li>${esc(building)} (${count})</li>`).join("")}</ul>`
      : `<p class="building-summary-empty">No active issues outside maintenance.</p>`;
    document.getElementById("building-summary").innerHTML = `<h2 id="building-summary-title">Buildings with issues</h2>${list}`;
  }

  function getIssue(id) { return state.dashboard.issues.find(issue => String(issue.id) === String(id)); }

  function renderRooms() {
    shell("rooms");
    state.rooms.filter = "";
    state.rooms.onlyMaintenance = false;
    app.innerHTML = `<section class="page">${pageHeading("Rooms", "Browse rooms and their maintenance status")}
      <div class="toolbar-row"><input class="search-input" id="room-filter" type="search" placeholder="Filter rooms" aria-label="Filter rooms"><span class="spacer"></span>
      <label class="check-field"><input id="maintenance-only" type="checkbox"> Maintenance only</label></div>
      <div class="loading" id="room-grid">Loading rooms…</div></section>`;
    document.getElementById("room-filter").addEventListener("input", event => {
      state.rooms.filter = event.target.value;
      renderRoomCards();
    });
    document.getElementById("maintenance-only").addEventListener("change", event => {
      state.rooms.onlyMaintenance = event.target.checked;
      renderRoomCards();
    });
    loadRooms();
  }

  async function loadRooms() {
    try {
      const rooms = await request("/api/v1/rooms");
      state.rooms.list = Array.isArray(rooms) ? rooms : [];
      renderRoomCards();
    } catch (error) {
      document.getElementById("room-grid").innerHTML = `<div class="error-banner">Unable to load rooms: ${esc(error.message)}</div>`;
    }
  }

  function renderRoomCards() {
    const container = document.getElementById("room-grid");
    if (!container) return;
    const filter = state.rooms.filter.trim().toLowerCase();
    const rooms = state.rooms.list.filter(room => (!state.rooms.onlyMaintenance || room.inMaintenance) && String(room.id).toLowerCase().includes(filter));
    container.className = "room-grid";
    container.innerHTML = rooms.length ? rooms.map(room => `<a class="room-card card" href="/rooms/${encodeURIComponent(room.id)}" data-link><strong>${esc(room.id)}</strong>${room.inMaintenance ? `<span class="maintenance-tag">Maintenance</span>` : `<span class="hint">View room details →</span>`}</a>`).join("") : `<div class="empty-state">No rooms match this filter.</div>`;
  }

  function renderRoom(roomID) {
    shell("room");
    state.room.id = roomID;
    app.innerHTML = `<section class="page"><div class="loading">Loading ${esc(roomID)}…</div></section>`;
    refreshRoom(true);
    state.timer = window.setInterval(() => refreshRoom(false), 10000);
  }

  async function refreshRoom(initial) {
    const roomID = state.room.id;
    const issueRequest = request(`/api/v1/issues?roomID=${encodeURIComponent(roomID)}`).catch(error => {
      if (error.status === 404) return null;
      throw error;
    });
    const maintenanceRequest = request(`/api/v1/maintenance/${encodeURIComponent(roomID)}`).catch(() => ({}));
    const typesRequest = request("/api/v1/issuetype").catch(() => ({}));
    try {
      const [issue, maintenance, typeResponse] = await Promise.all([issueRequest, maintenanceRequest, typesRequest]);
      if (roomID !== state.room.id) return;
      state.room.issue = issue;
      state.room.maintenance = maintenance || {};
      state.room.issueTypes = typeResponse?.IssueType || {};
      renderRoomPage();
    } catch (error) {
      if (initial) app.innerHTML = `<section class="page">${pageHeading(roomID)}<div class="error-banner">Unable to load room information: ${esc(error.message)}</div></section>`;
    }
  }

  function alertRows(issue) {
    const alerts = Object.values(issue?.alerts || {}).slice();
    const sort = state.room.alertSort;
    alerts.sort((a, b) => {
      const left = a[sort] || "";
      const right = b[sort] || "";
      const result = sort === "type" ? String(left).localeCompare(String(right)) : (left ? new Date(left).getTime() : 0) - (right ? new Date(right).getTime() : 0);
      return state.room.alertDirection === "asc" ? result : -result;
    });
    if (!alerts.length) return `<tr><td colspan="5" class="empty-state">No alerts are recorded for this issue.</td></tr>`;
    return alerts.map(alert => {
      const type = state.room.issueTypes[alert.type];
      const detail = type?.kbArticle ? `<a href="https://it.byu.edu/nav_to.do?uri=kb_view.do?sysparm_article=${encodeURIComponent(type.kbArticle)}" target="_blank" rel="noopener noreferrer">Details</a>` : "";
      return `<tr><td>${esc(alert.device?.name || alert.device?.id || "Unknown device")}</td><td>${esc(alert.type)}</td><td>${esc(dateText(alert.start))}</td><td>${esc(alert.end ? dateText(alert.end) : "Active")}</td><td>${detail}</td></tr>`;
    }).join("");
  }

  function renderRoomPage() {
    const roomID = state.room.id;
    const issue = state.room.issue;
    const maintenance = state.room.maintenance || {};
    const inMaintenance = isInMaintenance({ maintenanceStart: maintenance.start, maintenanceEnd: maintenance.end });
    const events = (issue?.events || []).slice().reverse();
    app.innerHTML = `<section class="page">
      <div class="room-header"><h1>${esc(roomID)}</h1>${inMaintenance ? `<span class="maintenance-tag">In maintenance until ${esc(dateText(maintenance.end))}</span>` : ""}</div>
      <div class="room-columns"><div class="room-primary">
        ${issue ? `<section class="card section-card"><h2>Issue Alerts</h2><div class="table-scroll"><table class="alerts-table"><thead><tr><th>Device</th><th class="sortable" data-alert-sort="type">Type${state.room.alertSort === "type" ? (state.room.alertDirection === "asc" ? " ↑" : " ↓") : ""}</th><th class="sortable" data-alert-sort="start">Started At${state.room.alertSort === "start" ? (state.room.alertDirection === "asc" ? " ↑" : " ↓") : ""}</th><th class="sortable" data-alert-sort="end">Ended At${state.room.alertSort === "end" ? (state.room.alertDirection === "asc" ? " ↑" : " ↓") : ""}</th><th>Issue Details</th></tr></thead><tbody>${alertRows(issue)}</tbody></table></div></section>
          <section class="card section-card"><h2>Event Log</h2><div class="event-list">${events.length ? events.map(event => `<div class="event-item"><div class="event-message">${esc(event.type === "system-message" ? event.data?.msg : JSON.stringify(event.data || {}))}</div><time class="event-time">${esc(dateText(event.timestamp))}</time></div>`).join("") : `<div class="empty-state">No events recorded.</div>`}</div></section>` : `<section class="card section-card empty-state"><h2>There is no active issue in this room</h2></section>`}
      </div><aside class="room-aside">
        <section class="card section-card"><h2>Room Information</h2><div class="room-actions">
          <button class="button-outline" data-action="maintenance">Maintenance</button>
          <button class="button-outline" data-action="status" ${issue ? "" : "disabled"}>Status</button>
          <button class="button-outline" data-action="control-ui">Control UI</button>
          <button class="button-outline" data-action="z-pattern">Z-Pattern</button>
        </div></section>
        ${issue?.status ? `<section class="card section-card"><h2>Issue Status</h2><div class="room-status">${esc(issue.status)}</div></section>` : ""}
        <section class="card section-card"><button class="button-danger" data-action="close-issue" ${issue ? "" : "disabled"}>Close Issue</button></section>
      </aside></div></section>`;
  }

  function showModal(title, fields, submitLabel, onSubmit, options = {}) {
    modal.innerHTML = `<form id="modal-form"><div class="modal-header" id="modal-title">${esc(title)}</div><div class="modal-body">${fields}</div><div class="modal-actions"><button class="button-outline" type="button" data-modal-cancel>${esc(options.cancelLabel || "Cancel")}</button><button class="${options.danger ? "button-danger" : "button"}" type="submit">${esc(submitLabel)}</button></div></form>`;
    modal.querySelector("[data-modal-cancel]").addEventListener("click", () => modal.close());
    modal.querySelector("form").addEventListener("submit", async event => {
      event.preventDefault();
      const button = modal.querySelector("button[type=submit]");
      button.disabled = true;
      try { await onSubmit(new FormData(event.currentTarget)); }
      catch (error) { showToast(error.message || "The request failed.", true); button.disabled = false; }
    });
    modal.showModal();
  }

  function showIncidentModal(issue, linking) {
    const label = linking ? "Incident Number" : "Incident Description";
    const field = linking
      ? `<div class="field"><label for="incident-name">Incident Number</label><input id="incident-name" name="value" placeholder="INC123456" required></div>`
      : `<div class="field"><label for="incident-description">Incident Description</label><textarea id="incident-description" name="value" placeholder="Briefly describe the issue" required></textarea></div>`;
    showModal(`${linking ? "Link incident to" : "Create incident for"} ${issue.room?.id || "issue"}`, field, linking ? "Link" : "Create", async form => {
      const value = String(form.get("value") || "").trim();
      if (!value) throw new Error(`${label} is required.`);
      const endpoint = linking ? "linkIncident" : "createIncident";
      const param = linking ? "incName" : "shortDescription";
      await request(`/api/v1/issues/${encodeURIComponent(issue.id)}/${endpoint}?${param}=${encodeURIComponent(value)}`, { method: "PUT" });
      modal.close();
      showToast(linking ? "Incident linked." : "Incident created.");
      if (location.pathname.startsWith("/rooms/")) refreshRoom(false); else refreshDashboard(false);
    });
  }

  function showMaintenanceModal() {
    const info = state.room.maintenance || {};
    const start = info.start || new Date();
    const end = info.end || new Date(Date.now() + 86400000);
    const fields = `<div class="field"><label for="maintenance-start">Start</label><input id="maintenance-start" name="start" type="datetime-local" value="${esc(localInputDate(start))}" required></div>
      <div class="field"><label for="maintenance-end">End</label><input id="maintenance-end" name="end" type="datetime-local" value="${esc(localInputDate(end))}" required></div>
      <div class="field"><label for="maintenance-note">Note</label><textarea id="maintenance-note" name="note">${esc(info.note || "")}</textarea></div>`;
    showModal(`${state.room.id} Maintenance Info`, fields, "Save", async form => {
      const startDate = new Date(form.get("start"));
      const endDate = new Date(form.get("end"));
      if (Number.isNaN(startDate.getTime()) || Number.isNaN(endDate.getTime()) || startDate > endDate || endDate < new Date()) throw new Error("Enter a valid date range that ends in the future.");
      await request(`/api/v1/maintenance/${encodeURIComponent(state.room.id)}`, { method: "PUT", body: JSON.stringify({ start: startDate.toISOString(), end: endDate.toISOString(), note: form.get("note") || "" }) });
      modal.close(); showToast("Maintenance information saved."); refreshRoom(false);
    }, { cancelLabel: "Cancel" });
    const disable = document.createElement("button");
    disable.type = "button"; disable.className = "text-button"; disable.textContent = "Disable maintenance";
    disable.disabled = !info.end;
    disable.addEventListener("click", async () => {
      try {
        await request(`/api/v1/maintenance/${encodeURIComponent(state.room.id)}`, { method: "PUT", body: JSON.stringify({ start: null, end: null, note: "" }) });
        modal.close(); showToast("Maintenance disabled."); refreshRoom(false);
      } catch (error) { showToast(error.message, true); }
    });
    modal.querySelector(".modal-actions").prepend(disable);
  }

  function showStatusModal() {
    const issue = state.room.issue;
    if (!issue) return;
    const fields = `<div class="field"><label for="issue-status">Issue Status</label><textarea id="issue-status" name="status" placeholder="Type issue status">${esc(issue.status || "")}</textarea></div>`;
    showModal(`${state.room.id} Status`, fields, "Save", async form => {
      await request(`/api/v1/issues/${encodeURIComponent(issue.id)}/setStatus?status=${encodeURIComponent(form.get("status") || "")}`, { method: "PUT" });
      modal.close(); showToast("Issue status saved."); refreshRoom(false);
    });
    if (issue.status) {
      const clear = document.createElement("button");
      clear.type = "button"; clear.className = "text-button"; clear.textContent = "Clear status";
      clear.addEventListener("click", async () => {
        try {
          await request(`/api/v1/issues/${encodeURIComponent(issue.id)}/setStatus?status=`, { method: "PUT" });
          modal.close(); showToast("Issue status cleared."); refreshRoom(false);
        } catch (error) { showToast(error.message, true); }
      });
      modal.querySelector(".modal-actions").prepend(clear);
    }
  }

  function renderCommands() {
    shell("commands");
    state.commands = [
      { title: "Float", description: "Redeploy code to a control Pi.", button: "Float", fields: ["Room or Device"], endpoint: id => `/api/v1/commands/float/${encodeURIComponent(id)}` },
      { title: "Swab", description: "Refresh the local database on a control Pi.", button: "Swab", fields: ["Room or Device"], endpoint: id => `/api/v1/commands/swab/${encodeURIComponent(id)}` },
      { title: "Sink", description: "Reboot control Pis.", button: "Sink", fields: ["Room or Device"], endpoint: id => `/api/v1/commands/sink/${encodeURIComponent(id)}` },
      { title: "Fix Time", description: "Sync time on control Pis with BYU's servers.", button: "Fix", fields: ["Room or Device"], endpoint: id => `/api/v1/commands/fixTime/${encodeURIComponent(id)}` },
      { title: "Remove Device", description: "Remove a device from monitoring. This does not remove it from the database.", button: "Remove", fields: ["Device"], endpoint: id => `/api/v1/commands/removeDevice/${encodeURIComponent(id)}` },
      { title: "Close Issue", description: "Close the active monitoring issue for a room.", button: "Close", fields: ["Room"], endpoint: id => `/api/v1/commands/closeIssue/${encodeURIComponent(id)}` },
      { title: "Duplicate Database", description: "Duplicate a room database. Enter the source and destination room IDs.", button: "Duplicate", fields: ["Source Room", "Destination Room"], endpoint: (src, dest) => `/api/v1/commands/duplicateDatabase/${encodeURIComponent(src)}/${encodeURIComponent(dest)}` }
    ];
    app.innerHTML = `<section class="page">${pageHeading("Commands", "Run AV support actions")}
      <div class="command-list">${state.commands.map((command, index) => `<section class="command-card card" data-command="${index}">
        <div><div class="command-title">${esc(command.title)}</div><div class="command-description">${esc(command.description)}</div></div>
        <div class="command-inputs">${command.fields.map((label, fieldIndex) => `<div class="field"><label for="command-${index}-${fieldIndex}">${esc(label)}</label><input id="command-${index}-${fieldIndex}" data-command-input="${fieldIndex}" autocomplete="off"></div>`).join("")}</div>
        <div class="command-run"><span class="command-result" aria-live="polite"></span><button class="button" data-action="run-command" data-index="${index}" title="${esc(command.description)}">${esc(command.button)}</button></div>
      </section>`).join("")}</div></section>`;
  }

  async function runCommand(index) {
    const command = state.commands[index];
    const card = app.querySelector(`[data-command="${index}"]`);
    const button = card?.querySelector("[data-action=run-command]");
    const result = card?.querySelector(".command-result");
    const values = [...card.querySelectorAll("[data-command-input]")].map(input => input.value.trim());
    if (values.some(value => !value)) {
      result.textContent = "!"; result.className = "command-result fail";
      showToast("Fill in each required field.", true);
      return;
    }
    button.disabled = true;
    result.textContent = "…"; result.className = "command-result wait";
    try {
      const response = await request(command.endpoint(...values), { method: "PUT" });
      const message = typeof response === "string" ? response : JSON.stringify(response);
      result.textContent = "✓"; result.className = "command-result success";
      showToast(message || `${command.title} completed.`);
    } catch (error) {
      result.textContent = "×"; result.className = "command-result fail";
      showToast(error.message || `${command.title} failed.`, true);
    } finally {
      button.disabled = false;
      window.setTimeout(() => {
        if (result.isConnected) { result.textContent = ""; result.className = "command-result"; }
      }, 5000);
    }
  }

  async function handleAction(target) {
    const action = target.dataset.action;
    if (action === "logout") {
      document.cookie = "smee=; Max-Age=0; path=/";
      location.href = "https://api.byu.edu/logout";
    } else if (action === "acknowledge") {
      try {
        await request(`/api/v1/issues/${encodeURIComponent(target.dataset.id)}/acknowledgeIssue`, { method: "PUT" });
        showToast("Issue acknowledged.");
        refreshDashboard(false);
      } catch (error) { showToast(error.message, true); }
    } else if (action === "create-incident" || action === "link-incident") {
      const issue = getIssue(target.dataset.id);
      if (issue) showIncidentModal(issue, action === "link-incident");
    } else if (action === "maintenance") {
      showMaintenanceModal();
    } else if (action === "status") {
      showStatusModal();
    } else if (action === "close-issue") {
      const issue = state.room.issue;
      if (!issue) return;
      showModal("Close Issue", `<p>Close all active alerts for <strong>${esc(issue.room?.name || state.room.id)}</strong>?</p>`, "Continue", async () => {
        await request(`/api/v1/issues/${encodeURIComponent(issue.id)}/closeIssue`, { method: "PUT" });
        modal.close(); showToast("Issue closed."); refreshRoom(false);
      }, { danger: true });
    } else if (action === "control-ui") {
      window.open(`http://${encodeURIComponent(state.room.id)}-cp1.byu.edu:8888`, "_blank", "noopener,noreferrer");
    } else if (action === "z-pattern") {
      window.open(`http://${encodeURIComponent(state.room.id)}-cp1.byu.edu:10000/dashboard`, "_blank", "noopener,noreferrer");
    } else if (action === "run-command") {
      await runCommand(Number(target.dataset.index));
    }
  }

  document.addEventListener("click", event => {
    const link = event.target.closest("a[data-link]");
    if (link && !event.metaKey && !event.ctrlKey && !event.shiftKey && event.button === 0) {
      event.preventDefault();
      navigate(link.getAttribute("href"));
      return;
    }
    const menu = event.target.closest("#user-menu");
    if (menu) {
      const dropdown = document.getElementById("user-dropdown");
      dropdown.hidden = !dropdown.hidden;
      menu.setAttribute("aria-expanded", String(!dropdown.hidden));
      return;
    }
    const action = event.target.closest("[data-action]");
    if (action) { handleAction(action); return; }
    const sort = event.target.closest("th[data-sort]");
    if (sort) {
      const key = sort.dataset.sort;
      if (state.dashboard.sort === key) state.dashboard.direction = state.dashboard.direction === "asc" ? "desc" : "asc";
      else { state.dashboard.sort = key; state.dashboard.direction = key === "age" ? "desc" : "asc"; }
      renderDashboardTables();
      return;
    }
    const alertSort = event.target.closest("th[data-alert-sort]");
    if (alertSort) {
      const key = alertSort.dataset.alertSort;
      if (state.room.alertSort === key) state.room.alertDirection = state.room.alertDirection === "asc" ? "desc" : "asc";
      else { state.room.alertSort = key; state.room.alertDirection = "asc"; }
      renderRoomPage();
      return;
    }
    const page = event.target.closest("button[data-page]");
    if (page) {
      const key = page.dataset.list;
      state.dashboard.pages[key] = (state.dashboard.pages[key] || 0) + (page.dataset.page === "next" ? 1 : -1);
      renderDashboardTables();
      return;
    }
  });

  document.addEventListener("change", event => {
    if (event.target.matches("select[data-page-size]")) {
      const pageKey = event.target.dataset.list;
      state.dashboard.pageSizes[pageKey] = Number(event.target.value);
      state.dashboard.pages[pageKey] = 0;
      renderDashboardTables();
    }
  });

  document.addEventListener("click", event => {
    const dropdown = document.getElementById("user-dropdown");
    if (!event.target.closest(".topbar-right") && dropdown && !dropdown.hidden) {
      dropdown.hidden = true;
      document.getElementById("user-menu").setAttribute("aria-expanded", "false");
    }
  });

  window.addEventListener("popstate", renderRoute);
  renderRoute();
})();

