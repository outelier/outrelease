package semver

import (
	"math"
	"slices"
	"testing"
)

func TestValidChannel(t *testing.T) {
	for _, tt := range []struct {
		name string
		want bool
	}{
		{"rc", true}, {"release-candidate", true}, {"0", true}, {"12", true}, {"01rc", true},
		{"", false}, {"01", false}, {"rc.0", false}, {"rc+build", false},
	} {
		if got := ValidChannel(tt.name); got != tt.want {
			t.Errorf("ValidChannel(%q) = %t, want %t", tt.name, got, tt.want)
		}
	}
}

func TestIncrementPrereleaseRejectsEmptyCounter(t *testing.T) {
	v := Version{Major: 1, Pre: []string{"rc", ""}}
	if _, err := v.IncrementPrerelease(); err == nil {
		t.Fatal("IncrementPrerelease accepted an empty counter")
	}
}

func TestParseValid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  Version
	}{
		{"0.0.0", Version{}},
		{"1.2.3", Version{Major: 1, Minor: 2, Patch: 3}},
		{"1.0.0-alpha", Version{Major: 1, Pre: []string{"alpha"}}},
		{"1.0.0-alpha.1", Version{Major: 1, Pre: []string{"alpha", "1"}}},
		{"1.0.0-0.3.7", Version{Major: 1, Pre: []string{"0", "3", "7"}}},
		{"1.0.0-x.7.z.92", Version{Major: 1, Pre: []string{"x", "7", "z", "92"}}},
		{"1.0.0-x-y-z.--", Version{Major: 1, Pre: []string{"x-y-z", "--"}}},
		{"1.0.0-0", Version{Major: 1, Pre: []string{"0"}}},
		{"1.0.0-Alpha-1", Version{Major: 1, Pre: []string{"Alpha-1"}}},
		{"1.0.0-alpha+beta.gamma", Version{Major: 1, Pre: []string{"alpha"}, Build: []string{"beta", "gamma"}}},
		{"1.0.0-alpha+001", Version{Major: 1, Pre: []string{"alpha"}, Build: []string{"001"}}},
		{"1.0.0+20130313144700", Version{Major: 1, Build: []string{"20130313144700"}}},
		{"1.0.0+00", Version{Major: 1, Build: []string{"00"}}},
		{"1.0.0-beta+exp.sha.5114f85", Version{Major: 1, Pre: []string{"beta"}, Build: []string{"exp", "sha", "5114f85"}}},
		{"1.0.0+21AF26D3----117B344092BD", Version{Major: 1, Build: []string{"21AF26D3----117B344092BD"}}},
		{"1.0.0-999999999999999999999999999999", Version{Major: 1, Pre: []string{"999999999999999999999999999999"}}},
		{"18446744073709551615.18446744073709551615.18446744073709551615", Version{
			Major: math.MaxUint64,
			Minor: math.MaxUint64,
			Patch: math.MaxUint64,
		}},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			t.Parallel()

			got, err := Parse(tt.input)
			if err != nil {
				t.Fatalf("Parse(%q) returned error: %v", tt.input, err)
			}
			if !equalVersion(got, tt.want) {
				t.Fatalf("Parse(%q) = %#v, want %#v", tt.input, got, tt.want)
			}
			if rendered := got.String(); rendered != tt.input {
				t.Fatalf("Parse(%q).String() = %q", tt.input, rendered)
			}
		})
	}
}

func TestParseInvalid(t *testing.T) {
	t.Parallel()

	tests := []string{
		"",
		"1",
		"1.2",
		"1.2.3.4",
		"v1.2.3",
		"V1.2.3",
		"01.2.3",
		"1.02.3",
		"1.2.03",
		"1.2.-3",
		"1..3",
		".1.2.3",
		"1.2.3-",
		"1.2.3+",
		"1.2.3-.",
		"1.2.3+.",
		"1.2.3-alpha..1",
		"1.2.3-.alpha",
		"1.2.3-alpha.",
		"1.2.3-alpha_beta",
		"1.2.3+build_meta",
		"1.2.3-alpha+beta+gamma",
		"1.2.3+beta+gamma",
		"1.2.3-01",
		"1.2.3-00",
		"1.2.3-alpha.01",
		"1.2.3 4",
		" 1.2.3",
		"1.2.3 ",
		"1.2.3\t",
		"1.2.3-α",
		"1.2.3+β",
		"18446744073709551616.0.0",
		"0.18446744073709551616.0",
		"0.0.18446744073709551616",
	}

	for _, input := range tests {
		t.Run(input, func(t *testing.T) {
			t.Parallel()

			if got, err := Parse(input); err == nil {
				t.Fatalf("Parse(%q) = %#v, want error", input, got)
			}
		})
	}
}

func TestString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   Version
		want string
	}{
		{"zero value", Version{}, "0.0.0"},
		{"core", Version{Major: 1, Minor: 2, Patch: 3}, "1.2.3"},
		{"prerelease", Version{Major: 1, Pre: []string{"alpha", "1"}}, "1.0.0-alpha.1"},
		{"build", Version{Major: 1, Build: []string{"exp", "sha"}}, "1.0.0+exp.sha"},
		{"prerelease and build", Version{Major: 1, Pre: []string{"rc", "1"}, Build: []string{"001"}}, "1.0.0-rc.1+001"},
		{"empty slices", Version{Major: 1, Pre: []string{}, Build: []string{}}, "1.0.0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.in.String(); got != tt.want {
				t.Fatalf("%#v.String() = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestCompare(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a    string
		b    string
		want int
	}{
		{"equal", "1.0.0", "1.0.0", 0},
		{"major lower", "1.0.0", "2.0.0", -1},
		{"minor lower", "2.0.0", "2.1.0", -1},
		{"patch lower", "2.1.0", "2.1.1", -1},
		{"major higher", "2.0.0", "1.9.9", 1},
		{"release above prerelease", "1.0.0", "1.0.0-alpha", 1},
		{"prerelease below release", "1.0.0-alpha", "1.0.0", -1},
		{"spec chain 1", "1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"spec chain 2", "1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"spec chain 3", "1.0.0-alpha.beta", "1.0.0-beta", -1},
		{"spec chain 4", "1.0.0-beta", "1.0.0-beta.2", -1},
		{"spec chain 5", "1.0.0-beta.2", "1.0.0-beta.11", -1},
		{"spec chain 6", "1.0.0-beta.11", "1.0.0-rc.1", -1},
		{"spec chain 7", "1.0.0-rc.1", "1.0.0", -1},
		{"numeric below alphanumeric", "1.0.0-2", "1.0.0-alpha", -1},
		{"numeric identifier length", "1.0.0-2", "1.0.0-10", -1},
		{"numeric identifier same length", "1.0.0-19", "1.0.0-20", -1},
		{"numeric identifiers without overflow", "1.0.0-999999999999999999999999999", "1.0.0-1000000000000000000000000000", -1},
		{"numeric identifiers without overflow equal", "1.0.0-1000000000000000000000000000", "1.0.0-1000000000000000000000000000", 0},
		{"alphanumeric ASCII order", "1.0.0-Alpha", "1.0.0-alpha", -1},
		{"alphanumeric prefix", "1.0.0-alpha", "1.0.0-alpha-1", -1},
		{"longer prerelease wins", "1.0.0-alpha", "1.0.0-alpha.0", -1},
		{"equal prerelease", "1.0.0-alpha.1", "1.0.0-alpha.1", 0},
		{"build ignored", "1.0.0+001", "1.0.0+002", 0},
		{"build ignored with prerelease", "1.0.0-alpha+1", "1.0.0-alpha+2", 0},
		{"build ignored against absent build", "1.0.0+1", "1.0.0", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := mustParse(t, tt.a)
			b := mustParse(t, tt.b)

			if got := Compare(a, b); got != tt.want {
				t.Fatalf("Compare(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
			if got := Compare(b, a); got != -tt.want {
				t.Fatalf("Compare(%q, %q) = %d, want %d", tt.b, tt.a, got, -tt.want)
			}
		})
	}
}

func TestNext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   Version
		kind string
		want Version
	}{
		{"major", Version{Major: 1, Minor: 2, Patch: 3}, "major", Version{Major: 2}},
		{"minor", Version{Major: 1, Minor: 2, Patch: 3}, "minor", Version{Major: 1, Minor: 3}},
		{"patch", Version{Major: 1, Minor: 2, Patch: 3}, "patch", Version{Major: 1, Minor: 2, Patch: 4}},
		{"major resets prerelease and build", Version{Major: 1, Minor: 2, Patch: 3, Pre: []string{"rc", "1"}, Build: []string{"5"}}, "major", Version{Major: 2}},
		{"minor resets prerelease and build", Version{Major: 1, Minor: 2, Patch: 3, Pre: []string{"rc", "1"}, Build: []string{"5"}}, "minor", Version{Major: 1, Minor: 3}},
		{"patch resets prerelease and build", Version{Major: 1, Minor: 2, Patch: 3, Pre: []string{"rc", "1"}, Build: []string{"5"}}, "patch", Version{Major: 1, Minor: 2, Patch: 4}},
		{"major ignores other max fields", Version{Minor: math.MaxUint64, Patch: math.MaxUint64}, "major", Version{Major: 1}},
		{"minor ignores max patch", Version{Major: math.MaxUint64, Minor: 1, Patch: math.MaxUint64}, "minor", Version{Major: math.MaxUint64, Minor: 2}},
		{"patch ignores other max fields", Version{Major: math.MaxUint64, Minor: math.MaxUint64, Patch: 1}, "patch", Version{Major: math.MaxUint64, Minor: math.MaxUint64, Patch: 2}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := Next(tt.in, tt.kind)
			if err != nil {
				t.Fatalf("Next(%#v, %q) returned error: %v", tt.in, tt.kind, err)
			}
			if !equalVersion(got, tt.want) {
				t.Fatalf("Next(%#v, %q) = %#v, want %#v", tt.in, tt.kind, got, tt.want)
			}
			if tt.in.Pre != nil && got.Pre != nil {
				t.Fatalf("Next(%#v, %q) did not reset prerelease", tt.in, tt.kind)
			}
			if tt.in.Build != nil && got.Build != nil {
				t.Fatalf("Next(%#v, %q) did not reset build metadata", tt.in, tt.kind)
			}
		})
	}
}

func TestNextOverflow(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   Version
		kind string
	}{
		{"major overflow", Version{Major: math.MaxUint64}, "major"},
		{"minor overflow", Version{Minor: math.MaxUint64}, "minor"},
		{"patch overflow", Version{Patch: math.MaxUint64}, "patch"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got, err := Next(tt.in, tt.kind); err == nil {
				t.Fatalf("Next(%#v, %q) = %#v, want overflow error", tt.in, tt.kind, got)
			}
		})
	}
}

func TestNextInvalidKind(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{"", "Major", "MAJOR", "minor ", "prerelease", "build", "none"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()

			if got, err := Next(Version{Major: 1, Minor: 2, Patch: 3}, kind); err == nil {
				t.Fatalf("Next(..., %q) = %#v, want error", kind, got)
			}
		})
	}
}

func equalVersion(a, b Version) bool {
	return a.Major == b.Major &&
		a.Minor == b.Minor &&
		a.Patch == b.Patch &&
		slices.Equal(a.Pre, b.Pre) &&
		slices.Equal(a.Build, b.Build)
}

func mustParse(t *testing.T, s string) Version {
	t.Helper()

	v, err := Parse(s)
	if err != nil {
		t.Fatalf("Parse(%q) returned error: %v", s, err)
	}
	return v
}
