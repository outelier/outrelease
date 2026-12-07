// Package app implements the Outrelease product commands on top of Core's
// shared CLI, configuration, and Git primitives.
package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/outelier/core/cli"
	"github.com/outelier/core/gitx"

	"github.com/outelier/outrelease/internal/config"
	"github.com/outelier/outrelease/internal/history"
	"github.com/outelier/outrelease/internal/release"
	"github.com/outelier/outrelease/internal/semver"
)

// Test seams for deterministic failure paths in read-only Git and history
// lookups. Production uses the Core and history implementations directly.
var (
	discoverRepository = gitx.Discover
	loadConfiguration  = config.LoadAt
	readHead           = history.Head
	latestTag          = history.LatestTag
	commitRange        = history.Range
)

// App is the Outrelease product app. Core owns the common flags, init,
// config validate, and doctor dispatch; App owns only product commands.
type App struct {
	version string
}

// New returns the Outrelease CLI app for the given build version.
func New(version string) cli.App {
	return &App{version: version}
}

func (a *App) Name() string { return "outrelease" }

func (a *App) Version() string { return a.version }

func (a *App) ConfigStem() string { return "outrelease" }

func (a *App) StarterConfig() []byte { return config.Starter() }

// ValidateConfig decodes the already-resolved configuration section once.
func (a *App) ValidateConfig(section []byte, workDir string) error {
	root := workDir
	if repository, err := discoverRepository(context.Background(), workDir); err == nil {
		root = repository.Root
	}
	_, err := config.Decode(section, root)
	return err
}

// Doctor reports read-only repository and configuration health.
func (a *App) Doctor(ctx context.Context, inv cli.Invocation) (cli.Report, error) {
	report := cli.Report{Checks: make([]cli.Check, 0, 2)}
	repository, err := discoverRepository(ctx, inv.CWD)
	if err != nil {
		report.Checks = append(report.Checks,
			cli.Check{Name: "git", Status: "fail", Detail: "repository unavailable"},
			cli.Check{Name: "config", Status: "fail", Detail: "repository unavailable"},
		)
		return report, nil
	}
	report.Checks = append(report.Checks, cli.Check{Name: "git", Status: "pass"})

	if _, err := loadConfiguration(inv.CWD, inv.ConfigPath, repository.Root); err != nil {
		report.Checks = append(report.Checks, cli.Check{Name: "config", Status: "fail", Detail: "configuration unavailable"})
	} else {
		report.Checks = append(report.Checks, cli.Check{Name: "config", Status: "pass"})
	}
	return report, nil
}

// Run validates and dispatches product commands. It never commits, tags,
// pushes, writes release state, or runs configured lifecycle commands.
func (a *App) Run(ctx context.Context, inv cli.Invocation) error {
	if len(inv.Args) != 0 {
		switch inv.Args[0] {
		case "current":
			if len(inv.Args) != 1 {
				return usage("invalid current arguments")
			}
			return a.current(ctx, inv)
		case "next":
			if len(inv.Args) != 1 {
				return usage("invalid next arguments")
			}
			return a.next(ctx, inv)
		case "release":
			inv.Args = inv.Args[1:]
		}
	}
	opts, err := parseSelectors(inv.Args)
	if err != nil {
		return err
	}
	if !inv.DryRun {
		return errors.New("release execution is not implemented")
	}
	return a.dryRun(ctx, inv, opts)
}

func parseSelectors(args []string) (release.SelectOptions, error) {
	var opts release.SelectOptions
	selectors := 0
	for len(args) != 0 {
		flag, value, assigned := strings.Cut(args[0], "=")
		args = args[1:]
		switch flag {
		case "--set-version", "--prerelease":
			if !assigned {
				if len(args) == 0 || strings.HasPrefix(args[0], "--") {
					return opts, usage(flag + " requires a value")
				}
				value, args = args[0], args[1:]
			}
			if value == "" {
				return opts, usage(flag + " requires a value")
			}
			if flag == "--set-version" {
				if strings.HasPrefix(value, "v") {
					return opts, usage("--set-version requires bare SemVer without a v prefix")
				}
				opts.SetVersion = value
			} else {
				if !semver.ValidChannel(value) {
					return opts, usage("--prerelease requires a single SemVer identifier")
				}
				opts.Prerelease = value
			}
		case "major", "minor", "patch", "--promote", "--no-tag":
			if assigned {
				return opts, usage(flag + " does not accept a value")
			}
			if flag == "--no-tag" {
				// A dry run makes no tags regardless of the partial flag.
				continue
			}
			if flag == "--promote" {
				opts.Promote = true
			} else {
				opts.Increment = flag
			}
		default:
			return opts, usage(fmt.Sprintf("unknown release argument %q", flag))
		}
		selectors++
		if selectors > 1 {
			return opts, usage("release version selectors are mutually exclusive")
		}
	}
	return opts, nil
}

func (a *App) current(ctx context.Context, inv cli.Invocation) error {
	repository, cfg, head, err := load(ctx, inv)
	if err != nil {
		return err
	}
	metadata, err := currentMetadata(ctx, repository, cfg, head)
	if err != nil {
		return err
	}
	if inv.JSON {
		return release.RenderMetadata(inv.Streams.Out, metadata)
	}
	return writeVersion(inv, metadata)
}

func (a *App) next(ctx context.Context, inv cli.Invocation) error {
	repository, cfg, head, err := load(ctx, inv)
	if err != nil {
		return err
	}
	metadata, err := nextMetadata(ctx, repository, cfg, head, release.SelectOptions{})
	if err != nil {
		return err
	}
	if inv.JSON {
		return release.RenderPlanMetadata(inv.Streams.Out, metadata)
	}
	return writeVersion(inv, metadata)
}

func (a *App) dryRun(ctx context.Context, inv cli.Invocation, opts release.SelectOptions) error {
	repository, cfg, head, err := load(ctx, inv)
	if err != nil {
		return err
	}
	metadata, err := nextMetadata(ctx, repository, cfg, head, opts)
	if err != nil {
		return err
	}
	if inv.JSON {
		return release.RenderPlanMetadata(inv.Streams.Out, metadata)
	}
	return writePlan(inv, metadata)
}

func load(ctx context.Context, inv cli.Invocation) (gitx.Repository, config.Config, string, error) {
	repository, err := discoverRepository(ctx, inv.CWD)
	if err != nil {
		return gitx.Repository{}, config.Config{}, "", err
	}
	cfg, err := config.LoadAt(inv.CWD, inv.ConfigPath, repository.Root)
	if err != nil {
		return gitx.Repository{}, config.Config{}, "", usage("configuration error")
	}
	head, err := readHead(ctx, repository)
	if err != nil {
		return gitx.Repository{}, config.Config{}, "", err
	}
	return repository, cfg, head, nil
}

func currentMetadata(ctx context.Context, repository gitx.Repository, cfg config.Config, head string) (release.Metadata, error) {
	if head == "" {
		return initialCurrent(cfg)
	}
	tag, found, err := latestTag(ctx, repository, head, cfg.TagPrefix)
	if err != nil {
		return release.Metadata{}, err
	}
	if !found {
		return initialCurrent(cfg)
	}
	commit := tag.Commit
	return release.Metadata{
		SchemaVersion: 1,
		Version:       tag.Version.String(),
		Tag:           tag.Name,
		Increment:     "none",
		Channel:       release.ChannelOf(tag.Version),
		Prerelease:    len(tag.Version.Pre) != 0,
		Commit:        &commit,
		Changelog:     cfg.Changelog.Path,
	}, nil
}

func nextMetadata(ctx context.Context, repository gitx.Repository, cfg config.Config, head string, opts release.SelectOptions) (release.Metadata, error) {
	if head == "" && opts == (release.SelectOptions{}) {
		return initialMetadata(cfg)
	}
	tag, found, err := latestTag(ctx, repository, head, cfg.TagPrefix)
	if err != nil {
		return release.Metadata{}, err
	}
	var previous *semver.Version
	var previousVersion *string
	if found {
		previous = &tag.Version
		text := tag.Version.String()
		previousVersion = &text
	}
	var commits []history.Commit
	if head != "" && opts.Increment == "" && opts.SetVersion == "" && !opts.Promote {
		commits, err = commitRange(ctx, repository, tag.Commit, head)
		if err != nil {
			return release.Metadata{}, err
		}
	}
	version, increment, channel, err := release.Select(cfg, opts, previous, commits)
	if err != nil {
		return release.Metadata{}, err
	}
	return planMetadata(cfg, version, previousVersion, increment, channel), nil
}

func planMetadata(cfg config.Config, version semver.Version, previous *string, increment string, channel *string) release.Metadata {
	text := version.String()
	return release.Metadata{
		SchemaVersion:   1,
		Version:         text,
		Tag:             cfg.TagPrefix + text,
		PreviousVersion: previous,
		Increment:       increment,
		Channel:         channel,
		Prerelease:      channel != nil,
		Changelog:       cfg.Changelog.Path,
	}
}

func initialMetadata(cfg config.Config) (release.Metadata, error) {
	version, err := initialVersion(cfg)
	if err != nil {
		return release.Metadata{}, err
	}
	return planMetadata(cfg, version, nil, "initial", release.ChannelOf(version)), nil
}

func initialCurrent(cfg config.Config) (release.Metadata, error) {
	version, err := initialVersion(cfg)
	if err != nil {
		return release.Metadata{}, err
	}
	return release.Metadata{
		SchemaVersion: 1,
		Version:       version.String(),
		Increment:     "none",
		Channel:       release.ChannelOf(version),
		Prerelease:    len(version.Pre) != 0,
		Changelog:     cfg.Changelog.Path,
	}, nil
}

func initialVersion(cfg config.Config) (semver.Version, error) {
	return semver.Parse(cfg.InitialVersion)
}

func writeVersion(inv cli.Invocation, metadata release.Metadata) error {
	if inv.Quiet {
		return nil
	}
	_, err := fmt.Fprintln(inv.Streams.Out, metadata.Version)
	return err
}

func writePlan(inv cli.Invocation, metadata release.Metadata) error {
	if inv.Quiet {
		return nil
	}
	previous := "-"
	if metadata.PreviousVersion != nil {
		previous = *metadata.PreviousVersion
	}
	channel := "-"
	if metadata.Channel != nil {
		channel = *metadata.Channel
	}
	_, err := fmt.Fprintf(inv.Streams.Out,
		"version: %s\ntag: %s\nprevious: %s\nincrement: %s\nchannel: %s\nchangelog: %s\n",
		metadata.Version, metadata.Tag, previous, metadata.Increment, channel, metadata.Changelog)
	return err
}

func usage(message string) error {
	return &cli.UsageError{Err: errors.New(message)}
}
