// Command api is the platform API. Two instances run behind nginx (R17). They are
// stateless; Postgres is the only shared state. Each owner wires their area in
// their own wire_<area>.go file, so this file rarely changes.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"chabagan/internal/adapters/tracing"
	httpapi "chabagan/internal/http"
	"chabagan/internal/platform/bootstrap"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "api:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	app, err := bootstrap.Start(ctx, "api", bootstrap.Options{})
	if err != nil {
		return err
	}
	defer app.Close()
	stopTracing := startTracing(app) // wire_tracing.go (R13: own traces, opt-in)
	defer stopTracing()

	deps := wireCore(app)              // wire_core.go   (M1)
	deps.Detect = wireDetect(ctx, app) // wire_detect.go (M2)
	deps.Agent = wireAgent(ctx, app)   // wire_agent.go  (M3)
	deps.Readiness = append(deps.Readiness, deps.Agent.Readiness...)
	deps.Workflow = wireWorkflow(ctx, app, deps) // wire_workflow.go (core incident chain)
	deps.Advanced = wireAdvanced(app)            // wire_advanced.go (Part II: R8-R10)

	srv := &http.Server{
		Addr:              app.Cfg.HTTP.Addr,
		Handler:           tracing.Middleware(tracer, httpapi.NewRouter(deps)),
		ReadHeaderTimeout: app.Cfg.HTTP.ReadHeaderTimeout,
		WriteTimeout:      app.Cfg.HTTP.WriteTimeout,
		IdleTimeout:       90 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		app.Log.Info("listening", "addr", srv.Addr)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}
	// Graceful shutdown: stop accepting, drain in-flight requests, then exit.
	// nginx sends new requests to the other instance meanwhile.
	app.Log.Info("shutting down: draining in-flight requests", "grace", app.Cfg.HTTP.ShutdownGrace)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), app.Cfg.HTTP.ShutdownGrace)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
