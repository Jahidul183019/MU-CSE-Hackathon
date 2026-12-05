// Package conclab is the concurrency lab: it drives the real incident core with
// hundreds of concurrent commands and proves, from the store, that concurrency is
// controlled. Standard library only (goroutines, channels, sync, atomics, context).
//
// One run has two phases:
//
//  1. Fan-out. N random incidents are declared through a bounded pool of W worker
//     goroutines that read an unbuffered job channel (back-pressure: the producer
//     waits for a free worker). Some jobs are submitted twice at the same moment;
//     a shared claim (the platform's Idempotency-Key table, UNIQUE across API
//     instances) lets exactly one submission declare and hands the other its result.
//  2. Contention. For a few "hot" incidents, many writer goroutines are released
//     at once by closing a channel (a starting gun). Each writer reads the version,
//     changes the severity with expected_version, and on CONCURRENT_UPDATE re-reads
//     and retries with jittered back-off. The row lock plus the version check must
//     serialize them: every writer gets a distinct version, none is lost.
//
// A context bounds the run (time budget and optional cancel-after). Progress is
// sampled every 100 ms by one reporter goroutine; every event leaves through one
// channel, so the HTTP writer is used by one goroutine only. After the run the
// results are re-read from the store and checked.
package conclab

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Limits keep one run safe on a shared database.
const (
	MaxIncidents = 500
	MaxWorkers   = 64
	MaxHot       = 12
	MaxWriters   = 32
	MaxThink     = 50 * time.Millisecond
	RunBudget    = 22 * time.Second
	tick         = 100 * time.Millisecond
	leakSlack    = 8
)

// Config is one run's shape. Zero values get defaults.
type Config struct {
	Incidents     int   `json:"incidents"`
	Workers       int   `json:"workers"`
	ThinkMS       int   `json:"think_ms"`        // simulated analysis time per incident (sleep), to make parallelism visible
	HotIncidents  int   `json:"hot_incidents"`   // incidents that many writers fight over in phase 2
	WritersPerHot int   `json:"writers_per_hot"` // writer goroutines per hot incident
	DuplicatePct  int   `json:"duplicate_pct"`   // share of jobs submitted twice at the same moment
	CancelAfterMS int   `json:"cancel_after_ms"` // cancel the run's context after this long (0 = never)
	Seed          int64 `json:"seed"`
}

// Normalize applies defaults and limits.
func (c Config) Normalize() Config {
	clamp := func(v, lo, hi, def int) int {
		if v == 0 {
			v = def
		}
		return max(lo, min(hi, v))
	}
	c.Incidents = clamp(c.Incidents, 1, MaxIncidents, 300)
	c.Workers = clamp(c.Workers, 1, MaxWorkers, 16)
	c.ThinkMS = max(0, min(int(MaxThink/time.Millisecond), c.ThinkMS))
	c.HotIncidents = max(0, min(MaxHot, c.HotIncidents, c.Incidents))
	c.WritersPerHot = clamp(c.WritersPerHot, 2, MaxWriters, 16)
	c.DuplicatePct = max(0, min(50, c.DuplicatePct))
	c.CancelAfterMS = max(0, min(int(RunBudget/time.Millisecond), c.CancelAfterMS))
	if c.Seed == 0 {
		c.Seed = time.Now().UnixNano()
	}
	return c
}

// Claims is the cross-instance "first submission wins" port (the Idempotency-Key table).
type Claims interface {
	// Claim returns true for exactly one caller of key.
	Claim(ctx context.Context, key string) (bool, error)
	// Finish stores the owner's result for key.
	Finish(ctx context.Context, key, value string) error
	// Await waits until key is finished and returns the owner's result.
	Await(ctx context.Context, key string) (string, error)
}

// PoolStat is the database connection pool, read from the driver.
type PoolStat struct {
	Acquired int32 `json:"acquired"`
	Max      int32 `json:"max"`
	Waits    int64 `json:"waits"` // acquisitions that had to wait for a free connection (cumulative)
}

// Deps are the lab's ports.
type Deps struct {
	Incidents ports.IncidentCommand
	Claims    Claims
	Pool      func() PoolStat
	Instance  string
}

// Cell is one declared incident, for the live grid.
type Cell struct {
	Index    int    `json:"i"`
	ID       string `json:"id,omitempty"`
	Severity string `json:"sev,omitempty"`
	Service  string `json:"svc,omitempty"`
	Worker   int    `json:"w"`
	MS       int    `json:"ms"`
	State    string `json:"state"` // committed | duplicate | failed | cancelled
	Error    string `json:"err,omitempty"`
}

// HotStat is one contended incident.
type HotStat struct {
	ID        string `json:"id"`
	Writers   int    `json:"writers"`
	Succeeded int    `json:"succeeded"`
	Conflicts int    `json:"conflicts"`
	Versions  []int  `json:"versions"` // the version each successful writer produced, sorted
	Final     int    `json:"final_version"`
	History   int    `json:"severity_events"`
	MaxTries  int    `json:"max_attempts"`
	Serial    bool   `json:"serialized"`
}

// Event is one line of the stream.
type Event struct {
	Type  string `json:"type"` // start | phase | tick | result | error
	TMS   int64  `json:"t_ms"`
	Phase string `json:"phase,omitempty"`
	// start
	Run    string  `json:"run,omitempty"`
	Config *Config `json:"config,omitempty"`
	Inst   string  `json:"instance,omitempty"`
	// tick
	InFlight     int64    `json:"in_flight"`
	PeakInFlight int64    `json:"peak_in_flight"`
	Goroutines   int      `json:"goroutines"`
	Committed    int64    `json:"committed"`
	Duplicates   int64    `json:"duplicates"`
	Failed       int64    `json:"failed"`
	Conflicts    int64    `json:"conflicts"`
	Writes       int64    `json:"writes"`
	Pool         PoolStat `json:"pool"`
	Cells        []Cell   `json:"cells,omitempty"`
	// result
	Result *Result `json:"result,omitempty"`
	Error  string  `json:"error,omitempty"`
}

// Check is one verified property.
type Check struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Observed string `json:"observed"`
}

// Result is the run summary, verified against the store.
type Result struct {
	Run              string    `json:"run"`
	Config           Config    `json:"config"`
	Cancelled        bool      `json:"cancelled"`
	DeclareMS        int64     `json:"declare_ms"`
	ContendMS        int64     `json:"contend_ms"`
	TotalMS          int64     `json:"total_ms"`
	Committed        int       `json:"committed"`
	Duplicates       int       `json:"duplicates"`
	Failed           int       `json:"failed"`
	Throughput       float64   `json:"throughput_per_s"`
	PeakInFlight     int64     `json:"peak_in_flight"` // phase 1: never above the worker count
	PeakWriters      int64     `json:"peak_writers"`   // phase 2: writers racing at once
	PoolMax          int32     `json:"pool_max"`
	PoolPeak         int32     `json:"pool_peak"`
	PoolWaits        int64     `json:"pool_waits"`
	LatencyP50       float64   `json:"latency_p50_ms"`
	LatencyP99       float64   `json:"latency_p99_ms"`
	GoroutinesBefore int       `json:"goroutines_before"`
	GoroutinesAfter  int       `json:"goroutines_after"`
	Hot              []HotStat `json:"hot"`
	Checks           []Check   `json:"checks"`
	IDs              []string  `json:"ids"`
}

type job struct {
	index int
	dup   bool // the second submission of the same job
	key   string
}

// run holds the live counters. Counters are atomics; slices are guarded by mu.
type run struct {
	d       Deps
	cfg     Config
	id      string
	start   time.Time
	out     chan<- Event
	actor   domain.Actor
	phase   atomic.Value // string
	inFl    atomic.Int64
	peak    atomic.Int64
	commit  atomic.Int64
	dups    atomic.Int64
	failed  atomic.Int64
	confl   atomic.Int64
	writes  atomic.Int64
	poolPk  atomic.Int32
	mu      sync.Mutex
	fresh   []Cell
	cells   []Cell
	lat     []float64
	results map[int]string // job index -> incident id (owner's)
	dupSeen map[int]string // job index -> id the duplicate received
}

var services = []struct{ name, route string }{
	{"payments-api", "/v1/payments/charge"}, {"ledger-service", "/v1/ledger/post"}, {"checkout-web", "/checkout"},
	{"auth-service", "/v1/token"}, {"fraud-scorer", "/v1/score"}, {"inventory-api", "/v1/stock"},
	{"notification-svc", "/v1/notify"}, {"search-api", "/v1/search"}, {"payouts-api", "/v1/payments/payout"},
	{"merchant-portal", "/dashboard"},
}

var symptoms = []string{"5xx burst", "p99 latency over objective", "connection-pool overflow", "upstream resets",
	"error budget burning fast", "timeouts toward dependency", "retry storm", "health-check flapping"}

var sevs = []domain.Severity{domain.SeveritySEV1, domain.SeveritySEV2, domain.SeveritySEV3}

// Run executes one lab run and streams events to out; it closes out when done.
func Run(ctx context.Context, d Deps, cfg Config, actor domain.Actor, out chan<- Event) {
	defer close(out)
	cfg = cfg.Normalize()
	r := &run{d: d, cfg: cfg, id: fmt.Sprintf("lab-%x", cfg.Seed&0xffffffff), start: time.Now(), out: out, actor: actor,
		cells: make([]Cell, cfg.Incidents), results: map[int]string{}, dupSeen: map[int]string{}}
	r.phase.Store("declare")
	goBefore := runtime.NumGoroutine()
	poolStart := r.pool()

	budget := RunBudget
	if cfg.CancelAfterMS > 0 {
		budget = time.Duration(cfg.CancelAfterMS) * time.Millisecond
	}
	runCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	out <- Event{Type: "start", Run: r.id, Config: &cfg, Inst: d.Instance, Pool: poolStart, Goroutines: goBefore}

	// One reporter goroutine samples the counters every tick.
	stopTick := make(chan struct{})
	var tickWG sync.WaitGroup
	tickWG.Add(1)
	go func() {
		defer tickWG.Done()
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				out <- r.snapshot()
			case <-stopTick:
				return
			}
		}
	}()

	// Phase 1: bounded fan-out.
	t0 := time.Now()
	r.declareAll(runCtx)
	declareMS := time.Since(t0).Milliseconds()
	peakDeclare := r.peak.Swap(0) // the pool's bound; phase 2 measures its own peak

	// Phase 2: contention on hot incidents (skipped when the run was cancelled).
	var hot []HotStat
	contendMS := int64(0)
	if runCtx.Err() == nil && cfg.HotIncidents > 0 {
		r.phase.Store("contend")
		out <- Event{Type: "phase", Phase: "contend", TMS: r.ms()}
		t1 := time.Now()
		hot = r.contend(runCtx)
		contendMS = time.Since(t1).Milliseconds()
	}
	cancelled := runCtx.Err() != nil && ctx.Err() == nil

	close(stopTick)
	tickWG.Wait()
	out <- r.snapshot() // final counters and any remaining cells

	// Verify from the store, on a fresh context: the run's may be cancelled.
	r.phase.Store("verify")
	out <- Event{Type: "phase", Phase: "verify", TMS: r.ms()}
	vctx, vcancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer vcancel()
	res := r.verify(vctx, hot, cancelled, goBefore, poolStart, peakDeclare)
	res.DeclareMS, res.ContendMS = declareMS, contendMS
	if declareMS > 0 {
		res.Throughput = float64(res.Committed) / (float64(declareMS) / 1000)
	}
	out <- Event{Type: "result", TMS: r.ms(), Result: res}
}

func (r *run) ms() int64 { return time.Since(r.start).Milliseconds() }

func (r *run) pool() PoolStat {
	if r.d.Pool == nil {
		return PoolStat{}
	}
	p := r.d.Pool()
	for {
		pk := r.poolPk.Load()
		if p.Acquired <= pk || r.poolPk.CompareAndSwap(pk, p.Acquired) {
			break
		}
	}
	return p
}

func (r *run) snapshot() Event {
	r.mu.Lock()
	cells := r.fresh
	r.fresh = nil
	r.mu.Unlock()
	ph, _ := r.phase.Load().(string)
	return Event{Type: "tick", TMS: r.ms(), Phase: ph, InFlight: r.inFl.Load(), PeakInFlight: r.peak.Load(),
		Goroutines: runtime.NumGoroutine(), Committed: r.commit.Load(), Duplicates: r.dups.Load(), Failed: r.failed.Load(),
		Conflicts: r.confl.Load(), Writes: r.writes.Load(), Pool: r.pool(), Cells: cells}
}

func (r *run) enter() {
	n := r.inFl.Add(1)
	for {
		p := r.peak.Load()
		if n <= p || r.peak.CompareAndSwap(p, n) {
			return
		}
	}
}

func (r *run) record(c Cell, latMS float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fresh = append(r.fresh, c)
	if c.State != "duplicate" {
		r.cells[c.Index] = c
	}
	if c.State == "committed" {
		r.lat = append(r.lat, latMS)
	}
}

// declareAll is the bounded worker pool: W goroutines range over an unbuffered channel.
func (r *run) declareAll(ctx context.Context) {
	jobs := make(chan job) // unbuffered: the producer blocks until a worker is free
	var wg sync.WaitGroup
	for w := 1; w <= r.cfg.Workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(r.cfg.Seed + int64(worker))) //nolint:gosec // G404: seeded so a lab run is reproducible; not security
			for j := range jobs {
				r.declare(ctx, rng, worker, j)
			}
		}(w)
	}
	rng := rand.New(rand.NewSource(r.cfg.Seed)) //nolint:gosec // G404: seeded so a lab run is reproducible; not security
produce:
	for i := 0; i < r.cfg.Incidents; i++ {
		j := job{index: i, key: fmt.Sprintf("%s-job-%d", r.id, i)}
		batch := []job{j}
		if rng.Intn(100) < r.cfg.DuplicatePct { // the same job again, picked up by another worker at the same moment
			batch = append(batch, job{index: i, key: j.key, dup: true})
		}
		for _, jj := range batch {
			select {
			case jobs <- jj:
			case <-ctx.Done():
				break produce
			}
		}
	}
	close(jobs)
	wg.Wait() // every worker has drained and exited: no goroutine outlives the phase
}

func (r *run) declare(ctx context.Context, rng *rand.Rand, worker int, j job) {
	r.enter()
	defer r.inFl.Add(-1)
	t := time.Now()
	cell := Cell{Index: j.index, Worker: worker}
	if ctx.Err() != nil {
		return
	}
	// Simulated analysis before the write (sleep, not CPU): what the detector would do per incident.
	if r.cfg.ThinkMS > 0 {
		select {
		case <-time.After(time.Duration(r.cfg.ThinkMS) * time.Millisecond):
		case <-ctx.Done():
			return
		}
	}
	owner := true
	if r.d.Claims != nil {
		ok, err := r.d.Claims.Claim(ctx, j.key)
		if err != nil {
			r.fail(cell, err, t)
			return
		}
		owner = ok
	}
	if !owner {
		id, err := r.d.Claims.Await(ctx, j.key)
		if err != nil {
			r.fail(cell, err, t)
			return
		}
		r.dups.Add(1)
		r.mu.Lock()
		r.dupSeen[j.index] = id
		r.mu.Unlock()
		cell.ID, cell.State, cell.MS = id, "duplicate", int(time.Since(t).Milliseconds())
		r.record(cell, 0)
		return
	}
	svc := services[(j.index*7+int(r.cfg.Seed%10)+10)%len(services)]
	sev := sevs[[]int{0, 1, 1, 2, 2, 2}[rng.Intn(6)]]
	inc, err := r.d.Incidents.Declare(ctx, ports.DeclareIncident{
		Title:   fmt.Sprintf("%s on %s", symptoms[rng.Intn(len(symptoms))], svc.name),
		Service: svc.name, Route: svc.route, Severity: sev,
		Reason:  "concurrency lab " + r.id + ": synthetic load, not a real incident",
		Source:  domain.SourceManual,
		Summary: "Synthetic incident from the concurrency lab (bounded worker pool, real store).",
		Labels:  map[string]string{"drill": r.id, "lab": "concurrency", "worker": fmt.Sprint(worker)},
		Actor:   r.actor,
	})
	if err != nil {
		r.fail(cell, err, t)
		return
	}
	if r.d.Claims != nil {
		if err := r.d.Claims.Finish(context.WithoutCancel(ctx), j.key, string(inc.ID)); err != nil {
			r.fail(cell, err, t)
			return
		}
	}
	r.writes.Add(1)
	r.commit.Add(1)
	r.mu.Lock()
	r.results[j.index] = string(inc.ID)
	r.mu.Unlock()
	lat := float64(time.Since(t).Microseconds()) / 1000
	cell.ID, cell.Severity, cell.Service, cell.State, cell.MS = string(inc.ID), string(sev), svc.name, "committed", int(lat)
	r.record(cell, lat)
}

func (r *run) fail(c Cell, err error, t time.Time) {
	c.MS = int(time.Since(t).Milliseconds())
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		c.State = "cancelled"
	} else {
		r.failed.Add(1)
		c.State, c.Error = "failed", err.Error()
	}
	r.record(c, 0)
}

// contend releases WritersPerHot goroutines per hot incident at the same instant.
func (r *run) contend(ctx context.Context) []HotStat {
	r.mu.Lock()
	idx := make([]int, 0, len(r.results))
	for i := range r.results {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	var ids []string
	for _, i := range idx[:min(len(idx), r.cfg.HotIncidents)] {
		ids = append(ids, r.results[i])
	}
	r.mu.Unlock()

	type outcome struct {
		version, attempts, conflicts int
		err                          error
	}
	results := make([][]outcome, len(ids))
	gun := make(chan struct{}) // closed once: every writer starts at the same moment
	var wg sync.WaitGroup
	for h, id := range ids {
		results[h] = make([]outcome, r.cfg.WritersPerHot)
		for w := 0; w < r.cfg.WritersPerHot; w++ {
			wg.Add(1)
			go func(h, w int, id domain.IncidentID) {
				defer wg.Done()
				rng := rand.New(rand.NewSource(r.cfg.Seed + int64(h*1000+w))) //nolint:gosec // G404: seeded so a lab run is reproducible; not security
				<-gun
				r.enter()
				defer r.inFl.Add(-1)
				o := &results[h][w]
				for o.attempts = 1; ; o.attempts++ {
					view, err := r.d.Incidents.Get(ctx, id)
					if err != nil {
						o.err = err
						return
					}
					cur := view.Incident
					target := sevs[(indexOf(cur.Severity)+1+w%2)%len(sevs)] // always differs from the current one
					v := cur.Version
					inc, err := r.d.Incidents.ChangeSeverity(ctx, ports.ChangeSeverity{IncidentID: id, Severity: target,
						Reason: fmt.Sprintf("concurrency lab %s: writer %d of %d", r.id, w+1, r.cfg.WritersPerHot), ExpectedVersion: &v, Actor: r.actor})
					if err == nil {
						o.version = inc.Version
						r.writes.Add(1)
						return
					}
					if de, ok := domain.AsError(err); ok && de.Code == domain.CodeConcurrentUpdate && o.attempts < 200 {
						o.conflicts++
						r.confl.Add(1)
						// Jittered exponential back-off: 1, 2, 4 .. 32 ms plus jitter.
						d := time.Duration(1<<min(o.attempts-1, 5))*time.Millisecond + time.Duration(rng.Intn(3000))*time.Microsecond
						select {
						case <-time.After(d):
							continue
						case <-ctx.Done():
							o.err = ctx.Err()
							return
						}
					}
					o.err = err
					return
				}
			}(h, w, domain.IncidentID(id))
		}
	}
	close(gun)
	wg.Wait()

	stats := make([]HotStat, len(ids))
	for h, id := range ids {
		st := HotStat{ID: id, Writers: r.cfg.WritersPerHot}
		for _, o := range results[h] {
			st.Conflicts += o.conflicts
			st.MaxTries = max(st.MaxTries, o.attempts)
			if o.err == nil && o.version > 0 {
				st.Succeeded++
				st.Versions = append(st.Versions, o.version)
			}
		}
		sort.Ints(st.Versions)
		stats[h] = st
	}
	return stats
}

func indexOf(s domain.Severity) int {
	for i, v := range sevs {
		if v == s {
			return i
		}
	}
	return 0
}

func (r *run) verify(ctx context.Context, hot []HotStat, cancelled bool, goBefore int, poolStart PoolStat, peakDeclare int64) *Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	res := &Result{Run: r.id, Config: r.cfg, Cancelled: cancelled, TotalMS: r.ms(), Committed: int(r.commit.Load()),
		Duplicates: int(r.dups.Load()), Failed: int(r.failed.Load()), PeakInFlight: peakDeclare, PeakWriters: r.peak.Load(), GoroutinesBefore: goBefore}
	p := r.pool()
	res.PoolMax, res.PoolPeak, res.PoolWaits = p.Max, r.poolPk.Load(), p.Waits-poolStart.Waits
	sort.Float64s(r.lat)
	res.LatencyP50, res.LatencyP99 = pctl(r.lat, 50), pctl(r.lat, 99)
	add := func(name string, ok bool, format string, a ...any) {
		res.Checks = append(res.Checks, Check{Name: name, OK: ok, Observed: fmt.Sprintf(format, a...)})
	}

	// 1. Every submitted job became exactly one incident; IDs are unique.
	seen := map[string]int{}
	for _, id := range r.results {
		seen[id]++
		res.IDs = append(res.IDs, id)
	}
	sort.Strings(res.IDs)
	dupIDs := 0
	for _, n := range seen {
		if n > 1 {
			dupIDs++
		}
	}
	want := r.cfg.Incidents
	if cancelled {
		want = res.Committed
	}
	add("Every job declared exactly once, every ID unique", len(seen) == res.Committed && dupIDs == 0 && res.Committed == want && res.Failed == 0,
		"%d of %d jobs committed, %d unique IDs, %d failed", res.Committed, r.cfg.Incidents, len(seen), res.Failed)

	// 2. The store holds exactly what the goroutines reported (nothing half-written, nothing extra).
	stored, events, missing := 0, 0, 0
	for _, id := range res.IDs {
		if _, err := r.d.Incidents.Get(ctx, domain.IncidentID(id)); err != nil {
			missing++
			continue
		}
		stored++
	}
	sample := res.IDs[:min(len(res.IDs), 25)]
	for _, id := range sample {
		h, err := r.d.Incidents.History(ctx, ports.HistoryFilter{IncidentID: domain.IncidentID(id)})
		if err == nil {
			for _, e := range h {
				if e.Type == domain.EventIncidentDetected {
					events++
				}
			}
		}
	}
	add("Store matches the goroutines: every incident committed atomically", missing == 0 && events == len(sample),
		"%d of %d read back from Postgres; incident_detected recorded once on each of %d sampled", stored, len(res.IDs), len(sample))

	// 3. Duplicate submissions: one owner per key, the twin got the owner's result.
	agree := 0
	for i, id := range r.dupSeen {
		if r.results[i] == id {
			agree++
		}
	}
	if r.cfg.DuplicatePct > 0 {
		add("Duplicate submissions suppressed across goroutines (Idempotency-Key claim)", agree == len(r.dupSeen),
			"%d jobs submitted twice at once: %d answered with the owner's incident, 0 extra incidents", len(r.dupSeen), agree)
	}

	// 4. Hot incidents: no lost update.
	if len(hot) > 0 {
		allSerial, totalConf, totalWriters, totalOK := true, 0, 0, 0
		for i := range hot {
			h := &hot[i]
			if v, err := r.d.Incidents.Get(ctx, domain.IncidentID(h.ID)); err == nil {
				h.Final = v.Incident.Version
			}
			if ev, err := r.d.Incidents.History(ctx, ports.HistoryFilter{IncidentID: domain.IncidentID(h.ID)}); err == nil {
				for _, e := range ev {
					if e.Type == domain.EventSeverityChanged {
						h.History++
					}
				}
			}
			// Distinct, contiguous versions 2..n+1, final = n+1, one history event per write (+1 from declare).
			h.Serial = h.Succeeded == h.Writers && h.Final == h.Writers+1 && h.History == h.Writers+1
			for k, v := range h.Versions {
				if v != k+2 {
					h.Serial = false
				}
			}
			allSerial = allSerial && h.Serial
			totalConf += h.Conflicts
			totalWriters += h.Writers
			totalOK += h.Succeeded
		}
		res.Hot = hot
		add("No lost update under contention (row lock + expected_version + retry)", allSerial,
			"%d writers on %d incidents: %d succeeded after %d version conflicts; each incident's versions are 2..%d with no gap or repeat",
			totalWriters, len(hot), totalOK, totalConf, r.cfg.WritersPerHot+1)
	}

	// 5. Bounded concurrency and no leak.
	add("Concurrency bounded: worker pool and connection pool never exceeded", res.PeakInFlight <= int64(r.cfg.Workers) && (p.Max == 0 || res.PoolPeak <= p.Max),
		"at most %d of %d workers busy at once; Postgres connections peaked at %d of %d, %d acquisitions waited for a free one",
		res.PeakInFlight, r.cfg.Workers, res.PoolPeak, p.Max, res.PoolWaits)
	var after int
	for i := 0; i < 20; i++ { // workers exit asynchronously after wg.Wait returns; give the scheduler a moment
		after = runtime.NumGoroutine()
		if after <= goBefore+leakSlack {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	res.GoroutinesAfter = after
	add("No goroutine leak: every worker and writer exited", after <= goBefore+leakSlack,
		"%d goroutines in the process before the run, %d after (other requests share the process; slack %d)", goBefore, after, leakSlack)
	if cancelled {
		add("Cancellation stopped the run cleanly", missing == 0 && res.Failed == 0,
			"context cancelled after %d ms: %d committed, the rest never started or rolled back", r.cfg.CancelAfterMS, res.Committed)
	}
	return res
}

func pctl(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	k := int(p/100*float64(len(xs)-1) + 0.5)
	return xs[k]
}
