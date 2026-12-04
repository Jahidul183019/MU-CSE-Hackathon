// Command seed prepares demo data. With -reset it first drops and re-creates the
// schema (the history is append-only, so a reset is the only way back to zero).
//
//	seed            # seed only if there are no incidents yet
//	seed -reset     # wipe everything, migrate, seed
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"chabagan/internal/core/ports"
	"chabagan/internal/demo"
	"chabagan/internal/platform/bootstrap"
)

func main() {
	reset := flag.Bool("reset", false, "drop all tables, migrate and seed (demo reset)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *reset); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, reset bool) error {
	app, err := bootstrap.Start(ctx, "seed", bootstrap.Options{ResetSchema: reset})
	if err != nil {
		return err
	}
	defer app.Close()

	existing, err := app.Incidents.List(ctx, ports.IncidentFilter{Limit: 1})
	if err != nil {
		return err
	}
	if len(existing.Items) > 0 {
		fmt.Println("incidents already exist; nothing seeded (use -reset to start from zero)")
		return nil
	}
	incs, err := demo.Seed(ctx, app.Incidents, app.Store, app.Clock)
	if err != nil {
		return err
	}
	fmt.Printf("%-9s %-18s %-13s %s\n", "ID", "STATUS", "SEVERITY", "TITLE")
	for _, inc := range incs {
		fmt.Printf("%-9s %-18s %-13s %s\n", inc.ID, inc.Status, inc.Severity, inc.Title)
	}
	return nil
}
