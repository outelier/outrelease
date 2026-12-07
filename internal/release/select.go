package release

import (
	"errors"
	"fmt"

	"github.com/outelier/outrelease/internal/config"
	"github.com/outelier/outrelease/internal/history"
	"github.com/outelier/outrelease/internal/semver"
)

// SelectOptions holds a validated release version selector. Its zero value
// selects automatic inference.
type SelectOptions struct {
	Increment  string
	SetVersion string
	Prerelease string
	Promote    bool
}

// Select chooses a version from a single history snapshot. previous is nil
// when no release tag is reachable.
func Select(cfg config.Config, opts SelectOptions, previous *semver.Version, commits []history.Commit) (semver.Version, string, *string, error) {
	switch {
	case opts.SetVersion != "":
		version, err := semver.Parse(opts.SetVersion)
		if err != nil {
			return semver.Version{}, "", nil, err
		}
		if previous != nil && semver.Compare(version, *previous) <= 0 {
			return semver.Version{}, "", nil, fmt.Errorf("version %s must be greater than %s", version, *previous)
		}
		return version, "exact", ChannelOf(version), nil
	case opts.Promote:
		if previous == nil || len(previous.Pre) == 0 {
			return semver.Version{}, "", nil, errors.New("--promote requires a reachable prerelease tag")
		}
		return previous.Base(), "exact", nil, nil
	case opts.Increment != "":
		base, err := selectionBase(cfg, previous)
		if err != nil {
			return semver.Version{}, "", nil, err
		}
		version, err := semver.Next(base, opts.Increment)
		return version, opts.Increment, nil, err
	case opts.Prerelease != "" && previous != nil && len(previous.Pre) != 0 && previous.Pre[0] == opts.Prerelease:
		version, err := previous.IncrementPrerelease()
		if err != nil {
			return semver.Version{}, "", nil, err
		}
		return version, "exact", ChannelOf(version), nil
	}

	increment, err := history.Infer(commits, cfg.Versioning.Increments, cfg.Versioning.BreakingChange)
	if err != nil {
		if !errors.Is(err, history.ErrNoChanges) || opts.Prerelease != "" || cfg.Versioning.NoChanges != "ignore" {
			return semver.Version{}, "", nil, err
		}
		if previous != nil {
			return *previous, "none", ChannelOf(*previous), nil
		}
	}

	version, err := selectionBase(cfg, previous)
	if err != nil {
		return semver.Version{}, "", nil, err
	}
	if previous == nil {
		increment = "initial"
	} else {
		version, err = semver.Next(version, increment)
		if err != nil {
			return semver.Version{}, "", nil, err
		}
	}
	if opts.Prerelease != "" {
		version = version.Base()
		version.Pre = []string{opts.Prerelease, "0"}
	}
	return version, increment, ChannelOf(version), nil
}

func selectionBase(cfg config.Config, previous *semver.Version) (semver.Version, error) {
	if previous != nil {
		return *previous, nil
	}
	return semver.Parse(cfg.InitialVersion)
}

// ChannelOf returns the first prerelease identifier, or nil for stable versions.
func ChannelOf(version semver.Version) *string {
	if len(version.Pre) == 0 {
		return nil
	}
	channel := version.Pre[0]
	return &channel
}
