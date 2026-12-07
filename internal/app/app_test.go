package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/outelier/core/cli"
	"github.com/outelier/core/gitx"

	"github.com/outelier/outrelease/internal/config"
	"github.com/outelier/outrelease/internal/history"
	"github.com/outelier/outrelease/internal/release"
	"github.com/outelier/outrelease/internal/semver"
	"github.com/outelier/outrelease/internal/testgit"
)

func TestMain(m *testing.M) {
	if err := testgit.IsolateRepositoryEnvironment(); err != nil {
		panic(err)
	}
	m.Run()
}

func TestInitWritesCommentedSpecStarter(t *testing.T) {
	dir := t.TempDir()

	code, out, _ := runCLI(t, dir, "init")
	if code != cli.ExitOK {
		t.Fatalf("outrelease init = %d, want %d", code, cli.ExitOK)
	}
	if out != "" {
		t.Fatalf("outrelease init wrote %q to stdout", out)
	}

	data, err := os.ReadFile(filepath.Join(dir, "outrelease.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte("# Outrelease configuration.")) || !bytes.Contains(data, []byte("# initial-version: 0.1.0-rc.0")) {
		t.Fatalf("starter configuration is not the commented spec variant:\n%s", data)
	}
	if _, err := config.Decode(data, dir); err != nil {
		t.Fatalf("starter configuration does not decode: %v", err)
	}

	if code, _, _ := runCLI(t, dir, "init"); code != cli.ExitError {
		t.Fatalf("second outrelease init = %d, want %d", code, cli.ExitError)
	}
	if code, _, _ := runCLI(t, dir, "config", "validate"); code != cli.ExitOK {
		t.Fatalf("outrelease config validate = %d, want %d", code, cli.ExitOK)
	}
}

func TestVersionIsBareSemVer(t *testing.T) {
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), []string{"--version"}, cli.Streams{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errOut,
	}, New("1.2.3"))
	if code != cli.ExitOK {
		t.Fatalf("outrelease --version = %d, want %d (%s)", code, cli.ExitOK, errOut.String())
	}
	if got, want := out.String(), "1.2.3\n"; got != want {
		t.Fatalf("outrelease --version printed %q, want %q", got, want)
	}
}

func TestNextJSONExactNineKeysAndNullCommit(t *testing.T) {
	dir := initRepo(t)
	writeConfig(t, dir, "version: 1\n")
	commitFile(t, dir, "first.txt", "one\n", "chore: initial")
	mustGit(t, dir, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
	commitFile(t, dir, "feature.txt", "two\n", "feat: add feature")

	statusBefore := mustGit(t, dir, "status", "--porcelain")
	refsBefore := mustGit(t, dir, "for-each-ref")

	code, out, errOut := runCLI(t, dir, "next", "--json")
	if code != cli.ExitOK {
		t.Fatalf("outrelease next --json = %d, want %d (%s)", code, cli.ExitOK, errOut)
	}
	const want = `{"schema_version":1,"version":"1.1.0","tag":"v1.1.0","previous_version":"1.0.0","increment":"minor","channel":null,"prerelease":false,"commit":null,"changelog":"CHANGELOG.md"}` + "\n"
	if out != want {
		t.Fatalf("outrelease next --json = %q, want %q", out, want)
	}

	if got := mustGit(t, dir, "status", "--porcelain"); got != statusBefore {
		t.Fatalf("next changed the working tree: %q -> %q", statusBefore, got)
	}
	if got := mustGit(t, dir, "for-each-ref"); got != refsBefore {
		t.Fatalf("next changed refs: %q -> %q", refsBefore, got)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "outrelease")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("next created release state: %v", err)
	}

	code, out, _ = runCLI(t, dir, "next")
	if code != cli.ExitOK || out != "1.1.0\n" {
		t.Fatalf("outrelease next = %d, %q; want 0, %q", code, out, "1.1.0\n")
	}
}

func TestCurrentUsesHighestSemverReachableTag(t *testing.T) {
	dir := initRepo(t)
	writeConfig(t, dir, "version: 1\n")

	commitFile(t, dir, "one.txt", "one\n", "chore: one")
	mustGit(t, dir, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
	newest := commitFile(t, dir, "two.txt", "two\n", "feat: two")
	mustGit(t, dir, "tag", "-a", "v2.0.0", "-m", "v2.0.0")
	mustGit(t, dir, "tag", "-a", "v1.5.0", "-m", "v1.5.0")

	mustGit(t, dir, "checkout", "-b", "side")
	side := commitFile(t, dir, "side.txt", "side\n", "feat: side")
	mustGit(t, dir, "tag", "-a", "v9.0.0", "-m", "v9.0.0")
	mustGit(t, dir, "checkout", "main")
	if side == newest {
		t.Fatal("side commit unexpectedly equals main HEAD")
	}

	code, out, errOut := runCLI(t, dir, "current", "--json")
	if code != cli.ExitOK {
		t.Fatalf("outrelease current --json = %d, want %d (%s)", code, cli.ExitOK, errOut)
	}
	want := fmt.Sprintf(`{"schema_version":1,"version":"2.0.0","tag":"v2.0.0","previous_version":null,"increment":"none","channel":null,"prerelease":false,"commit":%q,"changelog":"CHANGELOG.md"}`+"\n", newest)
	if out != want {
		t.Fatalf("outrelease current --json = %q, want %q", out, want)
	}

	code, out, _ = runCLI(t, dir, "current")
	if code != cli.ExitOK || out != "2.0.0\n" {
		t.Fatalf("outrelease current = %d, %q; want 0, %q", code, out, "2.0.0\n")
	}
}

func TestUnbornRepositoryPlansButCannotMutate(t *testing.T) {
	dir := initRepo(t)
	writeConfig(t, dir, "version: 1\n")

	code, out, errOut := runCLI(t, dir, "current", "--json")
	if code != cli.ExitOK {
		t.Fatalf("current in unborn repository = %d, want %d (%s)", code, cli.ExitOK, errOut)
	}
	const wantCurrent = `{"schema_version":1,"version":"0.1.0-rc.0","tag":"","previous_version":null,"increment":"none","channel":"rc","prerelease":true,"commit":null,"changelog":"CHANGELOG.md"}` + "\n"
	if out != wantCurrent {
		t.Fatalf("current in unborn repository = %q, want %q", out, wantCurrent)
	}

	code, out, errOut = runCLI(t, dir, "next", "--json")
	if code != cli.ExitOK {
		t.Fatalf("next in unborn repository = %d, want %d (%s)", code, cli.ExitOK, errOut)
	}
	const wantNext = `{"schema_version":1,"version":"0.1.0-rc.0","tag":"v0.1.0-rc.0","previous_version":null,"increment":"initial","channel":"rc","prerelease":true,"commit":null,"changelog":"CHANGELOG.md"}` + "\n"
	if out != wantNext {
		t.Fatalf("next in unborn repository = %q, want %q", out, wantNext)
	}

	out, _, err := runApp(t, cli.Invocation{CWD: dir, DryRun: true, JSON: true})
	if err != nil {
		t.Fatalf("dry run in unborn repository = %v, want nil", err)
	}
	if out != wantNext {
		t.Fatalf("dry run in unborn repository = %q, want %q", out, wantNext)
	}

	out, _, err = runApp(t, cli.Invocation{CWD: dir, DryRun: true})
	if err != nil {
		t.Fatalf("dry run summary in unborn repository = %v, want nil", err)
	}
	const wantSummary = "version: 0.1.0-rc.0\ntag: v0.1.0-rc.0\nprevious: -\nincrement: initial\nchannel: rc\nchangelog: CHANGELOG.md\n"
	if out != wantSummary {
		t.Fatalf("dry run summary in unborn repository = %q, want %q", out, wantSummary)
	}

	code, out, _ = runCLI(t, dir, "next")
	if code != cli.ExitOK || out != "0.1.0-rc.0\n" {
		t.Fatalf("next in unborn repository = %d, %q; want 0, %q", code, out, "0.1.0-rc.0\n")
	}

	if _, _, err := runApp(t, cli.Invocation{CWD: dir}); err == nil {
		t.Fatal("mutating release in unborn repository returned nil error")
	}
	if got := mustGit(t, dir, "for-each-ref"); got != "" {
		t.Fatalf("planning commands created refs: %q", got)
	}
}

func TestNoChangesObeysConfig(t *testing.T) {
	dir := initRepo(t)
	writeConfig(t, dir, "version: 1\n")
	commitFile(t, dir, "one.txt", "one\n", "chore: one")
	mustGit(t, dir, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
	commitFile(t, dir, "docs.txt", "docs\n", "docs: update")

	if code, out, errOut := runCLI(t, dir, "next", "--json"); code != cli.ExitError {
		t.Fatalf("next with no changes = %d, %q (%s); want exit %d", code, out, errOut, cli.ExitError)
	}
	if _, _, err := runApp(t, cli.Invocation{CWD: dir, DryRun: true, JSON: true}); err == nil {
		t.Fatal("dry run with no changes returned nil error")
	}

	writeConfig(t, dir, "version: 1\nversioning:\n  no-changes: ignore\n")
	code, out, errOut := runCLI(t, dir, "next", "--json")
	if code != cli.ExitOK {
		t.Fatalf("next with no-changes ignore = %d, want %d (%s)", code, cli.ExitOK, errOut)
	}
	const want = `{"schema_version":1,"version":"1.0.0","tag":"v1.0.0","previous_version":"1.0.0","increment":"none","channel":null,"prerelease":false,"commit":null,"changelog":"CHANGELOG.md"}` + "\n"
	if out != want {
		t.Fatalf("next with no-changes ignore = %q, want %q", out, want)
	}
}

func TestLoadUsesInvocationCWDAndExplicitRelativeConfig(t *testing.T) {
	dir := initRepo(t)
	writeConfig(t, dir, "version: 1\nchangelog:\n  path: ROOT.md\n")
	commitFile(t, dir, "one.txt", "one\n", "chore: one")
	mustGit(t, dir, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
	commitFile(t, dir, "two.txt", "two\n", "feat: two")

	sub := filepath.Join(dir, "nested")
	if err := os.Mkdir(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, sub, "version: 1\nchangelog:\n  path: SUB.md\n")

	code, out, errOut := runCLI(t, sub, "next", "--json")
	if code != cli.ExitOK {
		t.Fatalf("next from subdirectory = %d, want %d (%s)", code, cli.ExitOK, errOut)
	}
	if !strings.Contains(out, `"changelog":"SUB.md"`) {
		t.Fatalf("next from subdirectory did not use the discovered subdirectory config: %q", out)
	}

	code, out, errOut = runCLI(t, sub, "--config", "../outrelease.yaml", "next", "--json")
	if code != cli.ExitOK {
		t.Fatalf("next with explicit relative config = %d, want %d (%s)", code, cli.ExitOK, errOut)
	}
	if !strings.Contains(out, `"changelog":"ROOT.md"`) {
		t.Fatalf("next with explicit relative config = %q, want root config", out)
	}

	if code, _, errOut := runCLI(t, sub, "--config", "../outrelease.yaml", "config", "validate"); code != cli.ExitOK {
		t.Fatalf("config validate with explicit relative config = %d, want %d (%s)", code, cli.ExitOK, errOut)
	}
	if code, _, errOut := runCLI(t, sub, "--config", "../outrelease.yaml", "doctor"); code != cli.ExitOK {
		t.Fatalf("doctor with explicit relative config = %d, want %d (%s)", code, cli.ExitOK, errOut)
	}
}

func TestDryRunIsReadOnlyAndRunsNoLifecycle(t *testing.T) {
	dir := initRepo(t)
	writeConfig(t, dir, `version: 1
lifecycle:
  preflight:
    - [git, tag, lifecycle-ran]
`)
	commitFile(t, dir, "one.txt", "one\n", "chore: one")
	mustGit(t, dir, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
	commitFile(t, dir, "feature.txt", "two\n", "feat: two")

	statusBefore := mustGit(t, dir, "status", "--porcelain")
	refsBefore := mustGit(t, dir, "for-each-ref")

	out, errOut, err := runApp(t, cli.Invocation{CWD: dir, DryRun: true})
	if err != nil {
		t.Fatalf("outrelease --dry-run = %v, want nil (%s)", err, errOut)
	}
	const want = "version: 1.1.0\ntag: v1.1.0\nprevious: 1.0.0\nincrement: minor\nchannel: -\nchangelog: CHANGELOG.md\n"
	if out != want {
		t.Fatalf("outrelease --dry-run = %q, want %q", out, want)
	}
	if got := mustGit(t, dir, "tag", "-l", "lifecycle-ran"); got != "" {
		t.Fatalf("dry run ran configured lifecycle: %q", got)
	}
	if got := mustGit(t, dir, "status", "--porcelain"); got != statusBefore {
		t.Fatalf("dry run changed the working tree: %q -> %q", statusBefore, got)
	}
	if got := mustGit(t, dir, "for-each-ref"); got != refsBefore {
		t.Fatalf("dry run changed refs: %q -> %q", refsBefore, got)
	}
}

func TestInferUsesHighestQualityChange(t *testing.T) {
	t.Parallel()

	increments := map[string]string{
		"feat":     "minor",
		"fix":      "patch",
		"perf":     "patch",
		"refactor": "none",
		"chore":    "none",
	}
	tests := []struct {
		name     string
		commits  []history.Commit
		want     string
		wantNone bool
	}{
		{name: "feat", commits: []history.Commit{{Type: "feat"}}, want: "minor"},
		{name: "fix", commits: []history.Commit{{Type: "fix"}}, want: "patch"},
		{name: "perf", commits: []history.Commit{{Type: "perf"}}, want: "patch"},
		{name: "refactor none", commits: []history.Commit{{Type: "refactor"}}, wantNone: true},
		{name: "chore none", commits: []history.Commit{{Type: "chore"}}, wantNone: true},
		{name: "unconfigured", commits: []history.Commit{{Type: "docs"}}, wantNone: true},
		{name: "breaking marker", commits: []history.Commit{{Type: "feat", Breaking: true}}, want: "major"},
		{name: "breaking footer", commits: []history.Commit{{Type: "fix", Breaking: true}}, want: "major"},
		{name: "mixed", commits: []history.Commit{{Type: "fix"}, {Type: "feat"}, {Breaking: true}}, want: "major"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := history.Infer(tt.commits, increments, "major")
			if tt.wantNone {
				if !errors.Is(err, history.ErrNoChanges) {
					t.Fatalf("Infer() error = %v, want ErrNoChanges", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Infer() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("Infer() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSemVerAndRefRangeTable(t *testing.T) {
	t.Run("semver", func(t *testing.T) {
		tests := []struct {
			version string
			kind    string
			want    string
		}{
			{"1.2.3", "major", "2.0.0"},
			{"1.2.3", "minor", "1.3.0"},
			{"1.2.3", "patch", "1.2.4"},
			{"1.2.3-rc.1", "patch", "1.2.4"},
		}
		for _, tt := range tests {
			t.Run(tt.version+" "+tt.kind, func(t *testing.T) {
				version, err := semver.Parse(tt.version)
				if err != nil {
					t.Fatal(err)
				}
				next, err := semver.Next(version, tt.kind)
				if err != nil {
					t.Fatal(err)
				}
				if got := next.String(); got != tt.want {
					t.Fatalf("Next(%q, %q) = %q, want %q", tt.version, tt.kind, got, tt.want)
				}
			})
		}
	})

	t.Run("ref range", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		first := commitFile(t, dir, "one.txt", "one\n", "feat: one")
		mustGit(t, dir, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
		second := commitFile(t, dir, "two.txt", "two\n", "fix: two")
		third := commitFile(t, dir, "three.txt", "three\n", "chore: three")

		repo, err := gitx.Discover(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		commits, err := history.Range(context.Background(), repo, "v1.0.0", "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		want := []history.Commit{
			{OID: third, Subject: "three", Type: "chore"},
			{OID: second, Subject: "two", Type: "fix"},
		}
		if len(commits) != len(want) {
			t.Fatalf("Range() returned %d commits, want %d", len(commits), len(want))
		}
		for i := range want {
			if commits[i].OID != want[i].OID || commits[i].Subject != want[i].Subject || commits[i].Type != want[i].Type {
				t.Fatalf("Range()[%d] = %#v, want %#v", i, commits[i], want[i])
			}
		}
		if first == second || second == third {
			t.Fatal("fixture commits are not distinct")
		}
	})

	t.Run("increment overflow", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		commitFile(t, dir, "one.txt", "one\n", "chore: one")
		mustGit(t, dir, "tag", "-a", "v18446744073709551615.0.0", "-m", "max")
		commitFile(t, dir, "two.txt", "two\n", "feat!: break")

		code, out, errOut := runCLI(t, dir, "next", "--json")
		if code != cli.ExitError {
			t.Fatalf("next with overflow = %d, %q (%s); want exit %d", code, out, errOut, cli.ExitError)
		}
	})
}

func TestSetVersionReportsExactAndRejectsNonIncreasing(t *testing.T) {
	dir := versionRepo(t, "v1.1.0")
	before := mustGit(t, dir, "for-each-ref")
	checkVersionPlan(t, dir, "1.2.0", "exact", "", "--set-version", "1.2.0")
	for _, value := range []string{"1.1.0", "1.1.0+new-build", "1.0.0", "1.1.0-rc.1", "not-semver"} {
		checkVersionError(t, dir, cli.ExitError, "--set-version", value)
	}
	checkVersionError(t, dir, cli.ExitUsage, "--set-version=v1.2.0")
	if got := mustGit(t, dir, "for-each-ref"); got != before {
		t.Fatalf("planning changed refs: %q -> %q", before, got)
	}
}

func TestSetVersionOrdersUnfamiliarChannels(t *testing.T) {
	dir := versionRepo(t, "v1.2.0-preview.99")
	checkVersionError(t, dir, cli.ExitError, "--set-version", "1.2.0-nightly.100")
	checkVersionPlan(t, dir, "1.2.0-zebra.1", "exact", "zebra", "--set-version", "1.2.0-zebra.1")
	checkVersionPlan(t, dir, "1.2.0", "exact", "", "--promote")
}

func TestSetVersionChannelFromPrerelease(t *testing.T) {
	checkVersionPlan(t, versionRepo(t, "v1.1.0"), "1.2.0-rc.0", "exact", "rc", "--set-version=1.2.0-rc.0")
}

func TestPrereleaseCounterAndBase(t *testing.T) {
	dir := versionRepo(t, "v1.2.0")
	commitFile(t, dir, "feature.txt", "feature\n", "feat: add capability")
	checkVersionPlan(t, dir, "1.3.0-rc.0", "minor", "rc", "--prerelease", "rc")
	mustGit(t, dir, "tag", "--no-sign", "-a", "v1.3.0-rc.0", "-m", "v1.3.0-rc.0")
	commitFile(t, dir, "fix.txt", "fix\n", "fix: correct capability")
	checkVersionPlan(t, dir, "1.3.0-rc.1", "exact", "rc", "--prerelease=rc")
	checkVersionPlan(t, dir, "1.3.1-beta.0", "patch", "beta", "--prerelease", "beta")
	for _, channel := range []string{"rc.1", "rc+meta", "01", "bad/channel"} {
		checkVersionError(t, dir, cli.ExitUsage, "--prerelease", channel)
	}
}

func TestPrereleaseEmptyRangeSameChannelBumps(t *testing.T) {
	checkVersionPlan(t, versionRepo(t, "v1.3.0-rc.9+build"), "1.3.0-rc.10", "exact", "rc", "--prerelease=rc")
}

func TestPrereleaseEmptyRangeOtherBaseExitsOne(t *testing.T) {
	checkVersionError(t, versionRepo(t, "v1.1.0"), cli.ExitError, "--prerelease", "rc")
	dir := versionRepo(t, "v1.3.0-rc.2")
	writeConfig(t, dir, "version: 1\nversioning:\n  no-changes: ignore\n")
	checkVersionError(t, dir, cli.ExitError, "--prerelease", "beta")
}

func TestInitialDoesNotBypassNoChanges(t *testing.T) {
	dir := versionRepo(t, "")
	checkVersionError(t, dir, cli.ExitError, "--no-tag")
	checkVersionError(t, dir, cli.ExitError, "--prerelease", "rc")
	writeConfig(t, dir, "version: 1\nversioning:\n  no-changes: ignore\n")
	checkVersionPlan(t, dir, "0.1.0-rc.0", "initial", "rc", "release")
	commitFile(t, dir, "fix.txt", "fix\n", "fix: make an initial change")
	checkVersionPlan(t, dir, "0.1.0-beta.0", "initial", "beta", "--prerelease", "beta")
}

func TestExplicitSelectorsBypassNoChanges(t *testing.T) {
	dir := versionRepo(t, "v1.2.3")
	for _, tt := range []struct{ increment, want string }{{"major", "2.0.0"}, {"minor", "1.3.0"}, {"patch", "1.2.4"}} {
		checkVersionPlan(t, dir, tt.want, tt.increment, "", "release", tt.increment)
	}
	checkVersionPlan(t, dir, "1.2.4", "patch", "", "patch", "--no-tag")
	checkVersionPlan(t, versionRepo(t, ""), "0.2.0", "minor", "", "minor")
	checkVersionPlan(t, versionRepo(t, ""), "2.0.0", "exact", "", "--set-version=2.0.0")
	unborn := initRepo(t)
	writeConfig(t, unborn, "version: 1\n")
	checkVersionPlan(t, unborn, "2.0.0", "exact", "", "--set-version=2.0.0")
	checkVersionError(t, unborn, cli.ExitError, "--prerelease=rc")
	if got := mustGit(t, unborn, "for-each-ref"); got != "" {
		t.Fatalf("planning created refs: %s", got)
	}
	if code, out, _ := runCLI(t, dir, "patch"); code != cli.ExitError || out != "" {
		t.Fatalf("patch without dry-run = %d, %q, want a non-mutating failure", code, out)
	}
}

func TestPromoteStripsSuffixAndReportsExact(t *testing.T) {
	checkVersionPlan(t, versionRepo(t, "v1.3.0-rc.2+build"), "1.3.0", "exact", "", "--promote")
	checkVersionError(t, versionRepo(t, "v1.3.0"), cli.ExitError, "--promote")
	checkVersionError(t, versionRepo(t, ""), cli.ExitError, "--promote")
}

func TestConflictingSelectorsExitTwo(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"major", "minor"}, {"minor", "--set-version=2.0.0"}, {"patch", "--prerelease=rc"}, {"major", "--promote"},
		{"--set-version", "2.0.0", "--prerelease=rc"}, {"--set-version=2.0.0", "--promote"}, {"--promote", "--prerelease=rc"},
		{"--promote", "--promote"}, {"--promote=true"}, {"--no-tag=true"}, {"patch=1"}, {"--set-version"}, {"--prerelease="}, {"--prerelease", "--promote"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) { checkVersionError(t, dir, cli.ExitUsage, args...) })
	}
}

func versionRepo(t *testing.T, tag string) string {
	t.Helper()
	dir := initRepo(t)
	writeConfig(t, dir, "version: 1\n")
	commitFile(t, dir, "base.txt", "base\n", "chore: initialize")
	if tag != "" {
		mustGit(t, dir, "tag", "--no-sign", "-a", tag, "-m", tag)
	}
	return dir
}

func checkVersionPlan(t *testing.T, dir, version, increment, channel string, args ...string) {
	t.Helper()
	code, out, errOut := runCLI(t, dir, append([]string{"--dry-run", "--json"}, args...)...)
	var plan release.Metadata
	if code != cli.ExitOK || json.Unmarshal([]byte(out), &plan) != nil {
		t.Fatalf("%v = %d, %q (%s); want a JSON plan", args, code, out, errOut)
	}
	if plan.Version != version || plan.Tag != "v"+version || plan.Increment != increment || plan.Commit != nil ||
		plan.Prerelease != (channel != "") || channel == "" && plan.Channel != nil || channel != "" && (plan.Channel == nil || *plan.Channel != channel) {
		t.Fatalf("%v = %s; want version %s, increment %s, channel %q, and null commit", args, out, version, increment, channel)
	}
}

func checkVersionError(t *testing.T, dir string, want int, args ...string) {
	t.Helper()
	code, out, errOut := runCLI(t, dir, append([]string{"--dry-run", "--json"}, args...)...)
	if code != want || out != "" || errOut == "" {
		t.Fatalf("%v = %d, %q (%s); want exit %d and stderr only", args, code, out, errOut, want)
	}
}

func TestCLIContractAndDoctor(t *testing.T) {
	t.Run("unknown and invalid product arguments", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		for _, args := range [][]string{
			{"unknown"},
			{"current", "extra"},
			{"next", "extra"},
			{"current", "--unknown-product-flag"},
		} {
			if code, _, _ := runCLI(t, dir, args...); code != cli.ExitUsage {
				t.Fatalf("%v = %d, want %d", args, code, cli.ExitUsage)
			}
		}
	})

	t.Run("read commands outside a repository", func(t *testing.T) {
		dir := t.TempDir()
		writeConfig(t, dir, "version: 1\n")
		if code, _, _ := runCLI(t, dir, "next"); code != cli.ExitError {
			t.Fatalf("next outside repository = %d, want %d", code, cli.ExitError)
		}
		if code, _, _ := runCLI(t, dir, "current"); code != cli.ExitError {
			t.Fatalf("current outside repository = %d, want %d", code, cli.ExitError)
		}
	})

	t.Run("help and root release command", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")

		code, out, _ := runCLI(t, dir, "--help")
		if code != cli.ExitOK || !strings.Contains(out, "Usage: outrelease") {
			t.Fatalf("outrelease --help = %d, %q", code, out)
		}

		if code, _, _ := runCLI(t, dir, "release", "extra"); code != cli.ExitUsage {
			t.Fatalf("release with extra arguments = %d, want %d", code, cli.ExitUsage)
		}
		if code, _, _ := runCLI(t, dir, "release"); code != cli.ExitError {
			t.Fatalf("mutating release = %d, want %d", code, cli.ExitError)
		}

		out, _, err := runApp(t, cli.Invocation{CWD: dir, DryRun: true, Args: []string{"release"}})
		if err != nil {
			t.Fatalf("release --dry-run = %v, want nil", err)
		}
		if out != "version: 0.1.0-rc.0\ntag: v0.1.0-rc.0\nprevious: -\nincrement: initial\nchannel: rc\nchangelog: CHANGELOG.md\n" {
			t.Fatalf("release --dry-run = %q", out)
		}
	})

	t.Run("no tag initial plan and inference", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		commitFile(t, dir, "one.txt", "one\n", "feat: one")

		const wantCurrent = `{"schema_version":1,"version":"0.1.0-rc.0","tag":"","previous_version":null,"increment":"none","channel":"rc","prerelease":true,"commit":null,"changelog":"CHANGELOG.md"}` + "\n"
		code, out, errOut := runCLI(t, dir, "current", "--json")
		if code != cli.ExitOK || out != wantCurrent {
			t.Fatalf("current without a tag = %d, %q (%s); want 0, %q", code, out, errOut, wantCurrent)
		}

		const wantNext = `{"schema_version":1,"version":"0.1.0-rc.0","tag":"v0.1.0-rc.0","previous_version":null,"increment":"initial","channel":"rc","prerelease":true,"commit":null,"changelog":"CHANGELOG.md"}` + "\n"
		code, out, errOut = runCLI(t, dir, "next", "--json")
		if code != cli.ExitOK || out != wantNext {
			t.Fatalf("next without a tag = %d, %q (%s); want 0, %q", code, out, errOut, wantNext)
		}

		noChanges := initRepo(t)
		writeConfig(t, noChanges, "version: 1\n")
		commitFile(t, noChanges, "one.txt", "one\n", "chore: one")
		if code, _, _ := runCLI(t, noChanges, "next", "--json"); code != cli.ExitError {
			t.Fatalf("initial next with no changes = %d, want %d", code, cli.ExitError)
		}

		writeConfig(t, noChanges, "version: 1\nversioning:\n  no-changes: ignore\n")
		code, out, errOut = runCLI(t, noChanges, "next", "--json")
		if code != cli.ExitOK || out != wantNext {
			t.Fatalf("initial next with no-changes ignore = %d, %q (%s); want 0, %q", code, out, errOut, wantNext)
		}
	})

	t.Run("invalid configuration", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 2\n")
		if code, _, _ := runCLI(t, dir, "next", "--json"); code != cli.ExitUsage {
			t.Fatalf("next with invalid configuration = %d, want %d", code, cli.ExitUsage)
		}
	})

	t.Run("malformed HEAD", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("not a ref\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		if code, _, _ := runCLI(t, dir, "next"); code != cli.ExitError {
			t.Fatalf("next with malformed HEAD = %d, want %d", code, cli.ExitError)
		}
	})

	t.Run("config validate resolves inside and outside a repository", func(t *testing.T) {
		outside := t.TempDir()
		writeConfig(t, outside, "version: 1\n")
		if code, _, _ := runCLI(t, outside, "config", "validate"); code != cli.ExitOK {
			t.Fatalf("config validate outside repository = %d, want %d", code, cli.ExitOK)
		}

		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		if code, _, _ := runCLI(t, dir, "config", "validate"); code != cli.ExitOK {
			t.Fatalf("config validate inside repository = %d, want %d", code, cli.ExitOK)
		}
	})

	t.Run("doctor pass and fail", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		code, out, errOut := runCLI(t, dir, "doctor", "--json")
		if code != cli.ExitOK {
			t.Fatalf("doctor = %d, want %d (%s)", code, cli.ExitOK, errOut)
		}
		if !strings.Contains(out, `"schema_version":1`) || !strings.Contains(out, `"status":"pass"`) {
			t.Fatalf("doctor JSON = %q", out)
		}

		writeConfig(t, dir, "version: 2\n")
		if code, _, _ := runCLI(t, dir, "doctor"); code != cli.ExitError {
			t.Fatalf("doctor with invalid configuration = %d, want %d", code, cli.ExitError)
		}

		outside := t.TempDir()
		if code, _, _ := runCLI(t, outside, "doctor"); code != cli.ExitError {
			t.Fatalf("doctor outside repository = %d, want %d", code, cli.ExitError)
		}
	})
}

func TestOutputAndPlanErrorPaths(t *testing.T) {
	t.Run("writer failures", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		commitFile(t, dir, "one.txt", "one\n", "chore: one")
		mustGit(t, dir, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
		commitFile(t, dir, "two.txt", "two\n", "feat: two")

		app := New("1.2.3")
		for name, inv := range map[string]cli.Invocation{
			"dry run summary": {CWD: dir, DryRun: true},
			"dry run json":    {CWD: dir, DryRun: true, JSON: true},
			"next version":    {CWD: dir, Args: []string{"next"}},
			"next json":       {CWD: dir, JSON: true, Args: []string{"next"}},
			"current version": {CWD: dir, Args: []string{"current"}},
			"current json":    {CWD: dir, JSON: true, Args: []string{"current"}},
		} {
			t.Run(name, func(t *testing.T) {
				inv.Streams = cli.Streams{Out: failingWriter{}, Err: io.Discard}
				if err := app.Run(context.Background(), inv); err == nil {
					t.Fatal("Run() returned nil error for a failing writer")
				}
			})
		}
	})

	t.Run("quiet output", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		commitFile(t, dir, "one.txt", "one\n", "chore: one")
		mustGit(t, dir, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
		commitFile(t, dir, "two.txt", "two\n", "feat: two")

		app := New("1.2.3")
		for _, inv := range []cli.Invocation{
			{CWD: dir, Quiet: true, DryRun: true},
			{CWD: dir, Quiet: true, Args: []string{"next"}},
			{CWD: dir, Quiet: true, Args: []string{"current"}},
		} {
			if err := app.Run(context.Background(), inv); err != nil {
				t.Fatalf("quiet Run() error = %v", err)
			}
		}
	})

	t.Run("history lookups fail", func(t *testing.T) {
		repo := gitx.Repository{Root: filepath.Join(t.TempDir(), "missing")}
		cfg := defaultTestConfig()
		ctx := context.Background()

		if _, err := nextMetadata(ctx, repo, cfg, "HEAD", release.SelectOptions{}); err == nil {
			t.Fatal("nextMetadata() with unavailable history returned nil error")
		}
		if _, err := currentMetadata(ctx, repo, cfg, "HEAD"); err == nil {
			t.Fatal("currentMetadata() with unavailable history returned nil error")
		}

	})

	t.Run("invalid initial version", func(t *testing.T) {
		cfg := defaultTestConfig()
		cfg.InitialVersion = "not-semver"
		if _, err := initialMetadata(cfg); err == nil {
			t.Fatal("initialMetadata() accepted an invalid initial version")
		}
		if _, err := initialCurrent(cfg); err == nil {
			t.Fatal("initialCurrent() accepted an invalid initial version")
		}
	})

	t.Run("invalid configured increment", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		commitFile(t, dir, "one.txt", "one\n", "chore: one")
		mustGit(t, dir, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
		commitFile(t, dir, "two.txt", "two\n", "feat: two")

		repo, err := gitx.Discover(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		cfg := defaultTestConfig()
		cfg.Versioning.Increments = map[string]string{"feat": "huge"}
		if _, err := nextMetadata(t.Context(), repo, cfg, "HEAD", release.SelectOptions{}); err == nil {
			t.Fatal("nextMetadata() accepted an invalid configured increment")
		}
	})

	t.Run("invalid increment during initial inference", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		commitFile(t, dir, "one.txt", "one\n", "feat: one")

		repo, err := gitx.Discover(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		cfg := defaultTestConfig()
		cfg.Versioning.Increments = map[string]string{"feat": "huge"}
		head, err := history.Head(context.Background(), repo)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := nextMetadata(context.Background(), repo, cfg, head, release.SelectOptions{}); err == nil {
			t.Fatal("nextMetadata() accepted an invalid configured increment")
		}
	})
}

func TestReleaseCIWorkflowUsesStableMajorWorkflowAliasAndExactCoreModulePin(t *testing.T) {
	root := repositoryRoot(t)

	workflowPath := filepath.Join(root, ".github", "workflows", "ci.yml")
	workflow, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(workflow)

	const reusable = "outelier/core/.github/workflows/reusable-go-ci.yml@v0"
	if !strings.Contains(text, "uses: "+reusable) {
		t.Fatalf("ci.yml does not use the stable major workflow alias @v0:\n%s", text)
	}
	for _, invalid := range []string{
		"reusable-go-ci.yml@main",
		"reusable-go-ci.yml@master",
		"reusable-go-ci.yml@latest",
		"reusable-go-ci.yml@v0.1.0",
		"reusable-go-ci.yml@" + strings.Repeat("a", 40),
	} {
		if strings.Contains(text, invalid) {
			t.Fatalf("ci.yml pins the reusable workflow to %q", invalid)
		}
	}
	if !strings.Contains(text, "core-ref: v0.1.0") {
		t.Fatalf("ci.yml does not pin core-ref to v0.1.0:\n%s", text)
	}
	if !strings.Contains(text, `go-version: "1.27.4"`) {
		t.Fatalf("ci.yml does not pin Go 1.27.4:\n%s", text)
	}
	if _, err := os.Stat(filepath.Join(root, ".github", "workflows", "publish.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outrelease must not own the documentation publish workflow: %v", err)
	}

	module, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(module), "require github.com/outelier/core v0.1.0") {
		t.Fatalf("go.mod does not pin github.com/outelier/core v0.1.0:\n%s", module)
	}
	if strings.Contains(string(module), "replace ") {
		t.Fatalf("go.mod contains a replace directive:\n%s", module)
	}
	if _, err := os.Stat(filepath.Join(root, "go.work")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outrelease must not have a go.work file: %v", err)
	}
}

func defaultTestConfig() config.Config {
	return config.Config{
		Version:        1,
		InitialVersion: "0.1.0-rc.0",
		TagPrefix:      "v",
		Remote:         "origin",
		Push:           true,
		Versioning: config.Versioning{
			Strategy:       "conventional-commits",
			Increments:     map[string]string{"feat": "minor", "fix": "patch", "perf": "patch"},
			BreakingChange: "major",
			NoChanges:      "error",
		},
		Changelog: config.Changelog{Path: "CHANGELOG.md"},
	}
}

func TestFailureSeams(t *testing.T) {
	t.Run("current latest tag failure", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		commitFile(t, dir, "one.txt", "one\n", "chore: one")
		stub(t, &latestTag, func(context.Context, gitx.Repository, string, string) (history.Tag, bool, error) {
			return history.Tag{}, false, errors.New("tag lookup failed")
		})
		if _, _, err := runApp(t, cli.Invocation{CWD: dir, Args: []string{"current"}}); err == nil {
			t.Fatal("current returned nil error for a failed tag lookup")
		}
	})

	t.Run("dry run outside a repository", func(t *testing.T) {
		dir := t.TempDir()
		writeConfig(t, dir, "version: 1\n")
		if _, _, err := runApp(t, cli.Invocation{CWD: dir, DryRun: true}); err == nil {
			t.Fatal("dry run returned nil error outside a repository")
		}
	})

	t.Run("HEAD failure", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		stub(t, &readHead, func(context.Context, gitx.Repository) (string, error) {
			return "", errors.New("HEAD lookup failed")
		})
		if _, _, err := runApp(t, cli.Invocation{CWD: dir, Args: []string{"next"}}); err == nil {
			t.Fatal("next returned nil error for a failed HEAD lookup")
		}
	})

	t.Run("initial range failure", func(t *testing.T) {
		dir := initRepo(t)
		writeConfig(t, dir, "version: 1\n")
		commitFile(t, dir, "one.txt", "one\n", "feat: one")
		stub(t, &commitRange, func(context.Context, gitx.Repository, string, string) ([]history.Commit, error) {
			return nil, errors.New("range failed")
		})
		if _, _, err := runApp(t, cli.Invocation{CWD: dir, Args: []string{"next"}}); err == nil {
			t.Fatal("next returned nil error for a failed initial range")
		}
	})

	t.Run("tagged range failure does not block explicit selection", func(t *testing.T) {
		dir := versionRepo(t, "v1.0.0")
		commit := strings.TrimSpace(mustGit(t, dir, "rev-parse", "HEAD"))
		stub(t, &commitRange, func(_ context.Context, _ gitx.Repository, from, to string) ([]history.Commit, error) {
			if from != commit || to != commit {
				t.Fatalf("range = %s..%s, want the peeled commit %s", from, to, commit)
			}
			return nil, errors.New("range failed")
		})
		if _, _, err := runApp(t, cli.Invocation{CWD: dir, Args: []string{"next"}}); err == nil {
			t.Fatal("next returned nil error for a failed tagged range")
		}
		checkVersionPlan(t, dir, "1.1.0", "minor", "", "minor")
	})
}

func stub[T any](t *testing.T, target *T, value T) {
	t.Helper()
	previous := *target
	*target = value
	t.Cleanup(func() { *target = previous })
}

func runCLI(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	full := append([]string{"--cwd", dir}, args...)
	code := cli.Run(context.Background(), full, cli.Streams{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errOut,
	}, New("1.2.3"))
	return code, out.String(), errOut.String()
}

func runApp(t *testing.T, inv cli.Invocation) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	inv.Streams = cli.Streams{In: strings.NewReader(""), Out: &out, Err: &errOut}
	err := New("1.2.3").Run(context.Background(), inv)
	return out.String(), errOut.String(), err
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	mustGit(t, dir, "init", "-b", "main")
	mustGit(t, dir, "config", "user.name", "Outrelease Test")
	mustGit(t, dir, "config", "user.email", "outrelease@example.invalid")
	mustGit(t, dir, "config", "core.autocrlf", "false")
	return dir
}

func writeConfig(t *testing.T, dir, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "outrelease.yaml"), []byte(contents), 0o640); err != nil {
		t.Fatal(err)
	}
}

func commitFile(t *testing.T, dir, name, contents, message string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o640); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", "--", name)
	mustGit(t, dir, "commit", "--quiet", "-m", message)
	return strings.TrimSpace(mustGit(t, dir, "rev-parse", "HEAD"))
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	argv := append([]string{"-C", dir}, args...)
	cmd := exec.Command("git", argv...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test source file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }
