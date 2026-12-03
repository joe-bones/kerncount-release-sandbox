package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// The locks are produced (scripts/lock.sh in CI) and tested with the same uv the launcher installs them with.
func TestCIUsesThePinnedUV(t *testing.T) {
	re := regexp.MustCompile(`(?m)^\s*UV_VERSION:\s*"([^"]+)"`)
	for _, wf := range []string{"release.yml", "locks.yml"} {
		b, err := os.ReadFile(filepath.Join("..", ".github", "workflows", wf))
		if err != nil {
			t.Fatal(err)
		}
		m := re.FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s: no UV_VERSION", wf)
		}
		if string(m[1]) != uvVersion {
			t.Errorf("%s: UV_VERSION %s, launcher pins uv %s", wf, m[1], uvVersion)
		}
		if regexp.MustCompile(`(?m)^\s*version:\s*"`).Match(b) {
			t.Errorf("%s: a setup-uv step has a literal version; use ${{ env.UV_VERSION }}", wf)
		}
	}
}
