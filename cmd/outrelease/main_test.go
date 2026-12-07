package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/outelier/outrelease/internal/testgit"
)

func TestMain(m *testing.M) {
	if err := testgit.IsolateRepositoryEnvironment(); err != nil {
		panic(err)
	}
	m.Run()
}

func TestWithRootCommand(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"empty", nil, []string{"release"}},
		{"flags only", []string{"--json", "--dry-run"}, []string{"--json", "--dry-run", "release"}},
		{"cwd value", []string{"--cwd", "repo", "--dry-run"}, []string{"--cwd", "repo", "--dry-run", "release"}},
		{"cwd value missing", []string{"--cwd"}, []string{"--cwd", "release"}},
		{"cwd equals", []string{"--cwd=repo"}, []string{"--cwd=repo", "release"}},
		{"config value", []string{"--config", "outrelease.yaml"}, []string{"--config", "outrelease.yaml", "release"}},
		{"config equals", []string{"--config=outrelease.yaml"}, []string{"--config=outrelease.yaml", "release"}},
		{"terminator only", []string{"--"}, []string{"--", "release"}},
		{"terminator command", []string{"--", "--dry-run"}, []string{"--", "--dry-run"}},
		{"command", []string{"next"}, []string{"next"}},
		{"unknown flag", []string{"--unknown"}, []string{"--unknown"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := withRootCommand(tt.args); strings.Join(got, "\x00") != strings.Join(tt.want, "\x00") {
				t.Fatalf("withRootCommand(%q) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}

func TestBinaryRootCommands(t *testing.T) {
	binary := buildTestBinary(t)
	dir := t.TempDir()
	git(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "outrelease.yaml"), []byte("version: 1\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(context.Background(), binary, "--cwd", dir, "--dry-run")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("outrelease --dry-run: %v\n%s", err, stderr.String())
	}
	const want = "version: 0.1.0-rc.0\ntag: v0.1.0-rc.0\nprevious: -\nincrement: initial\nchannel: rc\nchangelog: CHANGELOG.md\n"
	if stdout.String() != want {
		t.Fatalf("outrelease --dry-run = %q, want %q", stdout.String(), want)
	}

	cmd = exec.CommandContext(context.Background(), binary, "--cwd", dir)
	cmd.Stdout, cmd.Stderr = &bytes.Buffer{}, &bytes.Buffer{}
	if err := cmd.Run(); err == nil {
		t.Fatal("bare outrelease succeeded without a release implementation")
	}

	output, err := exec.CommandContext(context.Background(), binary, "--version").Output()
	if err != nil || string(output) != "0.0.0-dev\n" {
		t.Fatalf("outrelease --version = %q, %v", output, err)
	}
}

func TestBinaryVersionCanBeInjected(t *testing.T) {
	binary := buildTestBinary(t, "-X", "main.version=1.2.3")
	output, err := exec.CommandContext(context.Background(), binary, "--version").Output()
	if err != nil || string(output) != "1.2.3\n" {
		t.Fatalf("injected outrelease --version = %q, %v", output, err)
	}
}

func buildTestBinary(t *testing.T, ldflags ...string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "outrelease")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	args := []string{"build", "-o", binary}
	if len(ldflags) != 0 {
		args = append(args, "-ldflags", strings.Join(ldflags, " "))
	}
	args = append(args, ".")
	build := exec.CommandContext(context.Background(), "go", args...)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	return binary
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	argv := append([]string{"-C", dir}, args...)
	if output, err := exec.CommandContext(context.Background(), "git", argv...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}
