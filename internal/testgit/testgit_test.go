package testgit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsolateRepositoryEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, "next-index.lock"))
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
	t.Setenv("GIT_WORK_TREE", dir)
	t.Setenv("GIT_EDITOR", "fixture-editor")

	if err := IsolateRepositoryEnvironment(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"GIT_INDEX_FILE", "GIT_DIR", "GIT_WORK_TREE"} {
		if _, ok := os.LookupEnv(name); ok {
			t.Errorf("%s is still set", name)
		}
	}
	if got := os.Getenv("GIT_EDITOR"); got != "fixture-editor" {
		t.Errorf("GIT_EDITOR = %q, want it preserved", got)
	}
}

func TestIsolateRepositoryEnvironmentReportsProbeFailure(t *testing.T) {
	index := filepath.Join(t.TempDir(), "next-index.lock")
	t.Setenv("GIT_INDEX_FILE", index)
	t.Setenv("PATH", "")

	if err := IsolateRepositoryEnvironment(); err == nil {
		t.Fatal("expected an error when Git is unavailable")
	}
	if got := os.Getenv("GIT_INDEX_FILE"); got != index {
		t.Errorf("GIT_INDEX_FILE = %q, want %q after probe failure", got, index)
	}
}
