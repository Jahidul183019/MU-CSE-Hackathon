package main

import (
	"chabagan/internal/adapters/remediation/gitpr"
	"chabagan/internal/core/ports"
	httpapi "chabagan/internal/http"
)

// wireGit attaches the simulated Git host for R11 revert PRs.
func wireGit(d *httpapi.AdvancedDeps) {
	host := gitpr.New(nil)
	d.Git = host
	d.FailingGit = func(step string) ports.GitHost { return host.WithFailure(step) }
}
