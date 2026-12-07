package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const specConfig = `version: 1

initial-version: 0.1.0-rc.0
tag-prefix: v
remote: origin
push: true

versioning:
  strategy: conventional-commits
  increments:
    feat: minor
    fix: patch
    perf: patch
  breaking-change: major
  no-changes: error

changelog:
  path: CHANGELOG.md
  sections:
    feat: Features
    fix: Bug Fixes
    perf: Performance
    refactor: Refactoring

commit:
  message: "chore(release): {tag}"

lifecycle:
  preflight:
    - [just, check]
  before-changelog:
    - [just, release-check]
  after-tag:
    - [just, release-verify]
`

func defaultConfig(lifecycle Lifecycle) Config {
	return Config{
		Version:        1,
		InitialVersion: "0.1.0-rc.0",
		TagPrefix:      "v",
		Remote:         "origin",
		Push:           true,
		Versioning: Versioning{
			Strategy: "conventional-commits",
			Increments: map[string]string{
				"feat": "minor",
				"fix":  "patch",
				"perf": "patch",
			},
			BreakingChange: "major",
			NoChanges:      "error",
		},
		Changelog: Changelog{
			Path: "CHANGELOG.md",
			Sections: map[string]string{
				"feat":     "Features",
				"fix":      "Bug Fixes",
				"perf":     "Performance",
				"refactor": "Refactoring",
			},
		},
		Commit:    Commit{Message: "chore(release): {tag}"},
		Lifecycle: lifecycle,
	}
}

func lifecycleFromSpec() Lifecycle {
	return Lifecycle{
		Preflight:       [][]string{{"just", "check"}},
		BeforeChangelog: [][]string{{"just", "release-check"}},
		AfterTag:        [][]string{{"just", "release-verify"}},
	}
}

func TestConfigExactSpecDefaults(t *testing.T) {
	got, err := Decode([]byte(specConfig), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if want := defaultConfig(lifecycleFromSpec()); !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded spec = %#v, want %#v", got, want)
	}

	got, err = Decode([]byte("version: 1\n"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if want := defaultConfig(Lifecycle{}); !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded defaults = %#v, want %#v", got, want)
	}
}

func TestConfigFallbackAndPushFalseParses(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "out.yaml", `outrelease:
  version: 1
  initial-version: 2.0.0
  push: false
  versioning:
    increments:
      docs: patch
  changelog:
    sections:
      docs: Documentation
`)
	got, err := Load(dir, "")
	if err != nil {
		t.Fatal(err)
	}

	want := defaultConfig(Lifecycle{})
	want.InitialVersion = "2.0.0"
	want.Push = false
	want.Versioning.Increments = map[string]string{"docs": "patch"}
	want.Changelog.Sections = map[string]string{"docs": "Documentation"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback config = %#v, want %#v", got, want)
	}

	if unset, err := Decode([]byte("version: 1\n"), t.TempDir()); err != nil || !unset.Push {
		t.Fatalf("unset push default = %#v, err = %v", unset.Push, err)
	}
	if explicit, err := Decode([]byte("version: 1\npush: false\n"), t.TempDir()); err != nil || explicit.Push {
		t.Fatalf("explicit false push = %#v, err = %v", explicit.Push, err)
	}

	writeFile(t, dir, "outrelease.yaml", "version: [bad\n")
	if _, err := Load(dir, ""); err == nil {
		t.Fatal("malformed dedicated config unexpectedly fell back to out.yaml")
	}
}

func TestStarterIsCommentedSpecVariant(t *testing.T) {
	starter := Starter()
	if len(starter) == 0 || !bytes.Contains(starter, []byte("#")) {
		t.Fatal("starter is not a commented configuration")
	}
	got, err := Decode(starter, t.TempDir())
	if err != nil {
		t.Fatalf("starter does not decode: %v", err)
	}
	if want := defaultConfig(Lifecycle{}); !reflect.DeepEqual(got, want) {
		t.Fatalf("starter = %#v, want %#v", got, want)
	}

	starter[0] = 'X'
	if bytes.Equal(starter, Starter()) {
		t.Fatal("Starter returned the embedded slice instead of a copy")
	}
}

func TestConfigRejectsUnknownDuplicateAndTypeMismatch(t *testing.T) {
	for _, source := range []string{
		"version: 1\nunknown: true\n",
		"version: 1\nversioning:\n  unknown: true\n",
		"version: 1\nversioning:\n  strategy: conventional-commits\n  strategy: conventional-commits\n",
		"version: 1\npush: \"false\"\n",
		"version: 1\nversioning: []\n",
		"version: 1\n---\nversion: 1\n",
	} {
		t.Run(source, func(t *testing.T) {
			if _, err := Decode([]byte(source), t.TempDir()); err == nil {
				t.Fatal("invalid configuration unexpectedly decoded")
			}
		})
	}
}

func TestConfigRejectsInvalidValues(t *testing.T) {
	for name, source := range map[string]string{
		"version":                 "version: 2\n",
		"missing version":         "initial-version: 1.0.0\n",
		"semver prefix":           "version: 1\ninitial-version: v1.0.0\n",
		"semver incomplete":       "version: 1\ninitial-version: 1.0\n",
		"prefix space":            "version: 1\ntag-prefix: \"v 1\"\n",
		"prefix parent":           "version: 1\ntag-prefix: \"v..1\"\n",
		"prefix leading dash":     "version: 1\ntag-prefix: \"-v\"\n",
		"prefix parent component": "version: 1\ntag-prefix: \"v/.hidden/\"\n",
		"remote empty":            "version: 1\nremote: \"\"\n",
		"remote blank":            "version: 1\nremote: \"   \"\n",
		"strategy unknown":        "version: 1\nversioning:\n  strategy: git\n",
		"increment value":         "version: 1\nversioning:\n  increments:\n    feat: huge\n",
		"increment empty key":     "version: 1\nversioning:\n  increments:\n    \"\": patch\n",
		"breaking value":          "version: 1\nversioning:\n  breaking-change: none\n",
		"no-changes value":        "version: 1\nversioning:\n  no-changes: skip\n",
		"changelog empty":         "version: 1\nchangelog:\n  path: \"\"\n",
		"section empty key":       "version: 1\nchangelog:\n  sections:\n    \"\": Features\n",
		"section empty value":     "version: 1\nchangelog:\n  sections:\n    feat: \"\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode([]byte(source), t.TempDir()); err == nil {
				t.Fatalf("%s unexpectedly decoded", name)
			}
		})
	}
}

func TestConfigAcceptsEmptyTagPrefixAndIgnoreNoChanges(t *testing.T) {
	got, err := Decode([]byte("version: 1\ntag-prefix: \"\"\nversioning:\n  no-changes: ignore\n"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got.TagPrefix != "" || got.Versioning.NoChanges != "ignore" {
		t.Fatalf("config = %#v", got)
	}
}

func TestConfigRejectsUnsafeChangelogPaths(t *testing.T) {
	dir := t.TempDir()
	for name, path := range map[string]string{
		"absolute":      "/CHANGELOG.md",
		"parent":        "../CHANGELOG.md",
		"nested parent": "docs/../../CHANGELOG.md",
		"windows drive": "C:/CHANGELOG.md",
		"windows slash": `docs\CHANGELOG.md`,
		"current":       ".",
		"nul":           "CHANGELOG\x00.md",
	} {
		t.Run(name, func(t *testing.T) {
			source := "version: 1\nchangelog:\n  path: " + yamlString(path) + "\n"
			if _, err := Decode([]byte(source), dir); err == nil {
				t.Fatalf("path %q unexpectedly decoded", path)
			}
		})
	}
}

func TestConfigRejectsEscapingSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "CHANGELOG.md"), []byte("outside\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "docs")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	if _, err := Decode([]byte("version: 1\nchangelog:\n  path: docs/CHANGELOG.md\n"), root); err == nil {
		t.Fatal("escaping symlink unexpectedly decoded")
	}
}

func TestValidateRefNameBounds(t *testing.T) {
	for _, name := range []string{"", "@", "/v1.0.0", "v1.0.0/", "v1//0", "v1.", "v1..0", "v1@{0", "v1\x00", ".v1", "v1.lock/x"} {
		if err := validateRefName(name); err == nil {
			t.Fatalf("validateRefName(%q) unexpectedly succeeded", name)
		}
	}
	for _, name := range []string{"0.0.0", "v1.0.0", "release/v1.0.0", "v1.0.0-rc.0"} {
		if err := validateRefName(name); err != nil {
			t.Fatalf("validateRefName(%q) = %v", name, err)
		}
	}
	if err := validateTagPrefix(""); err != nil {
		t.Fatalf("empty prefix = %v", err)
	}
	if err := validateTagPrefix("release/"); err != nil {
		t.Fatalf("slash prefix = %v", err)
	}
}

func TestValidateChangelogPathWorkDirBounds(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), []byte("# Changes\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := validateChangelogPath("CHANGELOG.md", ""); err != nil {
		t.Fatalf("empty workDir = %v", err)
	}
	if err := validateChangelogPath("CHANGELOG.md", dir); err != nil {
		t.Fatalf("existing path = %v", err)
	}
	if err := validateChangelogPath("docs/CHANGELOG.md", dir); err != nil {
		t.Fatalf("missing nested path = %v", err)
	}
	if err := validateChangelogPath("CHANGELOG.md", filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing workDir unexpectedly accepted")
	}
}

func TestValidateChangelogPathRejectsUnstatableTarget(t *testing.T) {
	// A component one byte past the 255-byte name limit fails the root stat
	// with a non-ErrNotExist error on both Unix and Windows, covering the
	// stat-failure branch where symlink fixtures may be skipped.
	tooLong := strings.Repeat("a", 256)
	if err := validateChangelogPath(tooLong, t.TempDir()); err == nil {
		t.Fatal("unstatable changelog path unexpectedly accepted")
	}
}

func TestIsWindowsAbsBounds(t *testing.T) {
	for _, test := range []struct {
		path string
		want bool
	}{
		{"C:/CHANGELOG.md", true},
		{"c:/CHANGELOG.md", true},
		{"1:/CHANGELOG.md", false},
		{"CHANGELOG.md", false},
	} {
		if got := isWindowsAbs(test.path); got != test.want {
			t.Errorf("isWindowsAbs(%q) = %v, want %v", test.path, got, test.want)
		}
	}
}

func TestLoadAtSeparatesDiscoveryFromValidationRoot(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "nested")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "outrelease.yaml", "version: 1\nchangelog:\n  path: docs/CHANGELOG.md\n")
	writeFile(t, sub, "outrelease.yaml", "version: 1\nchangelog:\n  path: SUB.md\n")

	got, err := LoadAt(sub, "", root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Changelog.Path != "SUB.md" {
		t.Fatalf("LoadAt discovery path = %q, want %q", got.Changelog.Path, "SUB.md")
	}

	got, err = LoadAt(sub, "../outrelease.yaml", root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Changelog.Path != "docs/CHANGELOG.md" {
		t.Fatalf("LoadAt explicit path = %q, want %q", got.Changelog.Path, "docs/CHANGELOG.md")
	}
}

func TestLoadReadsSelectedFileOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "outrelease.yaml")
	writeFile(t, dir, "outrelease.yaml", specConfig)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	got, err := Load(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("Load changed the selected configuration file")
	}
	if want := lifecycleFromSpec(); !reflect.DeepEqual(got.Lifecycle, want) {
		t.Fatalf("lifecycle = %#v, want %#v", got.Lifecycle, want)
	}
}

func writeFile(t *testing.T, dir, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o640); err != nil {
		t.Fatal(err)
	}
}

func yamlString(value string) string {
	replacer := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\x00", "\\0")
	return "\"" + replacer.Replace(value) + "\""
}
