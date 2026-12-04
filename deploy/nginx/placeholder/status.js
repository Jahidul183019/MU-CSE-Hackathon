// Placeholder status page logic (no framework; served same-origin, CSP-compliant).
"use strict";

const text = (el, value) => { el.textContent = value; };

async function probe() {
  const counts = {};
  for (let i = 0; i < 10; i++) {
    try {
      const res = await fetch("/api/healthz", { cache: "no-store" });
      const inst = res.headers.get("X-Instance") || "unknown";
      counts[inst] = (counts[inst] || 0) + 1;
    } catch {
      counts.error = (counts.error || 0) + 1;
    }
  }
  const box = document.getElementById("instances");
  box.replaceChildren(...Object.entries(counts).map(([k, v]) => {
    const s = document.createElement("span");
    s.className = "pill " + (k === "error" ? "bad" : "ok");
    text(s, `${k} × ${v}`);
    return s;
  }));
}

async function readiness() {
  const box = document.getElementById("checks");
  try {
    const res = await fetch("/api/readyz", { cache: "no-store" });
    const body = await res.json();
    const pills = [];
    const head = document.createElement("span");
    head.className = "pill " + (body.status === "ready" ? "ok" : "bad");
    text(head, `${body.instance}: ${body.status}`);
    pills.push(head);
    for (const [name, c] of Object.entries(body.checks || {})) {
      const p = document.createElement("span");
      p.className = "pill " + (c.ok ? "ok" : c.critical ? "bad" : "warn");
      text(p, `${name}: ${c.ok ? "ok" : c.error}`);
      pills.push(p);
    }
    box.replaceChildren(...pills);
  } catch (e) {
    text(box, "API unreachable: " + e);
  }
}

async function incidents() {
  const body = document.getElementById("incidents");
  try {
    const res = await fetch("/api/incidents", { cache: "no-store" });
    const page = await res.json();
    if (!page.items || page.items.length === 0) {
      const tr = document.createElement("tr");
      const td = document.createElement("td");
      td.colSpan = 6;
      text(td, "No incidents yet. Run: make seed");
      tr.append(td);
      body.replaceChildren(tr);
      return;
    }
    body.replaceChildren(...page.items.map((inc) => {
      const tr = document.createElement("tr");
      for (const v of [inc.id, inc.status, inc.severity, inc.service, inc.title, inc.version]) {
        const td = document.createElement("td");
        text(td, String(v));
        tr.append(td);
      }
      tr.firstChild.className = "mono";
      return tr;
    }));
  } catch (e) {
    text(body, "API unreachable: " + e);
  }
}

document.getElementById("probe").addEventListener("click", probe);
readiness();
incidents();
probe();
setInterval(() => { readiness(); incidents(); }, 5000);
