// Package config defines and validates the Outrelease configuration schema.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	coreconfig "github.com/outelier/core/config"

	"github.com/outelier/outrelease/internal/semver"
)

const (
	defaultInitialVersion = "0.1.0-rc.0"
	defaultTagPrefix      = "v"
	defaultRemote         = "origin"
	defaultStrategy       = "conventional-commits"
	defaultBreakingChange = "major"
	defaultNoChanges      = "error"
	defaultChangelogPath  = "CHANGELOG.md"
	defaultCommitMessage  = "chore(release): {tag}"
)

// Config is the R1.1 Outrelease configuration.
type Config struct {
	Version        int        `yaml:"version"`
	InitialVersion string     `yaml:"initial-version"`
	TagPrefix      string     `yaml:"tag-prefix"`
	Remote         string     `yaml:"remote"`
	Push           bool       `yaml:"push"`
	Versioning     Versioning `yaml:"versioning"`
	Changelog      Changelog  `yaml:"changelog"`
	Commit         Commit     `yaml:"commit"`
	Lifecycle      Lifecycle  `yaml:"lifecycle"`
}

// Versioning controls Conventional Commit inference.
type Versioning struct {
	Strategy       string            `yaml:"strategy"`
	Increments     map[string]string `yaml:"increments"`
	BreakingChange string            `yaml:"breaking-change"`
	NoChanges      string            `yaml:"no-changes"`
}

// Changelog names the changelog file and the heading for each commit type.
type Changelog struct {
	Path     string            `yaml:"path"`
	Sections map[string]string `yaml:"sections"`
}

// Commit holds the release commit message with whole-name placeholders.
type Commit struct {
	Message string `yaml:"message"`
}

// Lifecycle holds argv commands for each release boundary.
type Lifecycle struct {
	Preflight       [][]string `yaml:"preflight"`
	BeforeChangelog [][]string `yaml:"before-changelog"`
	AfterTag        [][]string `yaml:"after-tag"`
}

type wireConfig struct {
	Version        int            `yaml:"version"`
	InitialVersion *string        `yaml:"initial-version"`
	TagPrefix      *string        `yaml:"tag-prefix"`
	Remote         *string        `yaml:"remote"`
	Push           *bool          `yaml:"push"`
	Versioning     wireVersioning `yaml:"versioning"`
	Changelog      wireChangelog  `yaml:"changelog"`
	Commit         wireCommit     `yaml:"commit"`
	Lifecycle      Lifecycle      `yaml:"lifecycle"`
}

type wireVersioning struct {
	Strategy       *string           `yaml:"strategy"`
	Increments     map[string]string `yaml:"increments"`
	BreakingChange *string           `yaml:"breaking-change"`
	NoChanges      *string           `yaml:"no-changes"`
}

type wireChangelog struct {
	Path     *string           `yaml:"path"`
	Sections map[string]string `yaml:"sections"`
}

type wireCommit struct {
	Message *string `yaml:"message"`
}

//go:embed testdata/init-starter.yaml
var starter []byte

// Load discovers, reads once, and decodes the selected Outrelease section.
func Load(workDir, explicit string) (Config, error) {
	return LoadAt(workDir, explicit, workDir)
}

// LoadAt resolves the configuration from the invocation directory while
// validating repository-relative values against root.
func LoadAt(workDir, explicit, root string) (Config, error) {
	value, err := coreconfig.Load[wireConfig](coreconfig.Options{
		CWD:  workDir,
		Path: explicit,
		Tool: "outrelease",
	}, func(value wireConfig) error {
		return normalize(value).validate(root)
	})
	if err != nil {
		return Config{}, err
	}
	return normalize(value), nil
}

// Decode strictly decodes an already-resolved Outrelease section.
func Decode(section []byte, workDir string) (Config, error) {
	value, err := coreconfig.Decode[wireConfig](section, func(value wireConfig) error {
		return normalize(value).validate(workDir)
	})
	if err != nil {
		return Config{}, err
	}
	return normalize(value), nil
}

// Starter returns a copy of the commented configuration starter.
func Starter() []byte {
	return append([]byte(nil), starter...)
}

func normalize(value wireConfig) Config {
	config := Config{
		Version:        value.Version,
		InitialVersion: defaultInitialVersion,
		TagPrefix:      defaultTagPrefix,
		Remote:         defaultRemote,
		Push:           true,
		Versioning: Versioning{
			Strategy:       defaultStrategy,
			Increments:     defaultIncrements(),
			BreakingChange: defaultBreakingChange,
			NoChanges:      defaultNoChanges,
		},
		Changelog: Changelog{
			Path:     defaultChangelogPath,
			Sections: defaultSections(),
		},
		Commit:    Commit{Message: defaultCommitMessage},
		Lifecycle: value.Lifecycle,
	}

	if value.InitialVersion != nil {
		config.InitialVersion = *value.InitialVersion
	}
	if value.TagPrefix != nil {
		config.TagPrefix = *value.TagPrefix
	}
	if value.Remote != nil {
		config.Remote = *value.Remote
	}
	if value.Push != nil {
		config.Push = *value.Push
	}
	if value.Versioning.Strategy != nil {
		config.Versioning.Strategy = *value.Versioning.Strategy
	}
	if value.Versioning.Increments != nil {
		config.Versioning.Increments = cloneMap(value.Versioning.Increments)
	}
	if value.Versioning.BreakingChange != nil {
		config.Versioning.BreakingChange = *value.Versioning.BreakingChange
	}
	if value.Versioning.NoChanges != nil {
		config.Versioning.NoChanges = *value.Versioning.NoChanges
	}
	if value.Changelog.Path != nil {
		config.Changelog.Path = *value.Changelog.Path
	}
	if value.Changelog.Sections != nil {
		config.Changelog.Sections = cloneMap(value.Changelog.Sections)
	}
	if value.Commit.Message != nil {
		config.Commit.Message = *value.Commit.Message
	}

	return config
}

func (config Config) validate(workDir string) error {
	if config.Version != 1 {
		return errors.New("version must be 1")
	}
	if _, err := semver.Parse(config.InitialVersion); err != nil {
		return fmt.Errorf("initial-version: %w", err)
	}
	if err := validateTagPrefix(config.TagPrefix); err != nil {
		return err
	}
	if strings.TrimSpace(config.Remote) == "" {
		return errors.New("remote must not be empty")
	}
	if config.Versioning.Strategy != defaultStrategy {
		return fmt.Errorf("versioning.strategy: unsupported strategy %q", config.Versioning.Strategy)
	}
	for commitType, increment := range config.Versioning.Increments {
		if commitType == "" {
			return errors.New("versioning.increments: commit type must not be empty")
		}
		if !knownIncrement(increment) {
			return fmt.Errorf("versioning.increments.%s: unsupported increment %q", commitType, increment)
		}
	}
	if !knownIncrement(config.Versioning.BreakingChange) {
		return fmt.Errorf("versioning.breaking-change: unsupported increment %q", config.Versioning.BreakingChange)
	}
	if config.Versioning.NoChanges != "error" && config.Versioning.NoChanges != "ignore" {
		return fmt.Errorf("versioning.no-changes: unsupported value %q", config.Versioning.NoChanges)
	}
	if err := validateChangelogPath(config.Changelog.Path, workDir); err != nil {
		return err
	}
	for commitType, heading := range config.Changelog.Sections {
		if commitType == "" {
			return errors.New("changelog.sections: section key must not be empty")
		}
		if heading == "" {
			return fmt.Errorf("changelog.sections.%s: heading must not be empty", commitType)
		}
	}
	return nil
}

func defaultIncrements() map[string]string {
	return map[string]string{
		"feat": "minor",
		"fix":  "patch",
		"perf": "patch",
	}
}

func defaultSections() map[string]string {
	return map[string]string{
		"feat":     "Features",
		"fix":      "Bug Fixes",
		"perf":     "Performance",
		"refactor": "Refactoring",
	}
}

func cloneMap(source map[string]string) map[string]string {
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func knownIncrement(value string) bool {
	switch value {
	case "major", "minor", "patch":
		return true
	default:
		return false
	}
}

func validateTagPrefix(prefix string) error {
	if strings.HasPrefix(prefix, "-") {
		return errors.New("tag-prefix must not begin with a dash")
	}
	if err := validateRefName(prefix + "0.0.0"); err != nil {
		return fmt.Errorf("tag-prefix: %w", err)
	}
	return nil
}

// validateRefName applies the git-check-ref-format rules that constrain a tag.
func validateRefName(name string) error {
	if name == "" || name == "@" {
		return errors.New("must not be empty or @")
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "//") {
		return errors.New("must not begin or end with a slash or contain empty components")
	}
	if strings.HasSuffix(name, ".") {
		return errors.New("must not end with a dot")
	}
	if strings.Contains(name, "..") || strings.Contains(name, "@{") {
		return errors.New("must not contain .. or @{")
	}
	for _, char := range name {
		if char <= ' ' || char == 0x7f || strings.ContainsRune("~^:?*[\\", char) {
			return errors.New("contains a character that is not allowed in a Git reference")
		}
	}
	for _, component := range strings.Split(name, "/") {
		if strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return errors.New("contains a component that begins with a dot or ends with .lock")
		}
	}
	return nil
}

func validateChangelogPath(path, workDir string) error {
	if path == "" {
		return errors.New("changelog.path must not be empty")
	}
	if strings.ContainsRune(path, 0) {
		return errors.New("changelog.path must not contain NUL")
	}
	if strings.Contains(path, `\`) {
		return errors.New("changelog.path must use slash separators")
	}
	if filepath.IsAbs(path) || filepath.VolumeName(path) != "" || isWindowsAbs(path) {
		return errors.New("changelog.path must be relative")
	}
	clean := filepath.Clean(filepath.FromSlash(path))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return errors.New("changelog.path must not traverse parent directories")
	}
	if workDir == "" {
		return nil
	}

	root, err := os.OpenRoot(workDir)
	if err != nil {
		return fmt.Errorf("changelog.path: %w", err)
	}
	defer func() { _ = root.Close() }()
	if _, err := root.Stat(clean); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("changelog.path: %w", err)
	}
	return nil
}

func isWindowsAbs(path string) bool {
	if len(path) < 2 || path[1] != ':' {
		return false
	}
	char := path[0]
	return (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z')
}
