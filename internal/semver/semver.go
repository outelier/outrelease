// Package semver implements strict Semantic Versioning 2.0.0 parsing,
// rendering, precedence comparison, and core version increments.
package semver

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// Version is a Semantic Versioning 2.0.0 version. Pre and Build hold the
// dot-separated prerelease and build metadata identifiers exactly as written.
// Build metadata does not participate in precedence.
type Version struct {
	Major uint64
	Minor uint64
	Patch uint64
	Pre   []string
	Build []string
}

// Parse parses a bare Semantic Versioning 2.0.0 version. A leading "v" prefix
// is not part of the specification and is rejected.
func Parse(s string) (Version, error) {
	core, build, hasBuild := strings.Cut(s, "+")
	core, pre, hasPre := strings.Cut(core, "-")

	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("semver: %q: version core must be MAJOR.MINOR.PATCH", s)
	}

	major, err := parseNumber(parts[0])
	if err != nil {
		return Version{}, fmt.Errorf("semver: %q: major: %w", s, err)
	}
	minor, err := parseNumber(parts[1])
	if err != nil {
		return Version{}, fmt.Errorf("semver: %q: minor: %w", s, err)
	}
	patch, err := parseNumber(parts[2])
	if err != nil {
		return Version{}, fmt.Errorf("semver: %q: patch: %w", s, err)
	}

	v := Version{Major: major, Minor: minor, Patch: patch}

	if hasPre {
		v.Pre, err = parseIdentifiers(pre, true)
		if err != nil {
			return Version{}, fmt.Errorf("semver: %q: prerelease: %w", s, err)
		}
	}
	if hasBuild {
		v.Build, err = parseIdentifiers(build, false)
		if err != nil {
			return Version{}, fmt.Errorf("semver: %q: build metadata: %w", s, err)
		}
	}

	return v, nil
}

// String returns the canonical bare Semantic Versioning 2.0.0 form.
func (v Version) String() string {
	var b strings.Builder

	b.WriteString(strconv.FormatUint(v.Major, 10))
	b.WriteByte('.')
	b.WriteString(strconv.FormatUint(v.Minor, 10))
	b.WriteByte('.')
	b.WriteString(strconv.FormatUint(v.Patch, 10))

	if len(v.Pre) != 0 {
		b.WriteByte('-')
		b.WriteString(strings.Join(v.Pre, "."))
	}
	if len(v.Build) != 0 {
		b.WriteByte('+')
		b.WriteString(strings.Join(v.Build, "."))
	}

	return b.String()
}

// Compare reports the precedence of a relative to b. It returns -1 when a has
// lower precedence, 0 when the versions have equal precedence, and 1 when a has
// higher precedence. Build metadata is ignored.
func Compare(a, b Version) int {
	if c := compareUint(a.Major, b.Major); c != 0 {
		return c
	}
	if c := compareUint(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := compareUint(a.Patch, b.Patch); c != 0 {
		return c
	}
	return comparePrerelease(a.Pre, b.Pre)
}

// Next returns the version after incrementing kind, which must be "major",
// "minor", or "patch". Prerelease and build metadata are reset. An overflow of
// the incremented component is reported as an error.
func Next(v Version, kind string) (Version, error) {
	switch kind {
	case "major":
		if v.Major == math.MaxUint64 {
			return Version{}, fmt.Errorf("semver: major version overflow")
		}
		return Version{Major: v.Major + 1}, nil
	case "minor":
		if v.Minor == math.MaxUint64 {
			return Version{}, fmt.Errorf("semver: minor version overflow")
		}
		return Version{Major: v.Major, Minor: v.Minor + 1}, nil
	case "patch":
		if v.Patch == math.MaxUint64 {
			return Version{}, fmt.Errorf("semver: patch version overflow")
		}
		return Version{Major: v.Major, Minor: v.Minor, Patch: v.Patch + 1}, nil
	default:
		return Version{}, fmt.Errorf("semver: unknown increment %q", kind)
	}
}

// Base returns the version without prerelease or build identifiers.
func (v Version) Base() Version {
	v.Pre, v.Build = nil, nil
	return v
}

// ValidChannel reports whether s is a single valid SemVer prerelease identifier.
func ValidChannel(s string) bool {
	return validIdentifier(s) && (len(s) == 1 || s[0] != '0' || !isNumeric(s))
}

// IncrementPrerelease appends .0 to a channel-only prerelease or increments
// its numeric counter. Other prerelease shapes have no channel counter.
func (v Version) IncrementPrerelease() (Version, error) {
	base := v.Base()
	switch len(v.Pre) {
	case 1:
		base.Pre = []string{v.Pre[0], "0"}
	case 2:
		if !isNumeric(v.Pre[1]) || v.Pre[1] == "" {
			return Version{}, fmt.Errorf("semver: %s has no numeric prerelease counter", v)
		}
		counter, _ := new(big.Int).SetString(v.Pre[1], 10)
		base.Pre = []string{v.Pre[0], counter.Add(counter, big.NewInt(1)).String()}
	default:
		return Version{}, fmt.Errorf("semver: %s has no channel counter", v)
	}
	return base, nil
}

func parseNumber(s string) (uint64, error) {
	if s == "" {
		return 0, fmt.Errorf("empty numeric identifier")
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, fmt.Errorf("numeric identifier %q has a leading zero", s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("numeric identifier %q contains a non-digit", s)
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("numeric identifier %q is out of range", s)
	}
	return n, nil
}

func parseIdentifiers(s string, prerelease bool) ([]string, error) {
	ids := strings.Split(s, ".")
	for _, id := range ids {
		if !validIdentifier(id) {
			return nil, fmt.Errorf("invalid identifier %q", id)
		}
		if prerelease && isNumeric(id) && len(id) > 1 && id[0] == '0' {
			return nil, fmt.Errorf("numeric identifier %q has a leading zero", id)
		}
	}
	return ids, nil
}

func validIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '-' {
			return false
		}
	}
	return true
}

func isNumeric(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func compareUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func comparePrerelease(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}

	for i := 0; i < min(len(a), len(b)); i++ {
		if c := compareIdentifier(a[i], b[i]); c != 0 {
			return c
		}
	}

	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	default:
		return 0
	}
}

func compareIdentifier(a, b string) int {
	aNumeric, bNumeric := isNumeric(a), isNumeric(b)

	switch {
	case aNumeric && bNumeric:
		// Numeric prerelease identifiers have no leading zeroes, so a longer
		// identifier is numerically larger. Comparing by length first avoids
		// integer overflow for identifiers wider than uint64.
		if len(a) != len(b) {
			return compareUint(uint64(len(a)), uint64(len(b)))
		}
		return strings.Compare(a, b)
	case aNumeric:
		return -1
	case bNumeric:
		return 1
	default:
		return strings.Compare(a, b)
	}
}
