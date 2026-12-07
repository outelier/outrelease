package release

import (
	"strings"
	"testing"

	"github.com/outelier/outrelease/internal/config"
	"github.com/outelier/outrelease/internal/history"
	"github.com/outelier/outrelease/internal/semver"
)

func TestSelectPrereleaseCounters(t *testing.T) {
	for _, tt := range []struct{ previous, want string }{
		{"1.3.0-rc", "1.3.0-rc.0"},
		{"1.3.0-rc.18446744073709551615", "1.3.0-rc.18446744073709551616"},
		{"1.3.0-rc.beta", ""},
		{"1.3.0-rc.1.preview", ""},
	} {
		t.Run(tt.previous, func(t *testing.T) {
			previous, err := semver.Parse(tt.previous)
			if err != nil {
				t.Fatal(err)
			}
			version, inc, channel, err := Select(config.Config{}, SelectOptions{Prerelease: "rc"}, &previous, nil)
			if tt.want == "" {
				if err == nil || channel != nil {
					t.Fatalf("Select() = %v, %s, %v, %v; want an invalid counter error", version, inc, channel, err)
				}
				return
			}
			if err != nil || version.String() != tt.want || inc != "exact" || channel == nil || *channel != "rc" {
				t.Fatalf("Select() = %v, %s, %v, %v; want %s in channel rc", version, inc, channel, err, tt.want)
			}
		})
	}
}

func TestSelectRejectsInvalidInitialBaseAndOverflow(t *testing.T) {
	cfg := config.Config{InitialVersion: "broken", Versioning: config.Versioning{NoChanges: "ignore"}}
	for _, opts := range []SelectOptions{{}, {Increment: "minor"}} {
		_, _, _, err := Select(cfg, opts, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "broken") {
			t.Fatalf("Select(%+v) = %v; want invalid initial version", opts, err)
		}
	}
	previous := semver.Version{Patch: ^uint64(0)}
	_, _, _, err := Select(cfg, SelectOptions{Increment: "patch"}, &previous, []history.Commit{{Type: "fix"}})
	if err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Fatalf("Select() = %v; want version overflow", err)
	}
}
