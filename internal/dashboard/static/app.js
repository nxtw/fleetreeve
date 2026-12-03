// fleetreeve console. Plain DOM, no dependencies. All text goes in through
// textContent, so nothing a host reports can inject markup.
"use strict";

const STATES = {
  ok:      { label: "In sync",       color: "var(--ok)",      icon: "M4 10.5 8 14.5 16 6" },
  changed: { label: "Changed",       color: "var(--changed)", icon: "M15.5 8A6 6 0 0 0 5 6.5L3.5 8M4.5 12a6 6 0 0 0 10.5 1.5l1.5-1.5M3.5 4v4h4M16.5 16v-4h-4" },
  drift:   { label: "Drift",         color: "var(--drift)",   icon: "M10 3.5 17.5 16h-15zM10 8.5v3.5M10 14.2h.01" },
  failed:  { label: "Failed",        color: "var(--failed)",  icon: "M10 17a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM7.5 7.5l5 5M12.5 7.5l-5 5" },
  stale:   { label: "Stale",         color: "var(--stale)",   icon: "M10 17a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM10 6v4.5l3 1.5" },
  unknown: { label: "Never reported", color: "var(--unknown)", icon: "M10 17a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM8 8a2 2 0 1 1 3 1.7c-.6.4-1 .8-1 1.6M10 13.8h.01" },
};
const ORDER = ["ok", "changed", "drift", "failed", "stale", "unknown"];
const RANK = { failed: 0, stale: 1, drift: 2, unknown: 3, changed: 4, ok: 5 };
const EXPLAIN = {
  ok: "Its last run found everything as declared.",
  changed: "Its last run had to correct something, and did.",
  drift: "A dry run found differences that have not been applied.",
  failed: "Its last run could not bring the host into its desired state.",
  stale: "It missed at least two check-ins. It may be down or unable to reach the server.",
  unknown: "It is known to the server but has never reported.",
};

const $ = (id) => document.getElementById(id);

// Dates and times are shown the same for everyone, whatever the browser's
// language: 24-hour clock, day before month (21-11-2026 15:04).
const two = (n) => String(n).padStart(2, "0");
const fmtTime = (t, seconds) => { const d = new Date(t); return `${two(d.getHours())}:${two(d.getMinutes())}${seconds ? ":" + two(d.getSeconds()) : ""}`; };
const fmtDate = (t) => { const d = new Date(t); return `${two(d.getDate())}-${two(d.getMonth() + 1)}-${d.getFullYear()}`; };
const fmtDateTime = (t) => `${fmtDate(t)} ${fmtTime(t)}`;
const fmtDay = (t) => new Date(t).toLocaleDateString("en-GB", { weekday: "long", day: "numeric", month: "long", year: "numeric" });
const SVG = "http://www.w3.org/2000/svg";

function el(tag, attrs, ...kids) {
  const node = tag === "svg" || tag === "path" || tag === "g" || tag === "line" || tag === "circle" || tag === "text" || tag === "rect"
    ? document.createElementNS(SVG, tag) : document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === false || v == null) continue;
    if (k === "class") node.setAttribute("class", v);
    else if (k === "text") node.textContent = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else if (k === "style") for (const [p, val] of Object.entries(v)) node.style.setProperty(p, val);
    else node.setAttribute(k, v === true ? "" : v);
  }
  // Lists of children may be nested to any depth.
  for (const kid of kids.flat(Infinity)) if (kid != null && kid !== false) node.append(kid);
  return node;
}

function stateIcon(state) {
  const s = STATES[state] || STATES.unknown;
  return el("svg", { class: "state-icon", viewBox: "0 0 20 20", "aria-hidden": "true", style: { "--c": s.color } }, el("path", { d: s.icon }));
}
const pill = (state) => el("span", { class: "pill" }, stateIcon(state), (STATES[state] || STATES.unknown).label);

function ago(seconds) {
  if (seconds == null) return "never";
  if (seconds < 90) return Math.max(0, Math.round(seconds)) + " s ago";
  if (seconds < 5400) return Math.round(seconds / 60) + " min ago";
  if (seconds < 172800) return Math.round(seconds / 3600) + " h ago";
  return Math.round(seconds / 86400) + " d ago";
}
const every = (s) => !s ? "on demand" : s % 3600 === 0 ? `every ${s / 3600} h` : `every ${Math.round(s / 60)} min`;
const plural = (n, one, many) => `${n} ${n === 1 ? one : many || one + "s"}`;

// ---- state ----
let data = null;
let hosts = [];
const view = { q: "", state: "", sort: "state", asc: true, all: false };
const PAGE = 20; // rows shown before "Show all"

function hostState(h) {
  const rank = { ok: 1, changed: 2, drift: 3, stale: 4, failed: 5, error: 5 };
  let s = "unknown";
  for (const r of h.reports || []) if ((rank[r.state] || 0) > (rank[s] || 0)) s = r.state;
  return s === "error" ? "failed" : s;
}

function digest(o) {
  hosts = (o.hosts || []).map((h) => {
    const reports = h.reports || [];
    // The run that decides the host's state is the one worth showing.
    const state = hostState(h);
    const lead = reports.slice().sort((a, b) => (RANK[a.state === "error" ? "failed" : a.state] ?? 9) - (RANK[b.state === "error" ? "failed" : b.state] ?? 9))[0];
    return {
      name: h.name, groups: h.groups || [], source: h.source, version: h.version || "", state, lead,
      manifest: reports.map((r) => r.manifest || "–").join(", "),
      age: lead ? lead.age_seconds : null,
      total: lead ? lead.summary.total : 0,
      changed: reports.reduce((n, r) => n + r.summary.changed + r.summary.pending, 0),
      failed: reports.reduce((n, r) => n + r.summary.failed, 0),
      held: reports.reduce((n, r) => n + (r.summary.held || 0), 0),
    };
  });
}

function counts() {
  const c = Object.fromEntries(ORDER.map((s) => [s, 0]));
  for (const h of hosts) c[h.state]++;
  return c;
}

// ---- render ----
function render() {
  const o = data, c = counts(), n = hosts.length;
  const healthy = c.ok + c.changed;
  $("server-name").textContent = o.demo ? "demo data" : (o.server || "–").replace(/^https?:\/\//, "");
  $("server-name").title = o.server || "";
  $("server-version").textContent = o.version || "–";
  $("demo-banner").hidden = !o.demo;
  $("error-banner").hidden = !o.error;
  $("error-banner").textContent = o.error ? `The fleetreeve server cannot be reached, so this may be out of date: ${o.error}` : "";
  $("live").classList.toggle("is-down", !!o.error);
  $("live-text").textContent = o.error ? "Server unreachable" : `Live, updated every ${o.poll_seconds} s`;

  const attention = c.failed + c.stale;
  $("lede").textContent = n === 0 ? "The server does not know any hosts yet. Enrol one to see it here."
    : attention ? `${plural(attention, "host needs", "hosts need")} attention out of ${n}.`
    : c.drift ? `Nothing is failing. ${plural(c.drift, "host has", "hosts have")} unapplied differences.`
    : `All ${n} reporting hosts are in their desired state.`.replace(`All ${n} reporting`, c.unknown ? `${healthy} of ${n}` : `All ${n}`);
  $("nav-hosts").textContent = n;
  $("nav-attention").hidden = !attention;
  $("nav-attention").textContent = attention;

  // Hero figure.
  const pct = n ? (healthy / n) * 100 : 0;
  $("compliance").textContent = n ? (pct === 100 ? "100" : pct.toFixed(1)) : "–";
  $("compliance-note").textContent = n ? `${healthy} of ${plural(n, "host")} matched their manifest on the last run, or were corrected by it.` : "";

  renderMatrix();
  renderTiles(c, n);
  renderTrend(o.history || []);
  renderSegments(c, n);
  renderAttention();
  renderChips(c, n);
  renderTable();
}

function legendItems(target, withCounts, c) {
  target.replaceChildren(...ORDER.filter((s) => !withCounts || c[s] > 0).map((s) =>
    el("li", {}, withCounts ? stateIcon(s) : el("span", { class: "cell", "data-state": s, style: { "--c": STATES[s].color } }),
      el("span", { text: STATES[s].label }), withCounts && el("b", { text: c[s] }))));
}

function renderMatrix() {
  const groups = new Map();
  // A host shows under every role it has, not only its first: a role
  // that is some host's second would otherwise not be there at all.
  for (const h of hosts) {
    for (const g of h.groups.length ? h.groups : ["ungrouped"]) {
      if (!groups.has(g)) groups.set(g, []);
      groups.get(g).push(h);
    }
  }
  const blocks = [...groups.entries()].sort((a, b) => b[1].length - a[1].length || a[0].localeCompare(b[0])).map(([name, list]) => {
    list.sort((a, b) => RANK[a.state] - RANK[b.state] || a.name.localeCompare(b.name));
    const bad = list.filter((h) => h.state === "failed" || h.state === "stale").length;
    return el("div", { role: "listitem" },
      el("div", { class: "group-name" }, name, el("span", { text: bad ? `${bad} of ${list.length} ${bad === 1 ? "needs" : "need"} attention` : plural(list.length, "host") })),
      el("div", { class: "cells" }, list.map((h) => el("button", {
        class: "cell", type: "button", "data-state": h.state, style: { "--c": STATES[h.state].color },
        "aria-label": `${h.name}: ${STATES[h.state].label}`,
        onclick: () => openHost(h.name),
        onmouseenter: (e) => tip(e.currentTarget, h.name, `${STATES[h.state].label}${h.lead ? ", last run " + ago(h.age) : ""}`),
        onmouseleave: hideTip, onfocus: (e) => tip(e.currentTarget, h.name, STATES[h.state].label), onblur: hideTip,
      }))));
  });
  $("matrix").replaceChildren(...blocks);
  legendItems($("matrix-legend"), false);
}

function renderTiles(c, n) {
  const tiles = [
    { key: "", label: "Hosts", value: n, note: "known to the server" },
    { key: "ok", label: "In sync", value: c.ok, note: "nothing to correct" },
    { key: "changed", label: "Changed", value: c.changed, note: "corrected on the last run" },
    { key: "drift", label: "Drift", value: c.drift, note: "differences not applied" },
    { key: "failed", label: "Failed", value: c.failed, note: "could not converge" },
    { key: "stale", label: "Stale", value: c.stale, note: "missed check-ins" },
    { key: "unknown", label: "Never reported", value: c.unknown, note: "enrolled, no run yet" },
  ];
  $("tiles").replaceChildren(...tiles.map((t) => el("button", {
    class: "tile", type: "button", "aria-pressed": String(view.state === t.key && t.key !== ""),
    onclick: () => { view.state = view.state === t.key ? "" : t.key; render(); if (t.key) $("hosts").scrollIntoView({ behavior: "smooth" }); },
  }, el("span", { class: "tile-label" }, t.key && stateIcon(t.key), t.label),
     el("span", { class: "tile-value", text: t.value }),
     el("span", { class: "tile-note", text: t.note }))));
}

// One series, so no legend: the panel title names it. Hover shows the
// values at that moment.
function renderTrend(history) {
  const box = $("trend");
  const pts = history.filter((s) => s.hosts > 0).map((s) => ({ t: s.t * 1000, v: (s.healthy / s.hosts) * 100, s }));
  if (pts.length < 2) {
    box.replaceChildren(el("div", { class: "chart-empty", text: "The trend starts when this dashboard does. It will appear after the next update." }));
    $("trend-range").textContent = "";
    return;
  }
  const W = Math.max(420, box.clientWidth || 640), H = 230, m = { l: 40, r: 56, t: 14, b: 26 };
  const lo = Math.max(0, Math.floor((Math.min(...pts.map((p) => p.v)) - 4) / 5) * 5), hi = 100;
  const t0 = pts[0].t, t1 = pts[pts.length - 1].t;
  const x = (t) => m.l + ((t - t0) / (t1 - t0 || 1)) * (W - m.l - m.r);
  const y = (v) => m.t + (1 - (v - lo) / (hi - lo || 1)) * (H - m.t - m.b);
  const clock = (t) => fmtTime(t);
  const path = pts.map((p, i) => (i ? "L" : "M") + x(p.t).toFixed(1) + " " + y(p.v).toFixed(1)).join("");
  const last = pts[pts.length - 1];
  const svg = el("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": `Share of hosts in their desired state, now ${last.v.toFixed(1)} percent` });
  for (const g of [lo, (lo + hi) / 2, hi]) {
    svg.append(el("line", { class: "grid", x1: m.l, x2: W - m.r, y1: y(g), y2: y(g) }),
      el("text", { class: "axis", x: m.l - 8, y: y(g) + 4, "text-anchor": "end", text: Math.round(g) + "%" }));
  }
  svg.append(el("text", { class: "axis", x: m.l, y: H - 6, text: clock(t0) }),
    el("text", { class: "axis", x: W - m.r, y: H - 6, "text-anchor": "end", text: clock(t1) }),
    el("path", { class: "area", d: `${path}L${x(t1)} ${y(lo)}L${x(t0)} ${y(lo)}Z` }),
    el("path", { class: "line", d: path }),
    el("circle", { class: "dot", cx: x(last.t), cy: y(last.v), r: 4.5 }),
    el("text", { class: "end-label", x: x(last.t) + 9, y: y(last.v) + 4.5, text: last.v.toFixed(1) + "%" }));
  const cross = el("line", { class: "cross", y1: m.t, y2: H - m.b, visibility: "hidden" });
  const mark = el("circle", { class: "dot", r: 4.5, visibility: "hidden" });
  const hit = el("rect", { x: m.l, y: m.t, width: W - m.l - m.r, height: H - m.t - m.b, fill: "transparent" });
  hit.addEventListener("mousemove", (e) => {
    const r = svg.getBoundingClientRect(), px = ((e.clientX - r.left) / r.width) * W;
    const p = pts.reduce((a, b) => (Math.abs(x(b.t) - px) < Math.abs(x(a.t) - px) ? b : a));
    cross.setAttribute("x1", x(p.t)); cross.setAttribute("x2", x(p.t)); cross.setAttribute("visibility", "visible");
    mark.setAttribute("cx", x(p.t)); mark.setAttribute("cy", y(p.v)); mark.setAttribute("visibility", "visible");
    const s = p.s, rest = [s.drift && `${s.drift} drift`, s.failed && `${s.failed} failed`, s.stale && `${s.stale} stale`, s.unknown && `${s.unknown} never reported`].filter(Boolean);
    tipAt(e.clientX, e.clientY, `${p.v.toFixed(1)}% at ${clock(p.t)}`, `${s.healthy} of ${s.hosts} hosts${rest.length ? "; " + rest.join(", ") : ""}`);
  });
  hit.addEventListener("mouseleave", () => { cross.setAttribute("visibility", "hidden"); mark.setAttribute("visibility", "hidden"); hideTip(); });
  svg.append(cross, mark, hit);
  box.replaceChildren(svg);
  const span = (t1 - t0) / 60000;
  $("trend-range").textContent = span < 90 ? `Last ${Math.max(1, Math.round(span))} min, since this dashboard started` : `Last ${(span / 60).toFixed(1)} h`;
}

function renderSegments(c, n) {
  const bar = $("segbar");
  bar.setAttribute("aria-label", ORDER.filter((s) => c[s]).map((s) => `${c[s]} ${STATES[s].label.toLowerCase()}`).join(", "));
  bar.replaceChildren(...ORDER.filter((s) => c[s] > 0).map((s) => el("span", {
    "data-state": s, style: { "--c": STATES[s].color, flex: `${c[s]} 0 0` },
    onmouseenter: (e) => tip(e.currentTarget, `${c[s]} ${STATES[s].label.toLowerCase()}`, `${((c[s] / n) * 100).toFixed(1)}% of hosts. ${EXPLAIN[s]}`),
    onmouseleave: hideTip,
  })));
  legendItems($("seg-legend"), true, c);
  const reports = (data.status && data.status.reports) || [];
  const sum = (f) => reports.reduce((a, r) => a + f(r), 0);
  const facts = [
    ["Resources under management", sum((r) => r.summary.total).toLocaleString()],
    ["Corrected on the last runs", sum((r) => r.summary.changed).toLocaleString()],
    ["Failed resources", sum((r) => r.summary.failed).toLocaleString()],
    ["Pushed from a controller", plural(reports.filter((r) => r.source === "push").length, "run")],
  ];
  $("facts").replaceChildren(...facts.flatMap(([k, v]) => [el("dt", { text: k }), el("dd", { text: v })]));
}

function renderAttention() {
  const list = hosts.filter((h) => h.state === "failed" || h.state === "stale").sort((a, b) => RANK[a.state] - RANK[b.state] || a.name.localeCompare(b.name));
  if (!list.length) {
    $("attention-list").replaceChildren(el("p", { class: "all-clear" }, stateIcon("ok"), hosts.length ? "No host is failing or has gone quiet." : "Nothing to show yet."));
    return;
  }
  $("attention-list").replaceChildren(...list.slice(0, 8).map((h) => el("button", { class: "issue", type: "button", onclick: () => openHost(h.name) },
    stateIcon(h.state), el("strong", { text: h.name }),
    el("span", { text: h.state === "stale" ? `No report for more than twice its interval (${every(h.lead.interval_seconds)}).` : (h.lead.error || `${plural(h.failed, "resource")} failed on ${h.lead.manifest || "its manifest"}.`) }),
    el("time", { text: ago(h.age) }))),
    ...(list.length > 8 ? [el("p", { class: "muted", style: { "padding-top": "10px" }, text: `And ${list.length - 8} more. Filter the host list by state to see them all.` })] : []));
}

function renderChips(c, n) {
  $("chips").replaceChildren(el("button", { class: "chip", type: "button", "aria-pressed": String(view.state === ""), onclick: () => { view.state = ""; render(); } }, "All ", el("b", { text: n })),
    ...ORDER.filter((s) => c[s] > 0).map((s) => el("button", { class: "chip", type: "button", "aria-pressed": String(view.state === s),
      onclick: () => { view.state = view.state === s ? "" : s; render(); } }, stateIcon(s), STATES[s].label + " ", el("b", { text: c[s] }))));
}

// The fleetreeve a host runs, as its own last run reported it. A host that
// only a controller has run against has not said.
function versionKey(v) { return v ? v.split(".").map((p) => String(parseInt(p, 10) || 0).padStart(6, "0")).join(".") : ""; }
function versionCell(tag, v) {
  const server = data && data.version;
  if (!v) return el(tag, { class: "muted", title: "This host has not run fleetreeve itself yet, so its version is not known.", text: "–" });
  const behind = server && versionKey(v) < versionKey(server);
  return el(tag, { class: "version" }, v, behind && el("span", { class: "tag", title: `The server runs ${server}. A host installed from a package follows at its next run.`, text: "older" }));
}

function renderTable() {
  const q = view.q.trim().toLowerCase();
  let rows = hosts.filter((h) => (!view.state || h.state === view.state) &&
    (!q || (h.name + " " + h.groups.join(" ") + " " + h.manifest + " " + h.version + " " + STATES[h.state].label).toLowerCase().includes(q)));
  const key = { state: (h) => RANK[h.state], name: (h) => h.name, groups: (h) => h.groups.join(","), manifest: (h) => h.manifest, version: (h) => versionKey(h.version),
    age: (h) => h.age ?? Infinity, total: (h) => h.total, changed: (h) => h.changed, failed: (h) => h.failed }[view.sort];
  rows.sort((a, b) => { const x = key(a), y = key(b); return (x < y ? -1 : x > y ? 1 : a.name.localeCompare(b.name)) * (view.asc ? 1 : -1); });
  const num = (n, bad) => el("td", { class: "num" + (n ? (bad ? " bad" : "") : " zero"), text: n });
  const shown = view.all || view.q || view.state ? rows : rows.slice(0, PAGE);
  $("more").hidden = shown.length === rows.length;
  $("more").textContent = `Show all ${rows.length} hosts`;
  $("rows").replaceChildren(...shown.map((h) => el("tr", { tabindex: "0", onclick: () => openHost(h.name), onkeydown: (e) => { if (e.key === "Enter") openHost(h.name); } },
    el("td", {}, pill(h.state)), el("td", { class: "host-name" }, h.name, h.held > 0 && el("span", { class: "tag is-held", title: "Rolled back by hand and left alone until released", text: `${h.held} on hold` })),
    el("td", {}, h.groups.map((g) => el("span", { class: "tag", text: g }))),
    el("td", { text: h.manifest || "–" }), versionCell("td", h.version), el("td", { class: "num", text: ago(h.age) }),
    num(h.total), num(h.changed), num(h.failed, true))));
  $("empty").hidden = rows.length > 0;
  $("hosts-count").textContent = rows.length === hosts.length ? plural(hosts.length, "host") : `${rows.length} of ${hosts.length} hosts`;
  for (const th of document.querySelectorAll("th[data-sort]")) {
    if (th.dataset.sort === view.sort) th.setAttribute("aria-sort", view.asc ? "ascending" : "descending"); else th.removeAttribute("aria-sort");
  }
}

// ---- a host's page ----
// A host opens as a page with tabs, so one thing is on screen at a time:
// what the last run did, everything applied, what can be rolled back,
// and its history.
let hostTab = "summary", hostShown = "";
async function openHost(name, tab) {
  hideTip();
  clearInterval(runTimer);
  logWatch?.disconnect();
  if (tab) hostTab = tab; else if (name !== hostShown) hostTab = "summary";
  hostShown = name;
  $("drawer-title").textContent = name;
  $("drawer-sub").textContent = "Loading…";
  $("drawer-body").replaceChildren();
  showDrawer("nav-hosts-item");
  let d;
  try {
    const r = await fetch("api/hosts/" + encodeURIComponent(name));
    if (r.status === 401) { location.replace("login"); return; }
    d = await r.json();
    if (!r.ok) throw new Error(d.error || r.statusText);
  } catch (e) {
    $("drawer-sub").textContent = "";
    $("drawer-body").replaceChildren(el("p", { class: "err", text: `This host's details could not be loaded: ${e.message}` }));
    return;
  }
  if (name !== hostShown) return; // another host was opened meanwhile
  const h = d.host, state = d.state === "error" ? "failed" : d.state;
  $("drawer-sub").textContent = "";
  const pending = h.pending_actions || [];
  const reports = d.reports.map((rep) => ({ rep, entry: (h.reports || []).find((e) => (e.manifest || "") === (rep.manifest || "")) || {} }));
  const several = reports.length > 1;
  const count = (f) => reports.reduce((n, x) => n + f(x.rep), 0);
  const tabs = [["summary", "Summary"],
    ["resources", "Resources", count((rep) => (rep.results || []).filter((r) => !r.orphan).length)],
    ["versions", "Earlier versions", count((rep) => (rep.restorable || []).length)],
    ["history", "History"]];
  if (!tabs.some(([id]) => id === hostTab)) hostTab = "summary";
  const manifestHead = (x) => el("div", { class: "run-head" }, el("strong", { text: x.rep.manifest || "Unnamed manifest" }));

  const summary = () => {
    const out = [];
    if (pending.length) out.push(el("section", { class: "run" },
      el("div", { class: "run-head" }, el("strong", { text: "Waiting for the host" })),
      pending.map((a) => el("div", { class: "res" },
        el("div", { class: "res-id" }, stateIcon("stale"), describe(a) + " ", a.resource && el("code", { text: a.resource }), a.command && el("code", { text: a.command })),
        el("div", { class: "change", text: `Asked ${ago((Date.now() - Date.parse(a.queued)) / 1000)}${a.requested_by ? " by " + a.requested_by : ""}. The host usually picks this up within a minute.` }),
        d.can_act && el("div", { class: "actions" }, el("button", { class: "link", type: "button", text: "Withdraw this request",
          onclick: () => act(name, "DELETE", "/" + encodeURIComponent(a.id)) }))))));
    if (!reports.length) out.push(el("p", { class: "muted", text: "No run has been reported for this host yet." }));
    for (const { rep, entry } of reports) {
      const s = rep.summary, plan = rep.mode === "plan";
      const notable = (rep.results || []).filter((r) => r.status !== "ok" || r.refresh || r.held);
      const figure = (n, label, tone) => el("div", { class: "host-fig" + (n && tone ? " is-" + tone : "") }, el("b", { text: n }), el("span", { text: label }));
      out.push(el("section", { class: "run" },
        el("div", { class: "run-head" },
          el("div", {}, el("strong", { text: several ? `Last run of ${rep.manifest || "the unnamed manifest"}` : "Last run" }),
            el("p", { class: "muted", text: `${several ? "" : `Manifest ${rep.manifest || "without a name"}, `}${plan ? "dry run" : "applied"} ${ago(entry.age_seconds)} in ${(s.ms / 1000).toFixed(1)} s, ${rep.source === "push" ? "pushed from a controller" : "pulled " + every(rep.interval)}`.replace(/^./, (c) => c.toUpperCase()) })),
          pill(entry.state === "error" ? "failed" : entry.state || "ok")),
        el("div", { class: "host-figs" }, figure(s.total, "resources"), figure(s.changed + s.pending, plan ? "to change" : "changed", "changed"),
          figure(s.failed, "failed", "failed"), figure(s.skipped, "skipped"), figure(s.refreshed, "refreshed")),
        rep.error && el("div", { class: "res" }, el("div", { class: "err", text: rep.error })),
        rep.cached && el("div", { class: "quiet", text: "The server could not be reached, so the host enforced its cached catalog." }),
        notable.length ? [el("div", { class: "versions-head", text: plan ? "What a run would do" : "What this run did" }), ...notable.map((r) => el("div", { class: "res" },
          el("div", { class: "res-id" }, stateIcon({ changed: "changed", pending: "drift", failed: "failed", rolledback: "failed", skipped: "stale", ok: "ok" }[r.status] || "unknown"), el("code", { text: r.id })),
          (r.changes || []).map((c) => el("div", { class: "change" }, `${c.prop}: `, el("code", { text: c.from }), " to ", el("code", { text: c.to }))),
          r.refresh && el("div", { class: "change", text: plan ? "Would be restarted or re-run." : "Restarted or re-run because something it depends on changed." }),
          r.drifted && el("div", { class: "change", text: "Changed on the host by something other than fleetreeve." }),
          r.status === "rolledback" && el("div", { class: "change", text: "This change was undone automatically." }),
          r.held && el("div", { class: "change", text: "Held after a manual rollback: not changed until it is released." }),
          r.orphan && el("div", { class: "change", text: r.orphan === "remove" ? "Removed because it left the manifest." : r.orphan === "keep" ? "No longer in the manifest; it is data, so it stays." : "No longer in the manifest; left in place." }),
          r.error && el("div", { class: "err", text: r.error }),
          r.origin && el("small", { text: `Declared in ${r.origin}` })))]
          : el("div", { class: "quiet", text: s.total ? `All ${s.total} resources were already in their desired state.` : "This run managed no resources." }),
        (rep.actions || []).map((a) => el("div", { class: "res" },
          el("div", { class: "res-id" }, stateIcon(a.status === "failed" ? "failed" : "ok"), `${a.kind === "release" ? "Release" : "Rollback"} of `, el("code", { text: a.resource })),
          el("div", { class: a.status === "failed" ? "err" : "change", text: `${a.status === "failed" ? "Failed" : a.status === "released" ? "Released" : "Restored"}${a.requested_by ? ", asked by " + a.requested_by : ""}. ${a.detail || ""}` })))));
    }
    out.push(el("section", { class: "run" },
      el("div", { class: "run-head" }, el("strong", { text: "About this host" })),
      el("dl", { class: "kv" },
        el("dt", { text: "Roles" }), el("dd", {}, h.groups.length ? h.groups.map((g) => el("span", { class: "tag", text: g })) : "none"),
        el("dt", { text: "Version" }), versionCell("dd", h.version || ""),
        el("dt", { text: "Known from" }), el("dd", { text: h.source === "registered" ? `Enrolment, on ${fmtDate(h.registered)}` : "The server's inventory file" }))));
    return out;
  };
  const resources = () => {
    const out = reports.map((x) => { const list = applied(x.rep); return list && el("section", { class: "run" }, several && manifestHead(x), list); }).filter(Boolean);
    return out.length ? out : [el("p", { class: "muted", text: "This host has not reported any resources yet." })];
  };
  const earlier = () => {
    const out = reports.map((x) => { const list = versions(name, x.rep, x.entry, pending, d.can_act); return list && el("section", { class: "run" }, several && manifestHead(x), list); }).filter(Boolean);
    if (!out.length) return [el("p", { class: "muted", text: "Nothing to roll back to: fleetreeve has not changed anything on this host that it keeps an earlier version of." })];
    if (!d.can_act) out.push(el("p", { class: "muted", text: "You can look but not roll back here: that needs an account with the operator role, on a console set up for it." }));
    return out;
  };
  const panes = { summary, resources, versions: earlier, history: () => logView(name, true) };

  const pane = el("div", { class: "host-pane", role: "tabpanel" });
  const buttons = tabs.map(([id, label, n]) => el("button", { class: "tab", role: "tab", type: "button", onclick: () => { hostTab = id; draw(); } },
    label, n != null && el("span", { class: "tab-n", text: n })));
  function draw() {
    logWatch?.disconnect();
    buttons.forEach((b, i) => b.setAttribute("aria-selected", String(tabs[i][0] === hostTab)));
    pane.replaceChildren(...panes[hostTab]());
  }
  $("drawer-body").replaceChildren(
    el("div", { class: "host-top" },
      el("p", { class: "host-state" }, pill(state), " ", EXPLAIN[state]),
      d.can_act && el("div", { class: "host-actions" },
        el("button", { class: "button", type: "button", text: "Apply now", onclick: async () => { await ask(name, "apply"); } }),
        el("button", { class: "button is-quiet", type: "button", text: "Dry run", onclick: async () => { await ask(name, "plan"); } }),
        el("button", { class: "link", type: "button", text: canExec ? "Run a command…" : "More…", onclick: () => openRun(name) }))),
    el("div", { class: "tabs", role: "tablist", "aria-label": "Parts of this host" }, buttons),
    pane);
  draw();
}
// ---- everything applied on a host ----
// Where a resource is declared: a module, a role, or another manifest.
// A resource taken in from another host says so in where it comes from:
// "roles/lb.yaml:22 (exported by web-01.example.net at roles/web.yaml:31)".
const exportedBy = (origin) => ((origin || "").match(/ \(exported by (\S+) at /) || [])[1] || "";
function sourceOf(origin) {
  if (!origin) return { name: "Left the manifest", kind: "" };
  const path = origin.replace(/ \(exported by .*$/, "").replace(/:\d+$/, "");
  const mod = path.match(/(?:^|\/)modules\/([^/]+)\//);
  if (mod) return { name: mod[1], kind: "module" };
  return { name: path.split("/").pop().replace(/\.ya?ml$/, ""), kind: /(^|\/)roles\//.test(path) ? "role" : "manifest" };
}
const TYPE_WORDS = { file: "Files", line: "Lines in files", package: "Packages", service: "Services", exec: "Commands", user: "Users", group: "Groups" };
let appliedBy = "source";
try { appliedBy = localStorage.getItem("fleetreeve-applied-by") || "source"; } catch (e) { /* storage is optional */ }

// The full list of what the host is kept to, from its last report:
// grouped by where it is declared or by type, and filterable.
function applied(rep) {
  const all = (rep.results || []).filter((r) => !r.orphan).map((r) => {
    const cut = r.id.indexOf("["), type = cut < 0 ? r.id : r.id.slice(0, cut);
    return { r, type, title: cut < 0 ? "" : r.id.slice(cut + 1, -1), source: sourceOf(r.origin) };
  });
  if (!all.length) return null;
  const list = el("div", { class: "applied-groups" });
  const input = el("input", { type: "search", placeholder: "Filter by name, type or source", autocomplete: "off", "aria-label": "Filter the resources of this host" });
  const modes = [["source", "By source"], ["type", "By type"]].map(([mode, label]) =>
    el("button", { class: "chip", type: "button", "aria-pressed": String(appliedBy === mode), text: label, onclick: () => {
      appliedBy = mode;
      try { localStorage.setItem("fleetreeve-applied-by", mode); } catch (e) { /* storage is optional */ }
      modes.forEach((b, i) => b.setAttribute("aria-pressed", String(["source", "type"][i] === mode)));
      draw();
    } }));
  const when = ({ r }) => {
    if (r.status === "failed") return "Failed in the last run";
    if (r.status === "skipped") return "Skipped in the last run";
    if (r.status === "pending") return "Differs from the manifest";
    if (r.held) return "On hold";
    if (!r.since) return "Already as declared";
    return `${r.created ? "Created" : "Changed"} by fleetreeve ${ago((Date.now() - Date.parse(r.since)) / 1000)}`;
  };
  const icon = ({ r }) => stateIcon({ changed: "changed", pending: "drift", failed: "failed", rolledback: "failed", skipped: "stale" }[r.status] || (r.held ? "drift" : "ok"));
  function draw() {
    const q = input.value.trim().toLowerCase();
    const shown = all.filter((x) => !q || `${x.r.id} ${x.source.name} ${x.source.kind}`.toLowerCase().includes(q));
    const groups = new Map();
    for (const x of shown) {
      const key = appliedBy === "type" ? x.type : x.source.name;
      if (!groups.has(key)) groups.set(key, { key, kind: appliedBy === "type" ? "" : x.source.kind, items: [] });
      groups.get(key).items.push(x);
    }
    const sorted = [...groups.values()].sort((a, b) => b.items.length - a.items.length || a.key.localeCompare(b.key));
    list.replaceChildren(...sorted.map((g) => {
      const off = g.items.filter((x) => ["failed", "skipped", "pending"].includes(x.r.status)).length;
      const group = el("details", { class: "applied-group" },
        el("summary", {},
          el("span", { class: "applied-name", text: appliedBy === "type" ? TYPE_WORDS[g.key] || g.key : g.key }),
          g.kind && el("span", { class: "tag", text: g.kind }),
          off ? el("span", { class: "applied-off", text: `${off} not as declared` }) : null,
          el("span", { class: "applied-count", text: g.items.length })),
        g.items.map((x) => el("div", { class: "applied-row", title: x.r.origin ? `Declared in ${x.r.origin}` : "" },
          icon(x),
          el("span", { class: "applied-what" },
            appliedBy !== "type" && el("span", { class: "applied-type", text: x.type }),
            el("code", { text: x.title || x.r.id }),
            appliedBy === "type" && el("span", { class: "applied-from", text: x.source.name }),
            exportedBy(x.r.origin) && el("span", { class: "applied-from", text: `exported by ${exportedBy(x.r.origin)}` })),
          el("span", { class: "applied-when", text: when(x) }))));
      group.open = !!(q || off);
      return group;
    }));
    if (!shown.length) list.append(el("div", { class: "quiet", text: "Nothing on this host matches that filter." }));
  }
  draw();
  input.addEventListener("input", draw);
  const sources = new Set(all.map((x) => x.source.name)).size;
  return el("div", { class: "applied" },
    el("div", { class: "versions-head", text: `Everything applied on this host: ${plural(all.length, "resource")} from ${plural(sources, "source")}` }),
    el("div", { class: "applied-tools" }, el("label", { class: "search" }, input), el("div", { class: "chips" }, modes)),
    list);
}

// What the host says it can put back, with the means to ask for it.
function versions(host, rep, entry, pending, canAct) {
  const list = rep.restorable || [];
  if (!list.length) return null;
  const waiting = (kind, id) => pending.some((a) => a.kind === kind && a.resource === id && a.manifest === rep.manifest);
  const within = entry.interval_seconds ? `within ${Math.max(1, Math.round(entry.interval_seconds / 60))} minutes` : "the next time it runs";
  return el("div", { class: "versions" },
    el("div", { class: "versions-head", text: "Earlier versions kept on the host" }),
    list.map((v) => {
      const held = !!v.held, kind = held ? "release" : "rollback";
      const row = el("div", { class: "res" });
      const ask = () => {
        const question = held
          ? `Release ${v.id}? The host's next run brings it back to what the manifest says.`
          : `Roll ${v.id} back on ${host}? It is restored to how it was before the change of ${fmtDateTime(v.time)}, and then left alone until you release it.`;
        const confirmRow = el("div", { class: "confirm" }, el("p", { text: `${question} The host does this ${within}.` }),
          el("button", { class: "button is-danger", type: "button", text: held ? "Release" : "Roll back",
            onclick: () => act(host, "POST", "", { manifest: rep.manifest, kind, resource: v.id }) }),
          el("button", { class: "link", type: "button", text: "Keep as it is", onclick: () => confirmRow.remove() }));
        row.querySelector(".confirm")?.remove();
        row.append(confirmRow);
      };
      row.append(
        el("div", { class: "res-id" }, stateIcon(held ? "drift" : "changed"), el("code", { text: v.id })),
        el("div", { class: "change", text: held
          ? `On hold since ${fmtDateTime(v.held)}: rolled back by hand, and not changed by runs until released.`
          : `Last changed ${fmtDateTime(v.time)}${(v.changes || []).length ? " (" + v.changes.map((c) => c.prop).join(", ") + ")" : ""}. ${plural(v.remaining, "earlier version")} kept.` }),
        waiting(kind, v.id) ? el("div", { class: "change", text: "A request for this is waiting for the host." })
          : canAct && (held || v.remaining > 0) && el("div", { class: "actions" }, el("button", { class: "link", type: "button", text: held ? "Release…" : "Roll back…", onclick: ask })));
      return row;
    }));
}

// Ask one host for a run or dry run, then show it afresh.
async function ask(host, kind) {
  try { await call("POST", "api/run", { hosts: [host], kind }); } catch (e) { alert(`That did not work: ${e.message}`); }
  openHost(host);
}

// Send a request to the console's own backend, then show the host afresh.
async function act(host, method, suffix, body) {
  try {
    const r = await fetch("api/hosts/" + encodeURIComponent(host) + "/actions" + suffix, {
      method, headers: { "Content-Type": "application/json", "X-Fleetreeve-Console": "1" }, body: body ? JSON.stringify(body) : undefined });
    if (r.status === 401) { location.replace("login"); return; }
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
  } catch (e) {
    alert(`That did not work: ${e.message}`);
  }
  openHost(host);
}

// While someone has to choose a password of their own, the panel that
// asks for it stays: there is nothing else for them to do here.
let mustChange = false;
function closeDrawer() {
  if (mustChange) return;
  $("drawer").classList.remove("is-open"); $("drawer").setAttribute("aria-hidden", "true"); $("scrim").hidden = true;
  document.body.classList.remove("has-page");
  for (const b of document.querySelectorAll(".nav-item.is-here")) b.classList.remove("is-here");
}

// ---- tooltip ----
function tipAt(x, y, title, text) {
  const t = $("tip");
  t.replaceChildren(el("b", { text: title }), text || "");
  t.hidden = false;
  const r = t.getBoundingClientRect();
  t.style.left = Math.max(8, Math.min(window.innerWidth - r.width - 8, x - r.width / 2)) + "px";
  t.style.top = (y - r.height - 14 < 8 ? y + 18 : y - r.height - 14) + "px";
}
function tip(target, title, text) { const r = target.getBoundingClientRect(); tipAt(r.left + r.width / 2, r.top, title, text); }
function hideTip() { $("tip").hidden = true; }

// ---- who is signed in ----
async function whoami() {
  try {
    const me = await (await fetch("api/me")).json();
    canExec = !!me.can_exec;
    $("nav-run").hidden = !me.can_act;
    $("nav-secrets").hidden = !me.can_secrets;
    $("nav-inventory").hidden = !me.can_inventory;
    $("nav-modules").hidden = !me.can_inventory;
    if (!me.login) return; // a console without accounts
    $("who").hidden = false;
    $("who-name").textContent = me.user;
    $("who-role").textContent = { admin: "Manages accounts", operator: "May roll back" }[me.role] || "May look";
    $("change-password").hidden = false;
    $("nav-accounts").hidden = !me.can_manage;
    minPassword = me.min_password || 12;
    if (me.must_change) { mustChange = true; openChangePassword(); }
  } catch (_) { /* shown as unreachable by load() */ }
}

// ---- run: apply now, dry run, command ----
let canExec = false;

// What a request asks for, in words.
function describe(a) {
  return { apply: "Apply the configuration", plan: "Dry run", rollback: "Roll back", release: "Release", command: "Command" }[a.kind] || a.kind;
}

// One request and what became of it. `r` is its result, once there is one.
function requestRow(a, r, waitingNote) {
  const state = !r ? "stale" : r.status === "failed" ? "failed" : "ok";
  const head = el("div", { class: "res-id" }, stateIcon(state), el("strong", { text: a.host }), " ", describe(a),
    a.resource && el("code", { text: a.resource }));
  const row = el("div", { class: "res" }, head);
  if (a.command) row.append(el("div", { class: "change" }, el("code", { text: a.command })));
  if (!r) {
    row.append(el("div", { class: "change", text: waitingNote || "Waiting for the host. It usually picks this up within a minute." }));
    return row;
  }
  const when = ago((Date.now() - Date.parse(r.done)) / 1000);
  const verdict = a.kind === "command" ? (r.exit === 0 && r.status !== "failed" ? "Finished" : `Exit status ${r.exit}`) : r.status === "failed" ? "Failed" : "Done";
  row.append(el("div", { class: r.status === "failed" ? "err" : "change", text: `${verdict} ${when}${a.requested_by ? ", asked by " + a.requested_by : ""}. ${r.detail || ""}` }));
  if (r.output) row.append(el("pre", { class: "output", tabindex: "0", text: r.output }));
  else if (a.kind === "command" && !canExec) row.append(el("div", { class: "change", text: "Commands and their output are shown to admins only." }));
  return row;
}

let runTimer;
async function openRun(preset) {
  clearInterval(runTimer);
  openPanel("Run", "Have hosts act now instead of at their next scheduled run.");
  const roles = [...new Set(hosts.flatMap((h) => h.groups))].sort();
  const scope = el("select", { "aria-label": "Which hosts" },
    el("option", { value: "all", text: `All hosts (${hosts.length})` }),
    roles.map((g) => el("option", { value: "role:" + g, text: `Role ${g} (${hosts.filter((h) => h.groups.includes(g)).length})` })),
    hosts.map((h) => h.name).sort().map((n) => el("option", { value: "host:" + n, selected: preset === n, text: n })));
  const targets = () => scope.value === "all" ? hosts.map((h) => h.name)
    : scope.value.startsWith("role:") ? hosts.filter((h) => h.groups.includes(scope.value.slice(5))).map((h) => h.name)
    : [scope.value.slice(5)];
  const kinds = [["apply", "Apply the configuration now", "Each host does what its next scheduled run would do."],
    ["plan", "Dry run", "Nothing is changed. Shows what a run would do."]];
  if (canExec) kinds.push(["command", "Run a command", "As root, on every chosen host. Admins only; every command is logged."]);
  const command = el("textarea", { rows: "3", placeholder: "for example: systemctl status nginx --no-pager", spellcheck: "false", "aria-label": "Command" });
  const timeout = el("select", { "aria-label": "Stop the command after" }, [[30, "30 seconds"], [60, "1 minute"], [300, "5 minutes"], [600, "10 minutes"]].map(([v, t]) => el("option", { value: v, selected: v === 60, text: "Stop after " + t })));
  const commandBox = el("div", { class: "command-box", hidden: true }, command, timeout);
  const kindOf = () => form.querySelector("input[name=kind]:checked").value;
  const choices = kinds.map(([value, label, note], i) => el("label", { class: "choice" },
    el("input", { type: "radio", name: "kind", value, checked: i === 0, onchange: () => { commandBox.hidden = kindOf() !== "command"; } }),
    el("span", {}, el("strong", { text: label }), el("small", { text: note }))));
  const error = el("p", { class: "signin-error", role: "alert", hidden: true });
  const live = el("section", { class: "run", hidden: true }, el("div", { class: "run-head" }, el("strong", { text: "This request" })), el("div", { id: "run-live" }));
  const recent = el("section", { class: "run", hidden: true }, el("div", { class: "run-head" }, el("strong", { text: "Requests carried out lately" }),
    el("button", { class: "link", type: "button", text: "Every run is in the log", onclick: () => openLog() })), el("div", { id: "run-recent" }));
  const form = el("form", { class: "run-form", onsubmit: (e) => {
    e.preventDefault();
    error.hidden = true;
    const list = targets(), kind = kindOf(), cmd = command.value.trim();
    if (kind === "command" && !cmd) { error.textContent = "Enter a command."; error.hidden = false; return; }
    const n = plural(list.length, "host");
    const question = kind === "apply" ? `Apply the configuration on ${n} now?`
      : kind === "plan" ? `Do a dry run on ${n}? Nothing is changed. Until its next real run, each host is shown with what the dry run found.`
      : `Run this command as root on ${n}? ${cmd}`;
    confirmIn(form, question, kind === "command" ? "Run the command" : kind === "plan" ? "Do the dry run" : "Apply now", async () => {
      form.querySelector(".confirm")?.remove();
      try {
        const r = await call("POST", "api/run", { hosts: list, kind, command: cmd, timeout: Number(timeout.value) });
        const refused = Object.entries(r.failed || {});
        if (refused.length) { error.textContent = `Not asked of ${refused.map(([h, m]) => `${h} (${m})`).join(", ")}.`; error.hidden = false; }
        watch(r.queued || []);
      } catch (err) { error.textContent = err.message; error.hidden = false; }
    });
  } }, el("label", { class: "field" }, "On", scope), el("div", { class: "choices", role: "radiogroup", "aria-label": "What to do" }, choices), commandBox, error,
    el("button", { class: "button", type: "submit", text: "Continue…" }));
  $("drawer-body").replaceChildren(el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: "What to do, and where" })), form), live, recent);

  let mine = [];
  const refresh = async () => {
    let data;
    try { data = await call("GET", "api/actions"); } catch (_) { return; }
    const byId = new Map(data.results.map((r) => [r.id, r]));
    if (mine.length) {
      live.hidden = false;
      live.querySelector("#run-live").replaceChildren(...mine.map((a) => requestRow(a, byId.get(a.id))));
      if (mine.every((a) => byId.has(a.id))) clearInterval(runTimer);
    }
    const others = data.results.filter((r) => !mine.some((a) => a.id === r.id)).slice(0, 12);
    recent.hidden = !others.length;
    recent.querySelector("#run-recent").replaceChildren(...others.map((r) => requestRow(r, r)));
  };
  const watch = (queued) => {
    mine = queued;
    clearInterval(runTimer);
    refresh();
    runTimer = setInterval(() => { if (!$("drawer").classList.contains("is-open")) clearInterval(runTimer); else refresh(); }, 2500);
  };
  refresh();
}
$("nav-run").addEventListener("click", () => openRun());

// ---- log ----
// Every run and request, newest first; older ones load while scrolling.
let logWatch;
const REQUESTS = { apply: "Apply now", plan: "Dry run", rollback: "Rollback of", release: "Release of", command: "Command" };
// What kind of job an entry is, shown as a labelled badge with its own
// icon and colour: the host's own scheduled run, a run pushed from a
// controller, a dry run (nothing changed), or something asked for by a person.
const JOBS = {
  scheduled: { label: "Scheduled", note: "The host's own run, on its schedule or when asked to run now", icon: "M10 3.5a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13zM10 6.5V10l2.5 1.5" },
  pushed: { label: "Pushed", note: "Applied from a controller with fleetreeve apply", icon: "M10 16V4.5M5.500 9 10 4.500 14.500 9" },
  dryrun: { label: "Dry run", note: "Nothing was changed; shows what a run would do", icon: "M2.500 10s2.700-4.500 7.500-4.500S17.500 10 17.500 10s-2.700 4.500-7.500 4.500S2.500 10 2.500 10zM10 8.200a1.800 1.800 0 1 0 0 3.600 1.800 1.800 0 0 0 0-3.600z" },
  request: { label: "Request", note: "Asked for by a person, from the console or the API", icon: "M10 9.500a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM4 16.500c.700-3 3-4.500 6-4.500s5.300 1.500 6 4.500" },
};
const jobOf = (e) => e.kind === "request" || e.kind === "secret" || e.kind === "inventory" ? "request" : e.mode === "plan" ? "dryrun" : e.source === "push" ? "pushed" : "scheduled";
function jobBadge(e) {
  const kind = jobOf(e), j = JOBS[kind];
  return el("span", { class: "job is-" + kind, title: j.note },
    el("svg", { viewBox: "0 0 20 20", "aria-hidden": "true" }, el("path", { d: j.icon })), j.label);
}
function logText(e) {
  if (e.kind === "inventory") return [`Inventory changed${e.requested_by ? ", by " + e.requested_by : ""}.`, (e.detail || "").split("\n").filter(Boolean).map((l) => el("div", { class: "log-change", text: l }))];
  if (e.kind === "secret") return ["Secret ", el("code", { text: e.resource }), ` ${e.request === "removed" ? "removed" : "set"}${e.requested_by ? ", by " + e.requested_by : ""}.`];
  if (e.kind === "request") {
    const how = e.request === "command" && e.exit != null ? (e.exit === 0 ? "finished" : `exit status ${e.exit}`) : e.status;
    return [REQUESTS[e.request] || e.request, " ", e.resource && el("code", { text: e.resource }), ` ${how || ""}${e.requested_by ? ", asked by " + e.requested_by : ""}. ${e.detail || ""}`];
  }
  const s = e.summary || {}, parts = [];
  if (s.changed) parts.push(`${s.changed} changed`);
  if (s.pending) parts.push(`${plural(s.pending, "difference")} found`);
  if (s.failed) parts.push(`${s.failed} failed`);
  if (s.skipped) parts.push(`${s.skipped} skipped`);
  if (s.refreshed) parts.push(`${s.refreshed} refreshed`);
  if (s.rolled_back) parts.push(`${s.rolled_back} rolled back`);
  if (s.held) parts.push(`${s.held} on hold`);
  if (s.forgotten) parts.push(`${s.forgotten} no longer tracked`);
  const from = e.mode === "plan" && e.source === "push" ? "from a controller, " : "";
  return [`${e.manifest ? e.manifest + ": " : ""}${from}${parts.length ? parts.join(", ") : `all ${s.total ?? ""} resources as declared`}`,
    s.ms != null ? ` (${(s.ms / 1000).toFixed(1)} s)` : "", e.cached ? ", on the cached catalog" : ""];
}
function logRow(e, withHost) {
  const state = e.kind === "secret" || e.kind === "inventory" ? "changed" : e.kind === "request" ? (e.status === "failed" || (e.exit != null && e.exit !== 0) ? "failed" : "changed") : e.state === "error" ? "failed" : e.state || "ok";
  const changes = e.changes || [];
  return el("div", { class: "log-row" + (state === "ok" ? " is-quiet" : "") },
    el("time", { datetime: e.time, text: fmtTime(e.time, true) }),
    stateIcon(state),
    jobBadge(e),
    el("div", { class: "log-what" },
      el("div", {}, withHost && e.host && el("button", { class: "log-host", type: "button", text: e.host, onclick: () => openHost(e.host) }), withHost && e.host && " ", logText(e)),
      e.error && el("div", { class: "err", text: e.error }),
      changes.slice(0, 8).map((c) => el("div", { class: "log-change" }, el("code", { text: c.id }), " ",
        c.error ? el("span", { class: "err", text: c.error })
          : [(c.props || []).join("; ").replaceAll(" -> ", " → ") || (c.orphan === "remove" ? "removed: it left the manifest" : c.orphan === "keep" ? "kept: it is data" : c.orphan ? "no longer tracked" : c.held ? "on hold" : c.refresh ? "restarted or re-run" : c.status),
            c.drifted && " (was changed outside fleetreeve)"])),
      changes.length > 8 && el("div", { class: "log-change", text: `and ${changes.length - 8} more` })));
}
// The log as a list that loads older entries as one scrolls: for every
// host with a choice of host, or `fixed` to one host.
function logView(host, fixed) {
  let cursor = "", busy = false, ended = false, day = "", shown = 0, generation = 0;
  const pick = el("select", { "aria-label": "Which host", hidden: !!fixed }, el("option", { value: "", text: "All hosts" }),
    hosts.map((h) => h.name).sort().map((n) => el("option", { value: n, selected: n === host, text: n })));
  const who = () => fixed ? host : pick.value;
  const only = el("button", { class: "chip", type: "button", "aria-pressed": "false", text: "Only changes and failures" });
  const again = el("button", { class: "link", type: "button", text: "Newest" });
  const list = el("div", { class: "log" });
  const more = el("button", { class: "more", type: "button", text: "Show older" });
  const note = el("p", { class: "muted", hidden: true });
  const load = async () => {
    if (busy || ended) return;
    busy = true;
    more.textContent = "Loading…";
    const mine = generation, q = new URLSearchParams({ limit: "100" });
    if (who()) q.set("host", who());
    if (only.getAttribute("aria-pressed") === "true") q.set("only", "changes");
    if (cursor) q.set("before", cursor);
    try {
      const page = await call("GET", "api/history?" + q);
      if (mine !== generation) return;
      for (const e of page.events) {
        const d = fmtDay(e.time);
        if (d !== day) { day = d; list.append(el("h3", { class: "log-day", text: d })); }
        list.append(logRow(e, !who()));
      }
      shown += page.events.length;
      cursor = page.next;
      ended = !cursor;
      more.hidden = ended;
      note.hidden = !ended;
      note.textContent = shown ? `That is everything: ${plural(shown, "entry", "entries")}. The log starts here.` : "Nothing in the log matches this yet.";
    } catch (err) {
      if (mine !== generation) return;
      ended = true; more.hidden = true; note.hidden = false;
      note.textContent = `The log could not be loaded: ${err.message}`;
    } finally {
      if (mine === generation) { busy = false; more.textContent = "Show older"; }
    }
  };
  const restart = () => {
    generation++; cursor = ""; busy = false; ended = false; day = ""; shown = 0;
    list.replaceChildren(); more.hidden = false; note.hidden = true;
    if (!fixed) $("drawer-body").scrollTop = 0;
    load();
  };
  pick.addEventListener("change", restart);
  only.addEventListener("click", () => { only.setAttribute("aria-pressed", String(only.getAttribute("aria-pressed") !== "true")); restart(); });
  again.addEventListener("click", restart);
  more.addEventListener("click", load);
  // Reaching the end of what is shown fetches the next, older, page.
  logWatch?.disconnect();
  logWatch = new IntersectionObserver((entries) => { if (entries.some((x) => x.isIntersecting)) load(); }, { root: $("drawer-body"), rootMargin: "400px" });
  logWatch.observe(more);
  load();
  return [el("div", { class: "log-tools" }, pick, only, again), list, more, note];
}
async function openLog(host) {
  clearInterval(runTimer);
  logWatch?.disconnect();
  openPanel("Log", "Every run hosts reported and every request they carried out. Newest first; scroll down to go back in time.");
  $("drawer-body").replaceChildren(...logView(host));
}
$("nav-log").addEventListener("click", () => openLog());

// ---- accounts ----
let minPassword = 12;
const ROLES = [["viewer", "Viewer: may look"], ["operator", "Operator: may also roll back"], ["admin", "Admin: may also manage accounts"]];

// The sections of the menu open as a page of their own, beside the rail:
// they are places to work in, and so is a host. A password to change
// slides in over what one was looking at.
const PAGES = { Run: "nav-run", Log: "nav-log", Accounts: "nav-accounts", Secrets: "nav-secrets", Inventory: "nav-inventory", Modules: "nav-modules", Connections: "nav-exports" };
function showDrawer(page) {
  const d = $("drawer");
  d.classList.toggle("is-page", !!page);
  document.body.classList.toggle("has-page", !!page);
  for (const b of document.querySelectorAll(".nav-item")) b.classList.toggle("is-here", !!page && b.id === page);
  d.classList.add("is-open"); d.setAttribute("aria-hidden", "false"); $("scrim").hidden = !!page; d.focus();
  $("drawer-body").scrollTop = 0;
}
function openPanel(title, sub) {
  hideTip();
  $("drawer-title").textContent = title;
  $("drawer-sub").textContent = sub;
  $("drawer-body").replaceChildren();
  showDrawer(PAGES[title]);
}

async function call(method, path, body) {
  const r = await fetch(path, { method, headers: { "Content-Type": "application/json", "X-Fleetreeve-Console": "1" }, body: body ? JSON.stringify(body) : undefined });
  if (r.status === 401) { location.replace("login"); throw new Error("signed out"); }
  const data = r.status === 204 ? {} : await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || r.statusText);
  return data;
}

// A generated password is shown once, to pass on to its owner.
function passwordNote(name, password) {
  const copy = el("button", { class: "link", type: "button", text: "Copy", onclick: async () => {
    try { await navigator.clipboard.writeText(password); copy.textContent = "Copied"; } catch (_) { copy.textContent = "Select and copy it"; }
  } });
  return el("div", { class: "secret", role: "status" },
    el("p", {}, `Password for ${name}: `, el("code", { text: password }), " ", copy),
    el("p", { class: "muted", text: "It is shown this once. Pass it on safely: they have to replace it with one of their own when they first sign in." }));
}

async function openAccounts(note) {
  openPanel("Accounts", "Who may sign in to this console, and what they may do.");
  let data;
  try { data = await call("GET", "api/users"); } catch (e) {
    $("drawer-body").replaceChildren(el("p", { class: "err", text: `The accounts could not be loaded: ${e.message}` }));
    return;
  }
  const error = el("p", { class: "signin-error", role: "alert", hidden: true });
  const attempt = async (fn) => { error.hidden = true; try { openAccounts(await fn()); } catch (e) { error.textContent = e.message; error.hidden = false; } };
  const rows = data.users.map((u) => {
    const you = u.name === data.you;
    const role = el("select", { "aria-label": `Role of ${u.name}`, disabled: u.fixed,
      onchange: (e) => attempt(async () => { await call("PATCH", "api/users/" + encodeURIComponent(u.name), { role: e.target.value }); }) },
      ROLES.map(([value, label]) => el("option", { value, selected: value === u.role, text: label })));
    const row = el("div", { class: "res account" },
      el("div", { class: "res-id" }, u.name, you && el("span", { class: "tag", text: "you" }), u.fixed && el("span", { class: "tag", text: "set in the environment" }), u.must_change && el("span", { class: "tag", text: "has not chosen a password yet" })),
      role);
    if (!u.fixed) row.append(el("div", { class: "actions" },
      el("button", { class: "link", type: "button", text: "Reset password…", onclick: () => confirmIn(row,
        `Give ${u.name} a new password? Their current one stops working and they are signed out.`, "Reset password",
        () => attempt(async () => { const r = await call("PATCH", "api/users/" + encodeURIComponent(u.name), { reset: true }); return passwordNote(u.name, r.password); })) }),
      !you && el("button", { class: "link is-danger", type: "button", text: "Remove…", onclick: () => confirmIn(row,
        `Remove ${u.name}? They are signed out and can no longer sign in.`, "Remove account",
        () => attempt(async () => { await call("DELETE", "api/users/" + encodeURIComponent(u.name)); })) })));
    else row.append(el("p", { class: "muted", text: "A shared account from the console's settings (FLEETREEVE_DASHBOARD_AUTH). Remove it there once everyone has their own." }));
    return row;
  });
  const name = el("input", { type: "text", placeholder: "name", autocomplete: "off", autocapitalize: "none", spellcheck: "false", "aria-label": "Name of the new account" });
  const newRole = el("select", { "aria-label": "Role of the new account" }, ROLES.map(([value, label]) => el("option", { value, text: label })));
  const add = el("form", { class: "add-account", onsubmit: (e) => { e.preventDefault(); attempt(async () => {
    const r = await call("POST", "api/users", { name: name.value.trim(), role: newRole.value });
    return passwordNote(r.name, r.password);
  }); } }, name, newRole, el("button", { class: "button", type: "submit", text: "Add account" }));
  $("drawer-body").replaceChildren(...[note, error,
    el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: plural(data.users.length, "account") })), rows),
    el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: "Add an account" })),
      el("div", { class: "res" }, add, el("p", { class: "muted", text: "The password is generated and shown to you once." })))].filter(Boolean));
}

function confirmIn(row, question, label, go) {
  row.querySelector(".confirm")?.remove();
  const box = el("div", { class: "confirm" }, el("p", { text: question }),
    el("button", { class: "button is-danger", type: "button", text: label, onclick: go }),
    el("button", { class: "link", type: "button", text: "Keep as it is", onclick: () => box.remove() }));
  row.append(box);
}

function openChangePassword() {
  if (mustChange) openPanel("Choose your own password", "The password you signed in with was made for you. Replace it with one only you know; then the console opens.");
  else openPanel("Change password", "Replace the password you sign in with.");
  $("drawer-close").hidden = mustChange; // nothing to close it for
  const field = (label, auto) => { const i = el("input", { type: "password", autocomplete: auto, required: true }); return [el("label", {}, label, i), i]; };
  const [l1, current] = field(mustChange ? "The password you were given" : "Current password", "current-password");
  const [l2, next] = field(`New password (at least ${minPassword} characters)`, "new-password");
  const [l3, again] = field("New password, again", "new-password");
  const error = el("p", { class: "signin-error", role: "alert", hidden: true });
  const form = el("form", { class: "password-form", onsubmit: async (e) => {
    e.preventDefault();
    error.hidden = true;
    const problem = next.value.length < minPassword ? `The new password needs at least ${minPassword} characters.` : next.value !== again.value ? "The two new passwords are not the same." : "";
    if (problem) { error.textContent = problem; error.hidden = false; return; }
    try {
      await call("POST", "api/password", { current: current.value, new: next.value });
      if (mustChange) { location.reload(); return; } // now there is something to show
      $("drawer-body").replaceChildren(el("p", { class: "all-clear" }, stateIcon("ok"), "Your password is changed. Other devices you were signed in on are signed out."));
    } catch (err) { error.textContent = err.message; error.hidden = false; }
  } }, l1, l2, l3, error, el("button", { class: "button", type: "submit", text: "Change password" }));
  $("drawer-body").replaceChildren(form);
  current.focus();
}
$("nav-accounts").addEventListener("click", () => openAccounts());

// ---- secrets ----
// Named, set and removed here; never shown. The server has no way to
// read a value back, so there is nothing this page could leak.
function secretField(label) {
  // One line, hidden while typed, is what most secrets are. A key or a
  // certificate has several lines, and those can only be typed in sight.
  let input = el("input", { type: "password", autocomplete: "new-password", spellcheck: "false", placeholder: "value", "aria-label": label });
  const wrap = el("div", { class: "secret-value" }, input);
  const more = el("button", { class: "link", type: "button", text: "Several lines (a key, a certificate)…", onclick: () => {
    const area = el("textarea", { rows: "5", autocomplete: "off", spellcheck: "false", placeholder: "value", "aria-label": label });
    area.value = input.value; input.replaceWith(area); input = area; more.remove(); area.focus();
  } });
  wrap.append(more);
  return { wrap, value: () => input.value, focus: () => input.focus() };
}

function secretUse(name) {
  const text = `{{ secret "${name}" }}`;
  const copy = el("button", { class: "link", type: "button", text: "Copy", onclick: async () => {
    try { await navigator.clipboard.writeText(text); copy.textContent = "Copied"; } catch (_) { copy.textContent = "Select and copy it"; }
  } });
  return el("div", { class: "change" }, "Use it as ", el("code", { text: text }), " ", copy);
}

async function openSecrets(note) {
  openPanel("Secrets", "Passwords, tokens and keys that manifests ask for by name. They are kept in Vault and are never shown here.");
  let data;
  try { data = await call("GET", "api/secrets"); } catch (e) {
    $("drawer-body").replaceChildren(el("p", { class: "err", text: `The secrets could not be listed: ${e.message}` }));
    return;
  }
  if (!data.available) {
    $("drawer-body").replaceChildren(el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: "Secrets cannot be kept yet" })),
      el("div", { class: "res" }, el("p", { text: data.reason || "The server did not say why." }))));
    return;
  }
  const error = el("p", { class: "signin-error", role: "alert", hidden: true });
  const attempt = async (fn) => { error.hidden = true; try { openSecrets(await fn()); } catch (e) { error.textContent = e.message; error.hidden = false; } };
  const said = (text) => el("div", { class: "secret", role: "status" }, el("p", { text }));
  const path = (name) => "api/secrets/" + name.split("/").map(encodeURIComponent).join("/");
  const rows = data.secrets.map((s) => {
    const row = el("div", { class: "res" },
      el("div", { class: "res-id" }, el("code", { text: s.name })),
      el("small", { text: s.updated ? `Last set ${ago((Date.now() - Date.parse(s.updated)) / 1000)}${s.version > 1 ? `, ${s.version} times in all` : ""}` : "" }),
      secretUse(s.name));
    row.append(el("div", { class: "actions" },
      el("button", { class: "link", type: "button", text: "Replace value…", onclick: () => {
        row.querySelector(".confirm")?.remove();
        const f = secretField(`New value of ${s.name}`);
        const box = el("form", { class: "confirm", onsubmit: (e) => { e.preventDefault(); attempt(async () => {
          if (!f.value()) throw new Error("Enter the new value.");
          await call("PUT", path(s.name), { value: f.value() });
          return said(`${s.name} has its new value. Hosts get it at their next run.`);
        }); } }, el("p", { text: `The new value of ${s.name}. The current one cannot be shown, and is replaced.` }), f.wrap,
          el("button", { class: "button", type: "submit", text: "Replace value" }),
          el("button", { class: "link", type: "button", text: "Keep as it is", onclick: () => box.remove() }));
        row.append(box); f.focus();
      } }),
      el("button", { class: "link is-danger", type: "button", text: "Remove…", onclick: () => confirmIn(row,
        `Remove ${s.name}? Manifests that ask for it stop compiling; hosts keep running with what they last got.`, "Remove secret",
        () => attempt(async () => { await call("DELETE", path(s.name)); return said(`${s.name} is removed.`); })) })));
    return row;
  });
  const name = el("input", { type: "text", placeholder: "name, for example mail/app-password", autocomplete: "off", autocapitalize: "none", spellcheck: "false", "aria-label": "Name of the new secret" });
  const field = secretField("Value of the new secret");
  const add = el("form", { class: "add-secret", onsubmit: (e) => { e.preventDefault(); attempt(async () => {
    const n = name.value.trim();
    if (!n) throw new Error("Give the secret a name.");
    if (n.length > 200 || n.includes("..") || !/^[A-Za-z0-9][A-Za-z0-9_.-]*(\/[A-Za-z0-9][A-Za-z0-9_.-]*)*$/.test(n)) throw new Error("A name is words of letters, digits, _ . and -, separated by /: for example mail/app-password.");
    if (data.secrets.some((s) => s.name === n)) throw new Error(`${n} exists already. Replace its value in the list above.`);
    if (!field.value()) throw new Error("Enter its value.");
    await call("PUT", path(n), { value: field.value() });
    return el("div", { class: "secret", role: "status" }, el("p", { text: `${n} is kept.` }), secretUse(n));
  }); } }, name, field.wrap, el("button", { class: "button", type: "submit", text: "Add secret" }));
  $("drawer-body").replaceChildren(...[note, error,
    el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: data.secrets.length ? plural(data.secrets.length, "secret") : "No secrets yet" })),
      rows.length ? rows : [el("div", { class: "res" }, el("p", { class: "muted", text: "Add one below, then ask for it in a manifest or in data." }))]),
    el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: "Add a secret" })),
      el("div", { class: "res" }, add, el("p", { class: "muted", text: "Names are words separated by /. A value can be replaced later, but not read back: keep your own copy where you keep such things." })))].filter(Boolean));
}
// A field: what it is on the left, the thing itself on the right.
const invField = (label, ...kids) => el("div", { class: "inv-field" }, el("div", { class: "inv-label", text: label }), el("div", { class: "inv-field-body" }, ...kids));

// ---- inventory ----
// The inventory as it is written: groups, their hosts, the modules and
// variables of each. Changes are made to a copy here; nothing reaches the
// server's file until they were looked at, per host, and saved.
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
// A variable's value as it is typed: JSON where it reads as JSON (a
// number, true, a list, a mapping), and text otherwise.
const varText = (v) => typeof v === "string" && !looksJSON(v) ? v : JSON.stringify(v);
function looksJSON(s) { try { JSON.parse(s); return true; } catch (_) { return false; } }
const varValue = (s) => { try { return JSON.parse(s); } catch (_) { return s; } };

function inventoryChanges(was, now) {
  const out = [], by = (l) => Object.fromEntries(l.map((x) => [x.name, x]));
  const wh = by(was.hosts), wg = by(was.groups), nh = by(now.hosts), ng = by(now.groups);
  for (const h of now.hosts) {
    const o = wh[h.name], c = { kind: "host", name: h.name };
    if (!o || o.address !== h.address) if (o || h.address) c.address = h.address;
    if (!same(o ? o.modules : [], h.modules)) c.modules = h.modules;
    if (!same(o ? o.vars : {}, h.vars)) c.vars = h.vars;
    if (!o || Object.keys(c).length > 2) out.push(c);
  }
  for (const g of now.groups) {
    const o = wg[g.name], c = { kind: "group", name: g.name };
    if (!o || !same(o.hosts, g.hosts)) c.hosts = g.hosts;
    if (!same(o ? o.modules : [], g.modules)) c.modules = g.modules;
    if (!same(o ? o.vars : {}, g.vars)) c.vars = g.vars;
    if (!o || Object.keys(c).length > 2) out.push(c);
  }
  for (const g of was.groups) if (!ng[g.name]) out.push({ kind: "group", name: g.name, remove: true });
  for (const h of was.hosts) if (!nh[h.name]) out.push({ kind: "host", name: h.name, remove: true });
  if (!same(was.vars, now.vars)) out.push({ kind: "vars", vars: now.vars });
  return out;
}

function changeText(c, was) {
  const what = c.kind === "vars" ? "Variables for all hosts" : `${c.kind === "group" ? "Group" : "Host"} ${c.name}`;
  if (c.remove) return `${what}: taken out of the inventory`;
  const old = (c.kind === "vars" ? was : was[c.kind + "s"].find((x) => x.name === c.name)) || {};
  const parts = old.name || c.kind === "vars" ? [] : ["new"];
  const moved = (now, before, noun) => {
    const plus = now.filter((x) => !before.includes(x)), minus = before.filter((x) => !now.includes(x));
    if (plus.length) parts.push(`gets ${noun}${plus.length > 1 ? "s" : ""} ${plus.join(", ")}`);
    if (minus.length) parts.push(`loses ${noun}${minus.length > 1 ? "s" : ""} ${minus.join(", ")}`);
  };
  if (c.hosts) moved(c.hosts, old.hosts || [], "host");
  if (c.modules) moved(c.modules, old.modules || [], "module");
  if (c.address != null) parts.push(c.address ? `reached at ${c.address}` : "reached by its name");
  if (c.vars) {
    const before = old.vars || {};
    const set = Object.keys(c.vars).filter((k) => !same(before[k], c.vars[k])), gone = Object.keys(before).filter((k) => !(k in c.vars));
    if (set.length) parts.push(`sets ${set.join(", ")}`);
    if (gone.length) parts.push(`drops ${gone.join(", ")}`);
  }
  return `${what}: ${parts.join("; ") || "added"}`;
}

async function openInventory(note, draft) {
  openPanel("Inventory", "Which hosts there are, the groups they are in, and the modules and variables each gets. Saved in the server's inventory file.");
  const body = $("drawer-body");
  let data;
  try { data = await call("GET", "api/inventory"); } catch (e) {
    body.replaceChildren(el("p", { class: "err", text: `The inventory could not be read: ${e.message}` }));
    return;
  }
  const was = { vars: data.vars, groups: data.groups, hosts: data.hosts };
  const now = draft || JSON.parse(JSON.stringify(was));
  const error = el("p", { class: "signin-error", role: "alert", hidden: true });
  const fail = (msg) => { error.textContent = msg; error.hidden = false; error.scrollIntoView({ block: "nearest" }); };
  const settings = [...new Set(data.modules.flatMap((m) => Object.keys(m.settings || {})))].sort();
  const defaults = Object.assign({}, ...data.modules.map((m) => m.settings || {}));
  const moduleChoices = data.modules.flatMap((m) => m.roles.map((r) => ({ value: r === "main" ? m.name : `${m.name}/${r}`, title: m.description || "" })));
  const edit = data.writable;

  const tags = (list, remove, empty) => el("div", { class: "inv-tags" },
    list.length ? list.map((x) => el("span", { class: "tag" }, x, edit && el("button", { type: "button", "aria-label": `Take ${x} out`, title: `Take ${x} out`, text: "×", onclick: () => remove(x) })))
      : el("span", { class: "muted", text: empty }));
  const picker = (label, choices, add) => {
    if (!edit || !choices.length) return null;
    const sel = el("select", { "aria-label": label, onchange: () => { if (sel.value) add(sel.value); } }, el("option", { value: "", text: label }),
      choices.map((c) => el("option", { value: c.value ?? c, text: c.value ?? c, title: c.title })));
    return sel;
  };
  const without = (list, x) => { list.splice(list.indexOf(x), 1); render(); };
  // Only what would be new is offered: not a module the host has already,
  // by the manifest, a group or another module - nor, for a group, one
  // that every host in it has.
  const field = invField;
  const modulesOf = (o, label, inUse) => field(label || "Modules",
    tags(o.modules, (m) => without(o.modules, m), "none"),
    picker("Give a module…", moduleChoices.filter((c) => !o.modules.includes(c.value) && !(inUse && inUse.has(c.value))), (m) => { o.modules.push(m); render(); }));
  const varsOf = (o, id, bare) => {
    const rows = Object.keys(o.vars).map((k) => {
      const value = el("input", { type: "text", value: varText(o.vars[k]), spellcheck: "false", "aria-label": `Value of ${k}`, disabled: !edit, onchange: () => { o.vars[k] = varValue(value.value); render(); } });
      return el("div", { class: "inv-var" }, el("code", { text: k }), value,
        edit && el("button", { class: "link is-danger", type: "button", text: "Remove", onclick: () => { delete o.vars[k]; render(); } }));
    });
    const name = el("input", { type: "text", placeholder: "variable", list: "inv-settings", spellcheck: "false", autocapitalize: "none", "aria-label": "Name of a new variable",
      onchange: () => { if (name.value in defaults && !value.value) value.value = varText(defaults[name.value]); } });
    const value = el("input", { type: "text", placeholder: "value", spellcheck: "false", "aria-label": "Its value" });
    const add = edit && el("form", { class: "inv-var", onsubmit: (e) => { e.preventDefault();
      const k = name.value.trim();
      if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(k)) return fail("A variable's name is letters, digits and _, not starting with a digit.");
      if (k in o.vars) return fail(`${k} is there already: change its value above.`);
      o.vars[k] = varValue(value.value); render();
    } }, name, value, el("button", { class: "link", type: "submit", text: "Add" }));
    const parts = [...rows, !rows.length && !edit && el("span", { class: "muted", text: "none" }), add];
    return bare ? parts : field("Variables", ...parts);
  };
  // What a host has as things are saved: every module its configuration
  // includes, whoever asks for it - the manifest, a group, another module.
  const has = data.host_modules || {};
  const moduleName = (m) => m.role === "main" ? m.module : `${m.module}/${m.role}`;
  const hasNow = (h) => {
    const list = has[h.name];
    if (!list) return was.hosts.some((x) => x.name === h.name) ? field("Has now", el("span", { class: "muted", text: "Not known until the host has checked in." })) : null;
    return field("Has now, as saved", !list.length && el("span", { class: "muted", text: "no modules" }),
      ...list.map((m) => el("div", { class: "inv-has" }, el("code", { text: moduleName(m) }),
        el("small", { text: m.inventory ? m.from.replace("inventory, ", "the inventory: ") : m.direct ? `the manifest (${m.from})` : `through ${(m.from.match(/modules\/([^/]+)\//) || [])[1] || m.from}` }))));
  };
  // usedBy: the modules a host has as saved, and those it gets by what
  // is being changed here - its own and its groups'.
  const usedBy = (name) => new Set([...(has[name] || []).map(moduleName),
    ...(now.hosts.find((h) => h.name === name)?.modules || []),
    ...now.groups.filter((g) => g.hosts.includes(name)).flatMap((g) => g.modules)]);
  // Groups and hosts are folded to a line; the ones that were opened stay open.
  const open = new Set();
  const count = (n, one) => n ? plural(n, one) : null;
  const fold = (id, isNew, name, summary, ...kids) => {
    const d = el("details", { class: "res inv-fold", "data-id": id, open: open.has(id) || isNew },
      el("summary", {}, el("code", { text: name }), isNew && el("span", { class: "tag", text: "new" }), el("small", { text: summary.filter(Boolean).join(" · ") })), ...kids);
    return d;
  };

  function render() {
    const top = body.scrollTop;
    for (const d of body.querySelectorAll("details.inv-fold")) d.open ? open.add(d.dataset.id) : open.delete(d.dataset.id);
    error.hidden = true;
    const changes = inventoryChanges(was, now);
    const bar = changes.length ? el("div", { class: "inv-pending", role: "status" },
      el("strong", { text: `${plural(changes.length, "change")} not saved yet` }),
      el("button", { class: "button", type: "button", text: "Review and save…", onclick: () => review(changes) }),
      el("button", { class: "link", type: "button", text: "Discard", onclick: () => openInventory() })) : null;
    const groups = now.groups.map((g) => {
      const row = fold("g:" + g.name, !was.groups.some((x) => x.name === g.name), g.name,
        [g.hosts.length ? plural(g.hosts.length, "host") : "no hosts", count(g.modules.length, "module"), count(Object.keys(g.vars).length, "variable")],
        field("Hosts", tags(g.hosts, (h) => without(g.hosts, h), "none yet"),
          picker("Put a host in…", now.hosts.map((h) => h.name).filter((h) => !g.hosts.includes(h)), (h) => { g.hosts.push(h); render(); })),
        modulesOf(g, null, g.hosts.length ? g.hosts.map(usedBy).reduce((all, one) => new Set([...all].filter((m) => one.has(m)))) : null), varsOf(g, "g:" + g.name));
      if (edit) row.append(el("div", { class: "actions" }, el("button", { class: "link is-danger", type: "button", text: "Remove group…", onclick: () => confirmIn(row,
        `Remove the group ${g.name}? Its ${plural(g.hosts.length, "host")} stay in the inventory and lose what the group gave them.`, "Remove group",
        () => { now.groups.splice(now.groups.indexOf(g), 1); render(); }) })));
      return row;
    });
    const gname = el("input", { type: "text", placeholder: "name, for example web", autocapitalize: "none", spellcheck: "false", "aria-label": "Name of the new group" });
    const addGroup = edit && el("form", { class: "inv-add", onsubmit: (e) => { e.preventDefault();
      const n = gname.value.trim();
      if (!/^[A-Za-z_][A-Za-z0-9_-]*$/.test(n) || n === "all") return fail("A group's name is letters, digits, _ and -, starting with a letter, and not \"all\".");
      if (now.groups.some((g) => g.name === n) || now.hosts.some((h) => h.name === n)) return fail(`${n} is there already.`);
      now.groups.push({ name: n, hosts: [], modules: [], vars: {} }); render();
    } }, gname, el("button", { class: "button is-quiet", type: "submit", text: "Add group" }));
    const hosts = now.hosts.map((h) => {
      const address = el("input", { type: "text", value: h.address, placeholder: "its name", spellcheck: "false", "aria-label": `Address of ${h.name}`, disabled: !edit,
        onchange: () => { h.address = address.value.trim(); render(); } });
      const inGroups = now.groups.filter((g) => g.hosts.includes(h.name)).map((g) => g.name);
      const row = fold("h:" + h.name, !was.hosts.some((x) => x.name === h.name), h.name,
        [inGroups.length ? inGroups.join(", ") : "in no group", h.address, count((has[h.name] || h.modules).length, "module"), count(Object.keys(h.vars).length, "variable")],
        field("Reached at", address),
        modulesOf(h, "Modules of its own", usedBy(h.name)), hasNow(h), varsOf(h, "h:" + h.name));
      if (edit) row.append(el("div", { class: "actions" }, el("button", { class: "link is-danger", type: "button", text: "Remove host…", onclick: () => confirmIn(row,
        `Take ${h.name} out of the inventory? It gets no configuration any more; what is on it stays as it is.`, "Remove host",
        () => { now.hosts.splice(now.hosts.indexOf(h), 1); for (const g of now.groups) if (g.hosts.includes(h.name)) g.hosts.splice(g.hosts.indexOf(h.name), 1); render(); }) })));
      return row;
    });
    const hname = el("input", { type: "text", placeholder: "full name, for example web1.example.com", autocapitalize: "none", spellcheck: "false", "aria-label": "Full name of the new host" });
    const addHost = edit && el("form", { class: "inv-add", onsubmit: (e) => { e.preventDefault();
      const n = hname.value.trim().toLowerCase();
      if (!/^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/.test(n) || /\.\d+$/.test(n)) return fail("A host is called by its full name, with its domain: web1.example.com. An address goes in \"Reached at\".");
      if (now.hosts.some((h) => h.name === n) || now.groups.some((g) => g.name === n)) return fail(`${n} is there already.`);
      now.hosts.push({ name: n, address: "", groups: [], modules: [], vars: {} }); render();
    } }, hname, el("button", { class: "button is-quiet", type: "submit", text: "Add host" }));
    const registered = (data.registered || []).filter((r) => !now.hosts.some((h) => h.name === r.name)).map((r) => el("div", { class: "res" },
      el("div", { class: "res-id" }, el("code", { text: r.name }), el("span", { class: "tag", text: "enrolled" })),
      el("small", { text: `Not in the inventory file: the server keeps it since it was enrolled${(r.groups || []).length ? `, in ${r.groups.join(", ")}` : ""}.` }),
      edit && el("div", { class: "actions" }, el("button", { class: "link", type: "button", text: "Put it in the inventory", onclick: () => {
        now.hosts.push({ name: r.name, address: "", groups: [], modules: [], vars: {} });
        for (const g of now.groups) if ((r.groups || []).includes(g.name)) g.hosts.push(r.name);
        render();
      } }))));
    body.replaceChildren(...[note, !edit && el("div", { class: "inv-pending is-locked", role: "status" }, el("strong", { text: "The inventory can be read here, not changed" }), el("p", { text: data.reason })),
      bar, error,
      el("datalist", { id: "inv-settings" }, settings.map((s) => el("option", { value: s }))),
      el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: now.groups.length ? plural(now.groups.length, "group") : "No groups yet" }),
        el("small", { class: "muted", text: "A host gets the modules and variables of every group it is in." })), groups,
        addGroup && el("div", { class: "res" }, addGroup)),
      el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: plural(now.hosts.length, "host") }),
        el("small", { class: "muted", text: "Adding a host here lets it in; fleetreeve enroll sets it up." })), hosts, registered,
        addHost && el("div", { class: "res" }, addHost)),
      el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: "Variables for all hosts" })),
        el("div", { class: "res" }, varsOf(now, "all", true))),
      el("p", { class: "muted", text: "A value is text, or JSON for anything else: 8080, true, [\"a\", \"b\"], {\"key\": \"value\"}. A group's variables go over those for all hosts, a host's own over its groups'. Data files (data/) are not shown here." })].filter(Boolean));
    body.scrollTop = top;
    note = null;
  }

  async function review(changes) {
    const top = body.scrollTop;
    let res;
    try { res = await call("POST", "api/inventory", { version: data.version, changes, dry_run: true }); } catch (e) { return fail(e.message); }
    const blocked = res.hosts.some((h) => h.error);
    const removes = res.hosts.reduce((n, h) => n + h.removed.length, 0);
    const list = (title, ids, cls) => ids.length ? el("details", { class: "inv-effect " + cls }, el("summary", { text: title }), ids.map((id) => el("div", {}, el("code", { text: id })))) : null;
    const hosts = res.hosts.map((h) => el("div", { class: "res" },
      el("div", { class: "res-id" }, el("code", { text: h.host }), h.new && el("span", { class: "tag", text: "new" }), h.gone && el("span", { class: "tag", text: "leaves" })),
      h.error && el("div", { class: "err", text: `Its configuration cannot be worked out with this change: ${h.error}` }),
      h.note && el("small", { text: h.note[0].toUpperCase() + h.note.slice(1) + "." }),
      list(`Gets ${plural(h.added.length, "resource")}`, h.added, "is-added"),
      list(`Loses ${plural(h.removed.length, "resource")}: removed from the host, where fleetreeve put them there`, h.removed, "is-removed"),
      list(`${plural(h.changed.length, "resource")} with other values`, h.changed, "is-changed")));
    const save = el("button", { class: "button" + (removes ? " is-danger" : ""), type: "button", disabled: blocked, text: removes ? `Save, and have ${plural(removes, "resource")} removed` : "Save changes", onclick: async () => {
      save.disabled = true;
      try {
        await call("POST", "api/inventory", { version: data.version, changes });
        openInventory(el("div", { class: "secret", role: "status" }, el("p", { text: `${plural(changes.length, "change")} saved in the inventory. Hosts follow at their next run; "Apply now" under Run does it at once.` })));
      } catch (e) { save.disabled = false; fail(e.message); }
    } });
    body.replaceChildren(error,
      el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: `${plural(changes.length, "change")} to the inventory` })),
        changes.map((c) => el("div", { class: "res" }, el("div", { class: "change", text: changeText(c, was) })))),
      el("section", { class: "run" }, el("div", { class: "run-head" }, el("strong", { text: res.hosts.length ? `What it means for ${plural(res.hosts.length, "host")}` : "Nothing changes on any host" }),
        el("small", { class: "muted", text: `${plural(res.checked, "host")} checked` })),
        res.hosts.length ? hosts : el("div", { class: "res" }, el("p", { class: "muted", text: "No host gets, loses or changes a resource by this." }))),
      el("div", { class: "actions" }, save, el("button", { class: "link", type: "button", text: "Back to the changes", onclick: () => { render(); body.scrollTop = top; } })),
      blocked ? el("p", { class: "err", text: "Not to be saved as it is: a host would be left without a configuration that can be worked out." }) : null);
    body.scrollTop = 0;
  }
  render();
}
// ---- modules ----
// What is installed: each module, who has it, and its settings - the
// module's own values and where the project gives others. To read; the
// inventory page is where a module is given to a group or a host.
async function openModules() {
  openPanel("Modules", "The modules installed in this project: what each does, which hosts have it, and its settings with the values your project gives them.");
  const body = $("drawer-body");
  let data;
  try { data = await call("GET", "api/modules"); } catch (e) {
    body.replaceChildren(el("p", { class: "err", text: `The modules could not be read: ${e.message}` }));
    return;
  }
  const some = (list, n = 6) => list.length > n ? `${list.slice(0, n).join(", ")} and ${list.length - n} more` : list.join(", ");
  const giver = (u) => u.from.startsWith("inventory, ") ? "the inventory: " + u.from.slice(11) : u.direct ? `the manifest (${u.from})` : `through ${(u.from.match(/modules\/([^/]+)\//) || [])[1] || u.from}`;
  const find = el("input", { type: "search", placeholder: "Find a module, a variable or a type", "aria-label": "Find a module, a variable or a type", spellcheck: "false", autocapitalize: "none", oninput: () => draw() });
  const list = el("section", { class: "run" });
  const opened = new Set();
  function draw() {
    for (const d of list.querySelectorAll("details.inv-fold")) d.open ? opened.add(d.dataset.id) : opened.delete(d.dataset.id);
    const q = find.value.trim().toLowerCase();
    const hit = (s) => !q || String(s || "").toLowerCase().includes(q);
    const shown = data.modules.filter((m) => hit(m.name) || hit(m.description) || m.settings.some((s) => hit(s.name) || hit(s.description)) || m.types.some((t) => hit(t.name)));
    const rows = shown.map((m) => {
      const hosts = [...new Set(m.used_by.map((u) => u.host))];
      const by = new Map();
      for (const u of m.used_by) { const k = giver(u) + (u.role !== "main" ? `, role ${u.role}` : ""); by.set(k, [...(by.get(k) || []), u.host]); }
      const typeHosts = [...new Set(m.types.flatMap((t) => t.hosts || []))];
      const whole = hit(m.name) || hit(m.description);
      const settings = m.settings.filter((s) => whole || hit(s.name) || hit(s.description));
      const types = m.types.filter((t) => whole || hit(t.name));
      return el("details", { class: "res inv-fold", "data-id": m.name, open: opened.has(m.name) || (!!q && shown.length <= 3) },
        el("summary", {}, el("code", { text: m.name }), m.version && el("span", { class: "tag", text: m.version }),
          el("small", { text: hosts.length ? `on ${plural(hosts.length, "host")}` : typeHosts.length ? `its types on ${plural(typeHosts.length, "host")}` : "installed, on no host" })),
        m.description && el("p", { text: m.description }),
        m.source && el("div", { class: "muted", text: `Fetched as ${m.pinned || "?"} from ${m.source}${m.commit ? ` (commit ${m.commit.slice(0, 10)})` : ""}` }),
        m.roles.length > 1 && el("div", { class: "muted", text: `Roles: ${m.roles.join(", ")}` }),
        invField("On", by.size ? [...by.entries()].map(([k, hs]) => el("div", { class: "inv-has" }, el("span", { text: some(hs, 4) }), el("small", { text: k })))
          : el("span", { class: "muted", text: !m.roles.length ? "It brings resource types only: manifests use those." : typeHosts.length ? "No host has it as a whole; its resource types are used, see below." : "No host has it. Give it to a group or a host under Inventory." })),
        invField(settings.length ? `Settings (${settings.length})` : "Settings", settings.length ? settings.map((s) => el("div", { class: "mod-setting" },
          el("div", {}, el("code", { text: s.name }), s.description && el("small", { text: " " + s.description })),
          el("div", { class: "mod-value" }, el("span", { class: "muted", text: "The module's own" }), el("code", { text: varText(s.default) })),
          s.set.map((v) => el("div", { class: "mod-value is-set" }, el("span", {}, v.where, el("small", { text: ` for ${some(v.hosts, 3)}` })), el("code", { text: varText(v.value) })))))
          : el("span", { class: "muted", text: m.settings.length ? "None with that in its name." : "It has none." })),
        types.length ? invField(`Resource types (${types.length})`,
          types.map((t) => el("details", { class: "inv-effect" }, el("summary", {}, el("code", { text: t.name }), " ", el("small", { text: `${t.kind === "script" ? "runs on the host" : "made of other resources"}${(t.hosts || []).length ? `, used on ${some(t.hosts, 3)}` : ", not used"}` })),
            t.description && el("div", { text: t.description }),
            t.params.map((p) => el("div", {}, el("code", { text: p.name }), el("small", { text: ` ${p.type}${p.required ? ", required" : p.default != null ? `, ${varText(p.default)} when not given` : ""}${p.description ? ". " + p.description : ""}` })))))) : null);
    });
    list.replaceChildren(el("div", { class: "run-head" }, el("strong", { text: q ? `${shown.length} of ${plural(data.modules.length, "module")}` : plural(data.modules.length, "module") }),
      el("small", { class: "muted", text: `${plural(data.hosts, "host")} looked at` })),
      ...(rows.length ? rows : [el("div", { class: "res" }, el("p", { class: "muted", text: data.modules.length ? "Nothing with that in its name." : "No modules are installed. On the server: fleetreeve module add <name>." }))]));
  }
  draw();
  body.replaceChildren(...[el("div", { class: "inv-add" }, find),
    data.unknown.length ? el("div", { class: "inv-pending is-locked", role: "status" }, el("strong", { text: `Not known for ${plural(data.unknown.length, "host")}` }),
      el("p", { text: `${some(data.unknown)}: ${data.unknown.length === 1 ? "it has" : "they have"} not checked in yet, so what ${data.unknown.length === 1 ? "it has" : "they have"} is not counted below.` })) : null,
    list,
    el("p", { class: "muted", text: "Values are shown as they are written in your project; a secret shows as the line that asks for it. A setting is changed where it is set: in the data files, or for a group or a host under Inventory. Modules are installed and updated on the server, with fleetreeve module." })].filter(Boolean));
}
// ---- exported resources ----
// What hosts offer each other: per tag, who exports what, who took it
// in, and who has yet to catch up.
// The picture of it: a lane per tag, from the hosts that export, through
// the server that keeps it, to the hosts that collect. What moves has
// been taken in; a dotted line waits for a host's next run, or for a host
// to collect it at all. Identity is the lane and its labels; colour only
// says which of those three it is.
function exportsMap(groups, onTag) {
  const W = 960, ROW = 56, BOX = 44, LX = 24, BW = 220, MX = 380, MW = 200, PX = 400, PW = 160, RX = W - LX - BW, HEAD = 46;
  const names = new Set(groups.flatMap((g) => [...g.exports.map((e) => e.host), ...g.collects.map((c) => c.host)]));
  const shorts = [...names].map((n) => n.split(".")[0]);
  const unique = new Set(shorts).size === shorts.length;
  const short = (n) => { const t = unique ? n.split(".")[0] : n; return t.length > 27 ? t.slice(0, 26) + "…" : t; };
  const svg = el("svg", { class: "exp-map", viewBox: `0 0 ${W} 100`, role: "img" });
  const text = (x, y, cls, t) => el("text", { x, y, class: cls, text: t });
  const lines = [], boxes = [], said = [];
  let y = HEAD, moving = 0;
  for (const g of groups) {
    // Left: who exports. Right: who collects. More than four become one.
    const by = new Map();
    for (const e of g.exports) by.set(e.host, (by.get(e.host) || 0) + 1);
    let left = [...by.entries()].map(([host, n]) => ({ host, name: short(host), sub: n > 1 ? plural(n, "resource") : "" }));
    if (left.length > 4) left = [{ name: plural(left.length, "host"), sub: plural(g.exports.length, "resource"), stack: true }];
    if (!left.length) left = [{ name: "No host yet", sub: "nothing is exported", none: true }];
    const cs = new Map();
    for (const c of g.collects) { const o = cs.get(c.host) || { host: c.host, took: 0, behind: false }; o.took += c.took.length; o.behind = o.behind || c.behind; cs.set(c.host, o); }
    const all = [...cs.values()], late = all.filter((c) => c.behind), fine = all.filter((c) => !c.behind);
    const one = (c) => ({ host: c.host, name: short(c.host), sub: c.behind ? "catching up" : c.took ? `${c.took} taken in` : "nothing to take in yet", wait: c.behind });
    let right = all.length <= 4 ? all.map(one) : [
      ...(fine.length ? [{ name: plural(fine.length, "host"), sub: "up to date", stack: true }] : []),
      ...(late.length > 3 ? [{ name: plural(late.length, "host"), sub: "catching up", stack: true, wait: true }] : late.map(one))];
    if (!right.length) right = [{ name: "No host", sub: "applied nowhere", none: true }];
    const h = Math.max(left.length, right.length) * ROW + 40, cy = y + h / 2 - 8;
    const at = (i, n) => cy + (i - (n - 1) / 2) * ROW;
    left.forEach((b, i) => {
      const by = at(i, left.length);
      if (!b.none) lines.push({ d: `M${LX + BW} ${by}C${(LX + BW + PX) / 2} ${by} ${(LX + BW + PX) / 2} ${cy} ${PX} ${cy}`, cls: "is-flow" });
      boxes.push({ ...b, x: LX, y: by });
    });
    right.forEach((b, i) => {
      const by = at(i, right.length);
      if (g.exports.length) lines.push({ d: `M${PX + PW} ${cy}C${(PX + PW + RX) / 2} ${cy} ${(PX + PW + RX) / 2} ${by} ${RX} ${by}`, cls: b.none ? "is-none" : b.wait ? "is-wait" : "is-flow" });
      boxes.push({ ...b, x: RX, y: by });
    });
    boxes.push({ pill: true, tag: g.tag, id: g.id, y: cy, sub: g.sub || (g.exports.length ? plural(g.exports.length, "resource") : "nothing kept") });
    said.push(`${g.tag || "Without a tag"}: ${by.size ? plural(by.size, "host exports", "hosts export") : "no host exports yet"}, ${all.length ? `${plural(all.length, "host collects", "hosts collect")}${late.length ? `, ${late.length} of them waiting for the next run` : ""}` : "no host collects it"}.`);
    y += h;
  }
  svg.setAttribute("viewBox", `0 0 ${W} ${y + 30}`);
  svg.setAttribute("aria-label", "What hosts offer each other. " + said.join(" "));
  svg.append(text(LX + BW / 2, 28, "exp-head", "Offers"), text(MX + MW / 2, 28, "exp-head", "Through the server"), text(RX + BW / 2, 28, "exp-head", "Takes it in"),
    el("rect", { class: "exp-server", x: MX, y: HEAD - 6, width: MW, height: y - HEAD + 2, rx: 14 }));
  for (const l of lines) svg.append(el("path", { class: "exp-line " + l.cls, d: l.d }));
  // Something travelling along what flows, as long as it stays a few.
  const flows = lines.filter((l) => l.cls === "is-flow");
  if (flows.length <= 16) flows.forEach((l, i) => svg.append(el("circle", { class: "exp-dot", r: 5, style: { "offset-path": `path("${l.d}")`, "animation-delay": `${-(i * 0.7) % 3.2}s` } })));
  for (const b of boxes) {
    if (b.pill) {
      const open = () => onTag(b.id);
      svg.append(el("rect", { class: "exp-pill", x: PX, y: b.y - 22, width: PW, height: 44, rx: 22, onclick: open }),
        el("text", { x: PX + PW / 2, y: b.y + 5, class: "exp-tag", text: b.tag ? (b.tag.length > 18 ? b.tag.slice(0, 17) + "…" : b.tag) : "Without a tag", onclick: open }),
        text(PX + PW / 2, b.y + 40, "exp-kept", b.sub));
      continue;
    }
    const open = b.host ? () => openHost(b.host) : null;
    if (b.stack) svg.append(el("rect", { class: "exp-box", x: b.x + 8, y: b.y - BOX / 2 - 8, width: BW, height: BOX, rx: 8 }), el("rect", { class: "exp-box", x: b.x + 4, y: b.y - BOX / 2 - 4, width: BW, height: BOX, rx: 8 }));
    svg.append(el("rect", { class: "exp-box" + (b.none ? " is-none" : b.wait ? " is-wait" : "") + (open ? " is-link" : ""), x: b.x, y: b.y - BOX / 2, width: BW, height: BOX, rx: 8, onclick: open }),
      el("text", { x: b.x + 14, y: b.sub ? b.y - 3 : b.y + 5, class: "exp-name" + (b.none ? " is-none" : ""), text: b.name, onclick: open }),
      b.sub ? text(b.x + 14, b.y + 14, "exp-sub" + (b.wait ? " is-wait" : ""), b.sub) : null);
  }
  svg.append(text((LX + BW + PX) / 2, y + 16, "exp-when", "at the offering host's run"), text((PX + PW + RX) / 2, y + 16, "exp-when", "within a minute or two"));
  return el("section", { class: "run exp-map-card" }, el("div", { class: "exp-scroll" }, svg),
    el("div", { class: "exp-keys" },
      el("span", {}, el("i", { class: "exp-key is-flow" }), "Taken in"),
      el("span", {}, el("i", { class: "exp-key is-wait" }), "On its way to that host"),
      el("span", {}, el("i", { class: "exp-key is-none" }), "No host takes it in")));
}

// The page: what the modules on the hosts do for each other, and what
// the project's own manifests export besides. A connection between two
// modules is there as soon as both are in use; an admin can turn one off
// here, for every host or for one.
const modShort = (m) => m.split(".").pop();
async function openExports(note) {
  openPanel("Connections", "What the modules on your hosts do for each other. A connection is there as soon as both modules are in use. You can turn one off, for all hosts or for some.");
  const body = $("drawer-body");
  let res, inv = null;
  try { res = await call("GET", "api/exports"); } catch (e) {
    body.replaceChildren(el("p", { class: "err", text: `The connections could not be read: ${e.message}` }));
    return;
  }
  if (!res.enabled) {
    body.replaceChildren(el("section", { class: "run" }, el("div", { class: "res" }, el("p", { class: "muted", text: "This server keeps nothing that hosts offer each other. Start it with a place for that: fleetreeve serve -exports <dir>." }))));
    return;
  }
  // Changing one is changing the inventory, for those who may.
  try { const me = await (await fetch("api/me")).json(); if (me.can_inventory) inv = await call("GET", "api/inventory"); } catch (e) { inv = null; }
  const canEdit = !!(inv && inv.writable), canAct = !!(data && data.can_act);
  const conns = res.connections || [];
  const own = { exports: res.exports.filter((e) => !e.connection), collects: res.collects.filter((c) => !c.module) };
  // The project's own exports, per tag. A collect without a tag takes
  // every exported resource of its types, so it shows with each tag that
  // has one of those.
  const groups = new Map();
  const group = (tag) => groups.get(tag) || groups.set(tag, { tag, exports: [], collects: [] }).get(tag);
  for (const e of own.exports) group(e.tag || "").exports.push(e);
  for (const c of own.collects) {
    if (c.tag) { group(c.tag).collects.push(c); continue; }
    const fits = [...groups.values()].filter((g) => g.exports.some((e) => c.types.includes(e.type)));
    (fits.length ? fits : [group("")]).forEach((g) => g.collects.push(c));
  }
  const sorted = [...groups.values()].sort((a, b) => !a.tag - !b.tag || a.tag.localeCompare(b.tag));
  const hostLink = (name) => el("button", { class: "link", type: "button", text: name, onclick: () => openHost(name) });
  const since = (t) => ago((Date.now() - Date.parse(t)) / 1000);
  const some = (list, n = 4) => list.length > n ? `${list.slice(0, n).join(", ")} and ${list.length - n} more` : list.join(", ");
  const applyNow = (host) => el("button", { class: "button is-quiet", type: "button", text: "Apply now", onclick: async (ev) => {
    ev.target.disabled = true;
    try { await call("POST", "api/run", { hosts: [host], kind: "apply" }); ev.target.replaceWith(el("small", { text: "Asked. It usually starts within a minute." })); }
    catch (e) { ev.target.disabled = false; alert(`That did not work: ${e.message}`); }
  } });
  const find = el("input", { type: "search", placeholder: "Find a connection, a module, a host or a tag", "aria-label": "Find a connection, a module, a host or a tag", spellcheck: "false", autocapitalize: "none", oninput: () => draw() });
  const list = el("section", { class: "run" }), custom = el("section", { class: "run" });
  const opened = new Set(), full = new Set();

  // ---- connections between modules ----
  function connVerdict(c) {
    const late = c.collectors.filter((k) => k.behind);
    if (c.off) return { state: "stale", text: "Off" };
    if (!c.to_installed) return { state: "stale", text: `${modShort(c.to)} is not installed` };
    if (!c.exporters.length) return { state: "stale", text: `No host with ${modShort(c.from)} has run yet` };
    if (!c.collectors.length) return { state: "stale", text: `No host has ${modShort(c.to)} yet` };
    if (late.length) return { state: "changed", text: `${plural(late.length, "host")} catching up` };
    return { state: "ok", text: "Working" };
  }
  // Turning a connection off or on is one variable in the inventory:
  // connections_off, in its own variables for every host, in a host's
  // for that host.
  const offList = (vars) => { const v = (vars || {}).connections_off; return Array.isArray(v) ? v.map(String) : v ? [String(v)] : []; };
  const withOff = (vars, id, off) => {
    const next = { ...(vars || {}) }, cur = offList(vars).filter((x) => x !== id);
    if (off) cur.push(id);
    if (cur.length) next.connections_off = cur.sort(); else delete next.connections_off;
    return next;
  };
  async function save(changes, hosts, said) {
    try {
      await call("POST", "api/inventory", { version: inv.version, changes });
    } catch (e) { alert(`That did not work: ${e.message}`); return; }
    // The hosts it is about run now, so that it does not wait for their
    // next turn; the server then asks the hosts on the other side.
    let asked = "";
    if (canAct && hosts.length) {
      try { await call("POST", "api/run", { hosts, kind: "apply" }); asked = ` ${hosts.length === 1 ? "That host was" : `Those ${hosts.length} hosts were`} asked to run now; the other side follows by itself.`; }
      catch (e) { asked = " It takes effect at the hosts' next run."; }
    } else asked = " It takes effect at the hosts' next run.";
    openExports(said + asked);
  }
  function confirmRow(fold, text, label, danger, go) {
    fold.querySelector(".confirm")?.remove();
    const row = el("div", { class: "confirm" }, el("p", { text }),
      el("button", { class: "button" + (danger ? " is-danger" : ""), type: "button", text: label, onclick: (ev) => { ev.target.disabled = true; go(); } }),
      el("button", { class: "link", type: "button", text: "Leave as it is", onclick: () => row.remove() }));
    fold.append(row);
    row.querySelector("button").focus();
  }
  const withModule = (c) => inv ? Object.entries(inv.host_modules || {}).filter(([, ms]) => ms.some((m) => m.module === c.from)).map(([h]) => h) : [];
  function connRow(c, q) {
    const v = connVerdict(c), id = "conn:" + c.id;
    const offBy = new Map(c.off_for.map((o) => [o.host, o.by]));
    const hosts = [...new Set([...c.exporters, ...c.off_for.map((o) => o.host)])].sort();
    const cap = full.has(id) || q ? hosts.length : 8;
    const fold = el("details", { class: "res inv-fold", "data-id": id, open: opened.has(id) });
    const inFile = (h) => inv && inv.hosts.some((x) => x.name === h);
    const hostSwitch = (h) => {
      const by = offBy.get(h);
      if (!canEdit || c.off) return null;
      if (by && by !== "host") return el("small", { text: by === "inventory" ? "" : `Off for the group ${by}, in the inventory` });
      if (!inFile(h)) return el("small", { text: "Enrolled by itself: it cannot be left out here" });
      const hv = inv.hosts.find((x) => x.name === h);
      return el("button", { class: "link", type: "button", text: by ? "Include again" : "Leave out", onclick: () => confirmRow(fold,
        by ? `Include ${h} again? This starts again for that host: "${c.description}".` : `Leave ${h} out? This stops for that host: "${c.description}". What ${modShort(c.to)} got from it is removed there.`,
        by ? "Include again" : "Leave out", !by,
        () => save([{ kind: "host", name: h, vars: withOff(hv.vars, c.id, !by) }], [h], by ? `${h} is included again.` : `${h} is left out.`)) });
    };
    fold.append(
      el("summary", {}, el("span", { class: "conn-says", text: c.description }),
        el("small", { text: `${modShort(c.from)} to ${modShort(c.to)}` }),
        el("span", { class: "exp-verdict" }, stateIcon(v.state), v.text)),
      invField(`Hosts with ${modShort(c.to)}`, c.collectors.length ? c.collectors.map((k) => el("div", { class: "exp-row" },
        el("div", {}, hostLink(k.host)),
        el("div", {},
          el("span", { class: "exp-verdict" }, stateIcon(k.behind ? "changed" : "ok"), k.behind ? "Catching up at its next run" : k.took ? `Has it from ${plural(k.took, "host")}` : "Nothing to take in yet"),
          el("small", { text: `Last run ${since(k.time)}.` }),
          k.behind && canAct ? applyNow(k.host) : null)))
        : el("span", { class: "muted", text: c.to_installed ? `No host with ${modShort(c.to)} has run yet. Give the module to a host or a group under Inventory.` : `The module ${c.to} is not installed, so nothing takes this in.` })),
      invField(`Hosts with ${modShort(c.from)} (${hosts.length})`, hosts.length ? [
        hosts.slice(0, cap).map((h) => el("div", { class: "exp-row" },
          el("div", {}, hostLink(h)),
          el("div", {}, el("span", { class: "exp-verdict" }, stateIcon(offBy.has(h) || c.off ? "stale" : "ok"), c.off ? "Off for all hosts" : offBy.has(h) ? "Left out" : "Offered"), hostSwitch(h)))),
        hosts.length > cap ? el("button", { class: "link", type: "button", text: `Show all ${hosts.length}`, onclick: () => { full.add(id); opened.add(id); draw(); } }) : null,
      ] : el("span", { class: "muted", text: `No host with ${modShort(c.from)} has run yet.` })),
      canEdit ? el("div", { class: "actions" }, el("button", { class: "button is-quiet", type: "button", text: c.off ? "Turn on" : "Turn off for all hosts", onclick: () => confirmRow(fold,
        c.off ? `Turn this on again? This starts for every host with ${modShort(c.from)}: "${c.description}".` : `Turn this off for all hosts? This stops: "${c.description}". What ${modShort(c.to)} got through it is removed there.`,
        c.off ? "Turn on" : "Turn off", !c.off,
        () => save([{ kind: "vars", vars: withOff(inv.vars, c.id, !c.off) }], c.off ? withModule(c) : c.exporters, c.off ? "Turned on." : "Turned off.")) }))
        : inv && !inv.writable ? el("p", { class: "muted", text: `It cannot be changed here: ${inv.reason || "the server may not write the inventory"}.` }) : null);
    return fold;
  }
  function verdict(g) {
    const behind = g.collects.filter((c) => c.behind);
    if (!g.collects.length) return { state: "drift", text: "No host collects this" };
    if (!g.exports.length) return { state: "drift", text: "Nothing is exported yet" };
    if (behind.length) return { state: "changed", text: `${plural(new Set(behind.map((c) => c.host)).size, "host")} catching up` };
    return { state: "ok", text: "Up to date" };
  }
  function draw() {
    for (const d of body.querySelectorAll("details.inv-fold")) d.open ? opened.add(d.dataset.id) : opened.delete(d.dataset.id);
    const q = find.value.trim().toLowerCase();
    const hit = (s) => !q || String(s || "").toLowerCase().includes(q);
    const shown = conns.filter((c) => hit(c.description) || hit(c.from) || hit(c.to) || c.exporters.some(hit) || c.collectors.some((k) => hit(k.host)));
    list.replaceChildren(el("div", { class: "run-head" }, el("strong", { text: q ? `${shown.length} of ${plural(conns.length, "connection")}` : plural(conns.length, "connection") }),
      el("small", { class: "muted", text: "between the modules installed in this project" })),
      ...(shown.length ? shown.map((c) => connRow(c, q)) : [el("div", { class: "res" }, el("p", { class: "muted", text: conns.length ? "Nothing with that in its name." : "None of the installed modules has something to offer another one." }))]));
    // What the project's own manifests export, per tag.
    const rows = [];
    for (const g of sorted) {
      const whole = hit(g.tag);
      const exports = g.exports.filter((e) => whole || hit(e.host) || hit(e.title) || hit(e.type));
      const collects = g.collects.filter((c) => whole || hit(c.host) || c.took.some((t) => hit(t.host) || hit(t.title)));
      if (!exports.length && !collects.length) continue;
      const v = verdict(g), id = g.tag || "\u0000none";
      const exporters = new Set(g.exports.map((e) => e.host)).size, collectors = new Set(g.collects.map((c) => c.host)).size;
      const cap = full.has(id) || q ? exports.length : 8;
      rows.push(el("details", { class: "res inv-fold", "data-id": id, open: opened.has(id) },
        el("summary", {}, g.tag ? el("code", { text: g.tag }) : el("span", { text: "Without a tag" }),
          el("small", { text: `${exporters ? plural(exporters, "host exports", "hosts export") : "No host exports"}, ${collectors ? plural(collectors, "collects", "collect") : "none collects"}` }),
          el("span", { class: "exp-verdict" }, stateIcon(v.state), v.text)),
        invField(`Collected by (${collectors})`, collects.length ? collects.map((c) => el("div", { class: "exp-row", title: `Written in ${c.origin}` },
          el("div", {}, hostLink(c.host)),
          el("div", {},
            el("span", { class: "exp-verdict" }, stateIcon(c.behind ? "changed" : "ok"), c.behind ? "Catching up at its next run" : c.took.length ? `Up to date, ${plural(c.took.length, "resource")} taken in` : "Nothing to take in yet"),
            el("small", { text: `Last run ${since(c.time)}. Written in ${c.origin}.` }),
            c.behind && canAct ? applyNow(c.host) : null)))
          : el("span", { class: "muted", text: g.collects.length ? "None with that in its name." : "No host that has run collects this. Until one does, these resources are applied nowhere." })),
        invField(`Exported by (${g.exports.length})`, exports.length ? [
          exports.slice(0, cap).map((e) => el("div", { class: "exp-row" },
            el("div", {}, hostLink(e.host)),
            el("div", {}, el("code", { text: `${e.type}[${e.title}]` }),
              el("small", { text: `Written in ${e.origin}. ${e.taken_by.length ? `Taken in by ${some(e.taken_by)}.` : g.collects.length ? "Not taken in yet." : "Not taken in by any host."}` })))),
          exports.length > cap ? el("button", { class: "link", type: "button", text: `Show all ${exports.length}`, onclick: () => { full.add(id); opened.add(id); draw(); } }) : null,
        ] : el("span", { class: "muted", text: g.exports.length ? "None with that in its name." : "No host that has run exports this." }))));
    }
    custom.hidden = !sorted.length;
    custom.replaceChildren(el("div", { class: "run-head" }, el("strong", { text: "From your own manifests" }),
      el("small", { class: "muted", text: "export and collect lines; changed where they are written" })),
      ...(rows.length ? rows : [el("div", { class: "res" }, el("p", { class: "muted", text: "Nothing with that in its name." }))]));
  }
  draw();
  // The picture: a lane per connection that is in use, then per tag.
  const lanes = [
    ...conns.filter((c) => !c.off && c.exporters.length).map((c) => ({
      tag: modShort(c.from), id: "conn:" + c.id, sub: `to ${modShort(c.to)}`,
      exports: res.exports.filter((e) => e.connection === c.id),
      collects: c.collectors.map((k) => ({ host: k.host, took: { length: k.took }, behind: k.behind })) })),
    ...sorted.map((g) => ({ ...g, id: g.tag || "\u0000none" }))];
  const toFold = (id) => {
    if (find.value) { find.value = ""; draw(); }
    const fold = [...body.querySelectorAll("details.inv-fold")].find((d) => d.dataset.id === id);
    if (fold) { fold.open = true; fold.scrollIntoView({ behavior: "smooth", block: "start" }); }
  };
  body.replaceChildren(...[
    note ? el("div", { class: "inv-pending is-locked", role: "status" }, el("strong", { text: note })) : null,
    lanes.length ? exportsMap(lanes, toFold) : null, el("div", { class: "inv-add" }, find), list, custom,
    el("p", { class: "muted", text: "A change here is written to the inventory as the variable connections_off. What changes reaches the other side within a minute or two: the server asks the hosts that take it in to run. Only names are shown, never what is sent." })].filter(Boolean));
}
$("nav-exports").addEventListener("click", () => openExports());
$("nav-secrets").addEventListener("click", () => openSecrets());
$("nav-modules").addEventListener("click", () => openModules());
$("nav-inventory").addEventListener("click", () => openInventory());
$("change-password").addEventListener("click", openChangePassword);
$("signout").addEventListener("click", async () => {
  await fetch("api/logout", { method: "POST", headers: { "X-Fleetreeve-Console": "1" } }).catch(() => {});
  location.replace("login");
});

// ---- data ----
let timer;
async function load() {
  clearTimeout(timer);
  try {
    const r = await fetch("api/overview");
    if (r.status === 401) { location.replace("login"); return; } // signed out, or the session ended
    if (r.status === 403 && (await r.clone().json().catch(() => ({}))).must_change) return; // nothing to show until they chose a password
    if (!r.ok) throw new Error(r.statusText);
    data = await r.json();
    if (!data.status) data.status = { reports: [], missing: [] };
    digest(data);
    render();
  } catch (e) {
    $("live").classList.add("is-down");
    $("live-text").textContent = "Dashboard unreachable";
  }
  timer = setTimeout(load, Math.max(5, (data && data.poll_seconds) || 15) * 1000);
}

// ---- wiring ----
$("refresh").addEventListener("click", load);
$("q").addEventListener("input", (e) => { view.q = e.target.value; renderTable(); });
for (const th of document.querySelectorAll("th[data-sort]")) th.querySelector("button").addEventListener("click", () => {
  if (view.sort === th.dataset.sort) view.asc = !view.asc; else { view.sort = th.dataset.sort; view.asc = true; }
  renderTable();
});
$("more").addEventListener("click", () => { view.all = true; renderTable(); });
$("drawer-close").addEventListener("click", closeDrawer);
$("scrim").addEventListener("click", closeDrawer);
document.addEventListener("keydown", (e) => { if (e.key === "Escape") closeDrawer(); });
window.addEventListener("resize", () => data && renderTrend(data.history || []));

// The overview's own menu items leave whatever page is open.
for (const a of document.querySelectorAll(".nav-item[data-nav]")) a.addEventListener("click", closeDrawer);

// Highlight the rail item of the section in view.
const spy = new IntersectionObserver((entries) => {
  for (const e of entries) {
    if (!e.isIntersecting) continue;
    for (const a of document.querySelectorAll(".nav-item")) a.classList.toggle("is-current", a.dataset.nav === e.target.id);
  }
}, { rootMargin: "-30% 0px -60% 0px" });
for (const id of ["overview", "hosts", "attention"]) spy.observe($(id));

function setTheme(t) {
  document.documentElement.dataset.theme = t;
  $("theme").querySelector("span").textContent = t === "dark" ? "Light theme" : "Dark theme";
  try { localStorage.setItem("fleetreeve-theme", t); } catch (_) { /* private mode */ }
}
let saved = null;
try { saved = localStorage.getItem("fleetreeve-theme"); } catch (_) { /* private mode */ }
setTheme(saved || (matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light"));
$("theme").addEventListener("click", () => setTheme(document.documentElement.dataset.theme === "dark" ? "light" : "dark"));

whoami();
load();
