// Package app implements the Outrelease product commands on top of Core's
// shared CLI, configuration, and Git primitives.
package app

import (
	"context"
	"errors"
	"fmt"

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
	inferCommits       = history.Infer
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
	if len(inv.Args) == 0 {
		if !inv.DryRun {
			return errors.New("release execution is not implemented")
		}
		return a.dryRun(ctx, inv)
	}

	switch inv.Args[0] {
	case "release":
		if len(inv.Args) != 1 {
			return usage("invalid release arguments")
		}
		if !inv.DryRun {
			return errors.New("release execution is not implemented")
		}
		return a.dryRun(ctx, inv)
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
	default:
		return usage("unknown outrelease command")
	}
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
	metadata, err := nextMetadata(ctx, repository, cfg, head)
	if err != nil {
		return err
	}
	if inv.JSON {
		return release.RenderPlanMetadata(inv.Streams.Out, metadata)
	}
	return writeVersion(inv, metadata)
}

func (a *App) dryRun(ctx context.Context, inv cli.Invocation) error {
	repository, cfg, head, err := load(ctx, inv)
	if err != nil {
		return err
	}
	metadata, err := nextMetadata(ctx, repository, cfg, head)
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
		Channel:       channelOf(tag.Version),
		Prerelease:    len(tag.Version.Pre) != 0,
		Commit:        &commit,
		Changelog:     cfg.Changelog.Path,
	}, nil
}

func nextMetadata(ctx context.Context, repository gitx.Repository, cfg config.Config, head string) (release.Metadata, error) {
	if head == "" {
		return initialMetadata(cfg)
	}
	tag, found, err := latestTag(ctx, repository, head, cfg.TagPrefix)
	if err != nil {
		return release.Metadata{}, err
	}
	if !found {
		commits, err := commitRange(ctx, repository, "", head)
		if err != nil {
			return release.Metadata{}, err
		}
		if _, err := inferCommits(commits, cfg.Versioning.Increments, cfg.Versioning.BreakingChange); err != nil {
			if !errors.Is(err, history.ErrNoChanges) {
				return release.Metadata{}, err
			}
			if cfg.Versioning.NoChanges != "ignore" {
				return release.Metadata{}, err
			}
		}
		return initialMetadata(cfg)
	}
	return taggedMetadata(ctx, repository, cfg, tag)
}

func taggedMetadata(ctx context.Context, repository gitx.Repository, cfg config.Config, tag history.Tag) (release.Metadata, error) {
	commits, err := commitRange(ctx, repository, tag.Name, "HEAD")
	if err != nil {
		return release.Metadata{}, err
	}
	increment, err := inferCommits(commits, cfg.Versioning.Increments, cfg.Versioning.BreakingChange)
	if err != nil {
		if errors.Is(err, history.ErrNoChanges) && cfg.Versioning.NoChanges == "ignore" {
			return noopMetadata(cfg, tag), nil
		}
		return release.Metadata{}, err
	}

	version, err := semver.Next(tag.Version, increment)
	if err != nil {
		return release.Metadata{}, err
	}
	previous := tag.Version.String()
	return release.Metadata{
		SchemaVersion:   1,
		Version:         version.String(),
		Tag:             cfg.TagPrefix + version.String(),
		PreviousVersion: &previous,
		Increment:       increment,
		Channel:         channelOf(version),
		Prerelease:      len(version.Pre) != 0,
		Changelog:       cfg.Changelog.Path,
	}, nil
}

func noopMetadata(cfg config.Config, tag history.Tag) release.Metadata {
	previous := tag.Version.String()
	return release.Metadata{
		SchemaVersion:   1,
		Version:         tag.Version.String(),
		Tag:             tag.Name,
		PreviousVersion: &previous,
		Increment:       "none",
		Channel:         channelOf(tag.Version),
		Prerelease:      len(tag.Version.Pre) != 0,
		Changelog:       cfg.Changelog.Path,
	}
}

func initialMetadata(cfg config.Config) (release.Metadata, error) {
	version, err := initialVersion(cfg)
	if err != nil {
		return release.Metadata{}, err
	}
	return release.Metadata{
		SchemaVersion: 1,
		Version:       version.String(),
		Tag:           cfg.TagPrefix + version.String(),
		Increment:     "initial",
		Channel:       channelOf(version),
		Prerelease:    len(version.Pre) != 0,
		Changelog:     cfg.Changelog.Path,
	}, nil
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
		Channel:       channelOf(version),
		Prerelease:    len(version.Pre) != 0,
		Changelog:     cfg.Changelog.Path,
	}, nil
}

func initialVersion(cfg config.Config) (semver.Version, error) {
	return semver.Parse(cfg.InitialVersion)
}

func channelOf(version semver.Version) *string {
	if len(version.Pre) == 0 {
		return nil
	}
	channel := version.Pre[0]
	return &channel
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
