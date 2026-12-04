// Package arch enforces the hexagonal boundary (statement Section 19): the domain
// core imports only the standard library and other core packages. No HTTP, no SQL,
// no LLM SDK, no adapters. The build fails on any violation.
package arch

import (
	"os/exec"
	"strings"
	"testing"
)

// Standard-library packages the core must still not use: they are adapter concerns.
var forbiddenStd = []string{"net/http", "database/sql", "os/exec", "net/rpc"}

func TestCoreImportsOnlyStdlibAndCore(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}}|{{join .Imports ","}}`, "chabagan/internal/core/...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 4 {
		t.Fatalf("expected the core packages, got %q", out)
	}
	for _, line := range lines {
		pkg, imports, _ := strings.Cut(line, "|")
		for _, imp := range strings.Split(imports, ",") {
			if imp == "" {
				continue
			}
			if violates(imp) {
				t.Errorf("%s imports %s: the core may import only the standard library and chabagan/internal/core/...", pkg, imp)
			}
		}
	}
}

func violates(imp string) bool {
	for _, f := range forbiddenStd {
		if imp == f || strings.HasPrefix(imp, f+"/") {
			return true
		}
	}
	if strings.HasPrefix(imp, "chabagan/") {
		return !strings.HasPrefix(imp, "chabagan/internal/core/")
	}
	first := strings.SplitN(imp, "/", 2)[0]
	return strings.Contains(first, ".") // third-party module (github.com/..., golang.org/x/...)
}
