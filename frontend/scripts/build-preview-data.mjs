// Builds the preview dataset the UI uses before the Go API is reachable.
//
// It reads the organiser fixtures (fixtures/corrected, Section 17 readings) and
// writes compact aggregates: request counts grouped by the exclusion flags and the
// outcome, per route and per 10-second bucket. Nothing here decides anything; the
// preview adapter recomputes the indicator from these counts with the live SLO
// configuration, exactly as the backend does from its stored data.
//
// Usage: node scripts/build-preview-data.mjs [fixturesDir]
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const here = path.dirname(fileURLToPath(import.meta.url))
const fixturesDir = path.resolve(here, '../../fixtures/corrected')
const fixturesArg = process.argv[2] ? path.resolve(process.argv[2]) : fixturesDir
const outFile = path.resolve(here, '../src/api/preview/fixtures.generated.json')
const BUCKET_SECONDS = 10

const index = JSON.parse(readFileSync(path.join(fixturesArg, 'index.json'), 'utf8'))
// Requirement and decision tags are listed in the Part I index next to the corrected folder.
let partOneIndex = { scenarios: [] }
try {
  partOneIndex = JSON.parse(readFileSync(path.join(fixturesArg, '..', 'index.json'), 'utf8'))
} catch {
  // Tags are optional metadata.
}
const meta = Object.fromEntries(partOneIndex.scenarios.map((s) => [s.id, s]))

const keyOf = (r) =>
  [r.is_canary ? 1 : 0, r.mesh_rejected ? 1 : 0, r.attempt_number > 1 ? 1 : 0, r.outcome === 'success' ? 0 : 1].join('')

function percentile(sorted, p) {
  if (sorted.length === 0) return null
  const i = Math.min(sorted.length - 1, Math.ceil((p / 100) * sorted.length) - 1)
  return sorted[Math.max(0, i)]
}

const scenarios = index.scenarios.map((entry) => {
  const data = JSON.parse(readFileSync(path.join(fixturesArg, entry.file), 'utf8'))
  const { columns, rows } = data.request_observations
  const col = Object.fromEntries(columns.map((c, i) => [c, i]))

  const groups = {} // key -> count
  const byRoute = {} // route -> key -> count
  const buckets = [] // [{t, groups}]
  const visibleLatency = []

  for (const row of rows) {
    const r = {
      timestamp: row[col.timestamp],
      route: row[col.route],
      outcome: row[col.outcome],
      attempt_number: row[col.attempt_number],
      is_canary: row[col.is_canary],
      mesh_rejected: row[col.mesh_rejected],
      latency_ms: row[col.latency_ms],
    }
    const k = keyOf(r)
    groups[k] = (groups[k] ?? 0) + 1
    byRoute[r.route] ??= {}
    byRoute[r.route][k] = (byRoute[r.route][k] ?? 0) + 1
    const b = Math.floor(r.timestamp / BUCKET_SECONDS)
    buckets[b] ??= { t: b * BUCKET_SECONDS, groups: {} }
    buckets[b].groups[k] = (buckets[b].groups[k] ?? 0) + 1
    if (!r.is_canary && !r.mesh_rejected && r.attempt_number === 1) visibleLatency.push(r.latency_ms)
  }
  visibleLatency.sort((a, b) => a - b)

  return {
    id: data.scenario,
    title: data.title,
    reading: data.reading,
    corrections: data.corrections ?? [],
    requirements: entry.requirements ?? meta[entry.id]?.requirements ?? [],
    decisions: entry.decisions ?? meta[entry.id]?.decisions ?? [],
    window: data.window,
    context: data.context,
    rowCount: rows.length,
    groups,
    byRoute,
    bucketSeconds: BUCKET_SECONDS,
    buckets: buckets.filter(Boolean),
    latency: {
      p50: percentile(visibleLatency, 50),
      p95: percentile(visibleLatency, 95),
      p99: percentile(visibleLatency, 99),
    },
    evidence: {
      metrics: data.metric_series,
      logs: data.log_lines,
      spans: data.trace_spans,
      revisions: data.config_revisions,
    },
  }
})

mkdirSync(path.dirname(outFile), { recursive: true })
writeFileSync(
  outFile,
  JSON.stringify({ source: path.relative(path.resolve(here, '..'), fixturesArg), seed: index.seed, scenarios }),
)
console.log(`wrote ${scenarios.length} scenarios to ${path.relative(process.cwd(), outFile)}`)
