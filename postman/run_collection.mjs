#!/usr/bin/env node
// Offline runner for the CHA-BAGAN Postman collection: no install, no account, nothing
// leaves the machine except the requests to base_url. It runs every request in order and
// executes the collection's pre-request and test scripts against the subset of the Postman
// sandbox they use (pm.test/expect, variables, request/response, sendRequest, setTimeout,
// setNextRequest). Newman or the Postman app give the same result:
//   npx newman run postman/CHA-BAGAN-OPS-AI.postman_collection.json -e postman/local.postman_environment.json
//
//   node postman/run_collection.mjs [environment.json] [--folder "<name prefix>"] [--verbose]
//   node postman/run_collection.mjs --collection <file> --data <iterations.json> [--only <case,case>]
//     (iteration data as in Postman's Collection Runner / newman -d: one run of the collection
//      per row; {{column}} and pm.iterationData read the row)
import { readFileSync, writeFileSync } from "node:fs";
import { randomUUID } from "node:crypto";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
const flag = (n) => { const i = args.indexOf(n); return i >= 0 ? args.splice(i, 2)[1] : undefined; };
const onlyFolder = flag("--folder");
const reportFile = flag("--report");
const collectionFile = flag("--collection");
const dataFile = flag("--data");
const only = flag("--only");
const verbose = args.includes("--verbose") && args.splice(args.indexOf("--verbose"), 1);
const collection = JSON.parse(readFileSync(collectionFile || join(here, "CHA-BAGAN-OPS-AI.postman_collection.json"), "utf8"));
let iterations = dataFile ? JSON.parse(readFileSync(dataFile, "utf8")) : [{}];
if (only) iterations = iterations.filter((row) => only.split(",").includes(String(row.case)));
const envFile = args[0] || join(here, "local.postman_environment.json");
const env = Object.fromEntries(JSON.parse(readFileSync(envFile, "utf8")).values.filter((v) => v.enabled !== false).map((v) => [v.key, v.value]));
const coll = Object.fromEntries((collection.variable || []).map((v) => [v.key, v.value]));
let local = {};
let data = {};
let iteration = 0;

const lookup = (k) => (k in local ? local[k] : k in data ? data[k] : k in coll ? coll[k] : env[k]);
const dynamic = { $guid: () => randomUUID(), $timestamp: () => String(Math.floor(Date.now() / 1000)), $randomInt: () => String(Math.floor(Math.random() * 1000)) };
const replaceIn = (s) => String(s).replace(/\{\{(\$?[\w.-]+)\}\}/g, (m, k) => (dynamic[k] ? dynamic[k]() : lookup(k) !== undefined ? String(lookup(k)) : m));

// ---- a chai-style expect covering the assertions the collection uses ----
function expect(actual, message) {
  let negate = false;
  const fmt = (v) => { try { const s = JSON.stringify(v); return s && s.length > 160 ? s.slice(0, 160) + "…" : s; } catch { return String(v); } };
  const assert = (ok, what) => { if (ok === negate) throw new Error((message ? message + ": " : "") + `expected ${fmt(actual)} ${negate ? "not " : ""}${what}`); return chain; };
  const deepEq = (a, b) => JSON.stringify(a) === JSON.stringify(b);
  const typeOf = (v) => (v === null ? "null" : Array.isArray(v) ? "array" : typeof v);
  const chain = {
    get not() { negate = !negate; return chain; },
    equal: (v) => assert(actual === v, `to equal ${fmt(v)}`),
    eql: (v) => assert(deepEq(actual, v), `to deeply equal ${fmt(v)}`),
    include: (v) => assert(actual != null && (typeof actual === "string" || Array.isArray(actual) ? actual.includes(v)
      : typeof v === "object" ? Object.entries(v).every(([k, x]) => deepEq(actual[k], x)) : v in actual), `to include ${fmt(v)}`),
    oneOf: (list) => assert(list.some((x) => deepEq(x, actual)), `to be one of ${fmt(list)}`),
    above: (n) => assert(actual > n, `to be above ${n}`),
    below: (n) => assert(actual < n, `to be below ${n}`),
    least: (n) => assert(actual >= n, `to be at least ${n}`),
    most: (n) => assert(actual <= n, `to be at most ${n}`),
    property: (k, v) => (arguments.length, assert(actual != null && k in Object(actual) && (v === undefined || deepEq(actual[k], v)), `to have property ${k}${v === undefined ? "" : " = " + fmt(v)}`)),
    match: (re) => assert(re.test(String(actual)), `to match ${re}`),
    a: (t) => assert(typeOf(actual) === t, `to be a ${t}`),
    lengthOf: (n) => assert(actual != null && actual.length === n, `to have length ${n}`),
    get empty() { return assert(actual != null && (actual.length === 0 || (typeof actual === "object" && !Array.isArray(actual) && Object.keys(actual).length === 0)), "to be empty"); },
    get true() { return assert(actual === true, "to be true"); },
    get false() { return assert(actual === false, "to be false"); },
    get null() { return assert(actual === null, "to be null"); },
    get ok() { return assert(!!actual, "to be truthy"); },
    get exist() { return assert(actual !== null && actual !== undefined, "to exist"); },
  };
  chain.an = chain.a; chain.contain = chain.include; chain.includes = chain.include; chain.eq = chain.equal; chain.gte = chain.least; chain.lte = chain.most;
  chain.gt = chain.above; chain.lt = chain.below; chain.length = chain.lengthOf; chain.at = chain; chain.deep = chain;
  for (const w of ["to", "be", "been", "is", "that", "which", "and", "has", "have", "with", "of", "same"]) chain[w] = chain;
  return chain;
}

// ---- HTTP ----
async function send({ method, url, headers, body }) {
  const t0 = Date.now();
  let res, text = "";
  try {
    res = await fetch(url, { method, headers, body });
    text = await res.text();
  } catch (e) {
    return { code: 0, status: "NETWORK ERROR", text: String(e.cause || e), headers: new Headers(), ms: Date.now() - t0 };
  }
  return { code: res.status, status: res.statusText, text, headers: res.headers, ms: Date.now() - t0 };
}

function responseApi(r) {
  return {
    code: r.code, status: r.status, responseTime: r.ms, responseSize: r.text.length,
    text: () => r.text,
    json: () => { try { return JSON.parse(r.text); } catch { throw new Error(`response is not JSON (${r.code}): ${r.text.slice(0, 120)}`); } },
    headers: { get: (k) => r.headers.get(k) ?? undefined, has: (k) => r.headers.has(k) },
    to: { have: {
      status: (c) => { if (r.code !== c) throw new Error(`expected status ${c} but got ${r.code}: ${r.text.slice(0, 220)}`); },
      header: (k, v) => { const got = r.headers.get(k); if (got === null || (v !== undefined && got !== v)) throw new Error(`expected header ${k}${v ? "=" + v : ""}, got ${got}`); },
    }, be: { get json() { JSON.parse(r.text); return true; } } },
  };
}

// ---- script sandbox ----
async function runScript(lines, pm) {
  const pending = [];
  const timer = (fn, ms) => { pending.push(new Promise((res) => setTimeout(() => { try { fn && fn(); } finally { res(); } }, ms))); return pending.length; };
  pm.sendRequest = (req, cb) => {
    const o = typeof req === "string" ? { url: req, method: "GET" } : req;
    const headers = {};
    for (const h of [].concat(o.header || [])) if (h && h.key) headers[h.key] = replaceIn(h.value);
    if (o.header && !Array.isArray(o.header)) Object.assign(headers, o.header);
    const body = o.body ? (o.body.raw ?? o.body) : undefined;
    pending.push(send({ method: o.method || "GET", url: replaceIn(o.url), headers, body: body === undefined ? undefined : replaceIn(body) })
      .then((r) => { try { cb && cb(r.code ? null : new Error(r.text), responseApi(r)); } catch (e) { pm._results.push([false, "sendRequest callback", e.message]); } }));
  };
  const log = (...a) => (verbose || dataFile) && console.log("      log:", ...a);
  try {
    new Function("pm", "postman", "console", "setTimeout", lines.join("\n"))(pm, { setNextRequest: pm.execution.setNextRequest }, { log, info: log, warn: log, error: log }, timer);
  } catch (e) { pm._results.push([false, "script error", e.message]); }
  while (pending.length) await pending.shift();
}

function makePm(item, requestState) {
  const results = [];
  const pm = {
    _results: results,
    info: { requestName: item.name, eventName: "", iteration, iterationCount: iterations.length },
    iterationData: { get: (k) => data[k], has: (k) => k in data, toObject: () => ({ ...data }), unset: (k) => { delete data[k]; } },
    request: {
      method: requestState.method,
      url: { toString: () => requestState.url },
      headers: {
        upsert: ({ key, value }) => { requestState.headers[key] = value; },
        add: ({ key, value }) => { requestState.headers[key] = value; },
        get: (k) => requestState.headers[k],
        remove: (k) => { delete requestState.headers[k]; },
      },
      body: requestState,
    },
    variables: { get: lookup, set: (k, v) => { local[k] = v; }, unset: (k) => { delete local[k]; }, has: (k) => lookup(k) !== undefined, replaceIn },
    collectionVariables: { get: (k) => coll[k], set: (k, v) => { coll[k] = v; }, unset: (k) => { delete coll[k]; } },
    environment: { get: (k) => env[k], set: (k, v) => { env[k] = v; }, unset: (k) => { delete env[k]; } },
    globals: { get: () => undefined, set: () => {} },
    test: (name, fn) => { try { fn(); results.push([true, name]); } catch (e) { results.push([false, name, e.message]); } },
    expect,
    execution: { setNextRequest: (n) => { requestState.next = n; }, skipRequest: () => { requestState.skip = true; } },
  };
  pm.test.skip = (name) => results.push([true, name + " (skipped)"]);
  return pm;
}

// ---- run ----
const flat = [];
(function walk(node, path, events) {
  if (node.item) {
    for (const child of node.item) walk(child, node === collection ? [] : [...path, node.name], [...events, ...(node.event || [])]);
  } else flat.push({ item: node, path, events });
})(collection, [], []);

let passed = 0, failed = 0, requests = 0;
const failures = [], report = [];
const t0 = Date.now();
for (iteration = 0; iteration < iterations.length; iteration++) {
data = iterations[iteration];
local = {};
if (dataFile) console.log(`
== iteration ${iteration + 1}/${iterations.length}: ${data.case ?? ""} ${data.expect ? "(expect " + data.expect + ")" : ""}`);
for (let i = 0; i < flat.length; i++) {
  const { item, path, events } = flat[i];
  if (onlyFolder && !path.join("/").startsWith(onlyFolder) && !path[0]?.startsWith("00")) continue;
  const r = item.request;
  const state = { method: r.method, headers: {}, url: "", next: undefined, skip: false };
  for (const h of r.header || []) if (!h.disabled) state.headers[h.key] = h.value;
  state.raw = r.body?.mode === "raw" ? r.body.raw : undefined;
  const pmPre = makePm(item, state);
  for (const ev of [...events, ...(item.event || [])]) if (ev.listen === "prerequest") await runScript(ev.script.exec, pmPre);
  if (state.skip) continue;
  for (const k of Object.keys(state.headers)) state.headers[k] = replaceIn(state.headers[k]);
  if (r.auth?.type === "bearer") {
    const tok = replaceIn(r.auth.bearer.find((b) => b.key === "token").value);
    if (tok && !tok.startsWith("{{")) state.headers.Authorization = "Bearer " + tok;
  }
  state.url = replaceIn(r.url.raw);
  const body = state.raw === undefined ? undefined : replaceIn(state.raw);
  const res = await send({ method: r.method, url: state.url, headers: state.headers, body });
  requests++;
  const pm = makePm(item, state);
  pm.response = responseApi(res);
  pm._results.push(...pmPre._results);
  for (const ev of [...events, ...(item.event || [])]) if (ev.listen === "test") await runScript(ev.script.exec, pm);
  const name = (dataFile ? `[${data.case ?? iteration + 1}] ` : "") + [...path, item.name].join(" / ");
  const ok = pm._results.every((x) => x[0]);
  console.log(`${ok ? "PASS" : "FAIL"} ${r.method.padEnd(6)} ${String(res.code).padStart(3)} ${String(res.ms).padStart(5)}ms  ${name}`);
  for (const [good, tn, msg] of pm._results) {
    if (good) passed++;
    else { failed++; failures.push(`${name} :: ${tn} :: ${msg}`); console.log(`        x ${tn}: ${msg}`); }
  }
  report.push({ name, method: r.method, status: res.code, ms: res.ms, assertions: pm._results.map(([good, tn, msg]) => ({ ok: good, name: tn, error: msg })) });
  if (state.next !== undefined) {
    if (state.next === null) break;
    const j = flat.findIndex((f) => f.item.name === state.next);
    if (j >= 0) i = j - 1;
  }
}
}
const secs = ((Date.now() - t0) / 1000).toFixed(1);
console.log(`\n${requests} requests, ${passed} assertions passed, ${failed} failed (${secs}s)`);
if (reportFile) writeFileSync(reportFile, JSON.stringify({ requests, passed, failed, seconds: Number(secs), results: report }, null, 2));
if (failed) { console.log("\nFailures:\n  " + failures.join("\n  ")); process.exit(1); }
