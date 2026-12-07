// Package history reads Git history through read-only plumbing and parses
// Conventional Commits for release planning.
//
// All Git access goes through a gitx.Repository, so callers keep discovery,
// working-directory, and environment handling centralized. The package never
// mutates refs, the index, or the working tree, and it passes revisions after
// --end-of-options after rejecting option-like input.
package history

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/outelier/core/execx"
	"github.com/outelier/core/gitx"

	"github.com/outelier/outrelease/internal/semver"
)

// Commit is one commit in a history range. Subject is the Conventional Commit
// description when the message has a valid type prefix, and otherwise the first
// line of the message. Body is the remainder after the subject, without the
// blank separator line or trailing newlines. Type and Scope are empty when the
// message is not a Conventional Commit. Breaking is true for a "!" marker in the
// type/scope prefix or an uppercase BREAKING CHANGE or BREAKING-CHANGE footer.
type Commit struct {
	OID      string
	Subject  string
	Body     string
	Type     string
	Scope    string
	Breaking bool
}

// Tag is a reachable SemVer tag. Name is the short tag name without the
// refs/tags/ prefix. Commit is the peeled commit object ID, never the annotated
// tag object ID. Version is the parsed version with the configured prefix
// removed.
type Tag struct {
	Name    string
	Commit  string
	Version semver.Version
}

// ErrNoChanges reports that the range contains no commit that maps to a
// configured increment.
var ErrNoChanges = errors.New("history: no release changes")

var errInvalidIncrement = errors.New("history: invalid increment")

// runner is the read-only Git surface this package needs. gitx.Repository
// satisfies it; tests use it to exercise failure and malformed-output paths that
// a real repository cannot produce.
type runner interface {
	Run(ctx context.Context, argv ...string) ([]byte, error)
}

// Range returns the commits reachable from to but not from from, newest first.
// An empty from walks the complete history reachable from to.
//
// Revisions are validated before Git runs so an option-like value cannot be
// interpreted as an arbitrary Git argument.
func Range(ctx context.Context, repo gitx.Repository, from, to string) ([]Commit, error) {
	return rangeCommits(ctx, repo, from, to)
}

func rangeCommits(ctx context.Context, repo runner, from, to string) ([]Commit, error) {
	if err := validateRevision("to", to, false); err != nil {
		return nil, err
	}
	if err := validateRevision("from", from, true); err != nil {
		return nil, err
	}

	args := []string{
		"log",
		"-z",
		"--format=%H%x00%B",
		"--encoding=UTF-8",
		"--end-of-options",
		to,
	}
	if from != "" {
		args = append(args, "^"+from)
	}

	out, err := repo.Run(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("history: read range %s..%s: %w", from, to, err)
	}
	return parseLog(out)
}

// Infer returns the strongest configured increment for commits. A breaking
// commit uses breakingChange instead of its type mapping. The result is "major",
// "minor", or "patch"; a configured "none" or no matching commit yields
// ErrNoChanges. Commit types and increment map keys are matched without regard to
// case, as Conventional Commits requires.
func Infer(commits []Commit, increments map[string]string, breakingChange string) (string, error) {
	strongest := ""
	strongestRank := 0

	for _, commit := range commits {
		increment := ""
		if commit.Breaking {
			increment = breakingChange
		} else {
			var matched bool
			increment, matched = lookupIncrement(commit.Type, increments)
			if !matched {
				continue
			}
		}
		if increment == "" {
			continue
		}

		rank, ok := incrementRank(increment)
		if !ok {
			return "", fmt.Errorf("%w: %q", errInvalidIncrement, increment)
		}
		if rank > strongestRank {
			strongest = increment
			strongestRank = rank
		}
	}

	if strongestRank == 0 {
		return "", ErrNoChanges
	}
	return strongest, nil
}

// Head returns the commit ID that HEAD resolves to. An unborn repository, where
// HEAD names a branch that does not exist yet, returns an empty string and no
// error. A malformed HEAD, a detached HEAD with no commit, or a branch ref that
// exists but cannot be resolved to a commit is reported as an error rather than
// being mistaken for an unborn repository.
func Head(ctx context.Context, repo gitx.Repository) (string, error) {
	return readHead(ctx, repo)
}

func readHead(ctx context.Context, repo runner) (string, error) {
	out, err := repo.Run(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err == nil {
		oid, parseErr := parseOID(out)
		if parseErr != nil {
			return "", fmt.Errorf("history: resolve HEAD: %w", parseErr)
		}
		return oid, nil
	}
	if !exitCode(err, 1) {
		return "", fmt.Errorf("history: resolve HEAD: %w", err)
	}

	// HEAD did not resolve. Only a symbolic HEAD whose branch ref is genuinely
	// absent is unborn; anything else is malformed Git and must stay an error.
	refOut, refErr := repo.Run(ctx, "symbolic-ref", "--quiet", "HEAD")
	if refErr != nil {
		if exitCode(refErr, 1) {
			return "", fmt.Errorf("history: HEAD does not name a commit: %w", err)
		}
		return "", fmt.Errorf("history: inspect HEAD: %w", refErr)
	}
	ref, parseErr := parseRefName(refOut)
	if parseErr != nil {
		return "", fmt.Errorf("history: inspect HEAD: %w", parseErr)
	}

	if _, showErr := repo.Run(ctx, "show-ref", "--verify", "--quiet", ref); showErr != nil {
		if exitCode(showErr, 1) {
			return "", nil
		}
		return "", fmt.Errorf("history: inspect HEAD ref %q: %w", ref, showErr)
	}

	return "", fmt.Errorf("history: HEAD ref %q does not resolve to a commit: %w", ref, err)
}

// LatestTag returns the highest-precedence SemVer tag reachable from head whose
// name begins with prefix. It reads tags only and never mutates refs. Annotated
// tags are peeled to their commit, tags that do not point to a commit are
// ignored, and tags that are not reachable from head are ignored. An empty head
// or no matching tag returns false and no error.
func LatestTag(ctx context.Context, repo gitx.Repository, head, prefix string) (Tag, bool, error) {
	return latestTag(ctx, repo, head, prefix)
}

func latestTag(ctx context.Context, repo runner, head, prefix string) (Tag, bool, error) {
	if head == "" {
		return Tag{}, false, nil
	}
	if err := validateRevision("head", head, false); err != nil {
		return Tag{}, false, err
	}

	commitOID, unborn, err := resolveHead(ctx, repo, head)
	if err != nil {
		return Tag{}, false, err
	}
	if unborn {
		return Tag{}, false, nil
	}

	out, err := repo.Run(ctx,
		"for-each-ref",
		"--merged="+commitOID,
		"--format=%(refname)%00%(objecttype)%00%(objectname)%00%(*objecttype)%00%(*objectname)",
		"refs/tags",
	)
	if err != nil {
		return Tag{}, false, fmt.Errorf("history: list reachable tags from %q: %w", head, err)
	}
	return selectLatestTag(out, prefix)
}

func selectLatestTag(out []byte, prefix string) (Tag, bool, error) {
	text := strings.TrimSuffix(string(out), "\n")
	if text == "" {
		return Tag{}, false, nil
	}

	var best Tag
	found := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		fields := strings.Split(line, "\x00")
		if len(fields) != 5 {
			return Tag{}, false, fmt.Errorf("history: malformed tag listing %q", line)
		}
		refName := fields[0]
		objectType := fields[1]
		objectOID := fields[2]
		peeledType := fields[3]
		peeledOID := fields[4]

		name, ok := strings.CutPrefix(refName, "refs/tags/")
		if !ok {
			return Tag{}, false, fmt.Errorf("history: malformed tag ref %q", refName)
		}

		commitOID := ""
		switch {
		case peeledType == "commit":
			commitOID = peeledOID
		case objectType == "commit":
			commitOID = objectOID
		default:
			// A tag that points to a tree, blob, or other non-commit is not a
			// release version.
			continue
		}
		if !validOID(commitOID) {
			return Tag{}, false, fmt.Errorf("history: malformed tag %q commit %q", refName, commitOID)
		}

		if !strings.HasPrefix(name, prefix) {
			continue
		}
		version, parseErr := semver.Parse(name[len(prefix):])
		if parseErr != nil {
			continue
		}

		if !found || semver.Compare(version, best.Version) > 0 {
			best = Tag{Name: name, Commit: commitOID, Version: version}
			found = true
		}
	}

	return best, found, nil
}

// resolveHead resolves a commit-ish to a commit ID. It returns unborn only when
// head is HEAD and the repository itself is unborn; every other unresolvable or
// malformed input stays an error.
func resolveHead(ctx context.Context, repo runner, head string) (string, bool, error) {
	if head == "HEAD" {
		headOID, headErr := readHead(ctx, repo)
		if headErr != nil {
			return "", false, headErr
		}
		return headOID, headOID == "", nil
	}

	out, err := repo.Run(ctx, "rev-parse", "--verify", "--quiet", head+"^{commit}")
	if err != nil {
		return "", false, fmt.Errorf("history: resolve %q: %w", head, err)
	}
	oid, parseErr := parseOID(out)
	if parseErr != nil {
		return "", false, fmt.Errorf("history: resolve %q: %w", head, parseErr)
	}
	return oid, false, nil
}

func parseLog(out []byte) ([]Commit, error) {
	if len(out) == 0 {
		return []Commit{}, nil
	}

	fields := bytes.Split(out, []byte{0})
	if len(fields)%2 != 1 || len(fields[len(fields)-1]) != 0 {
		return nil, fmt.Errorf("history: malformed git log output")
	}

	commits := make([]Commit, 0, (len(fields)-1)/2)
	for i := 0; i+1 < len(fields); i += 2 {
		oid := string(fields[i])
		if !validOID(oid) {
			return nil, fmt.Errorf("history: malformed commit id %q", oid)
		}
		commits = append(commits, parseCommit(oid, string(fields[i+1])))
	}
	return commits, nil
}

func parseCommit(oid, message string) Commit {
	subject, body, commitType, scope, breaking := parseMessage(message)
	return Commit{
		OID:      oid,
		Subject:  subject,
		Body:     body,
		Type:     commitType,
		Scope:    scope,
		Breaking: breaking,
	}
}

func parseMessage(message string) (subject, body, commitType, scope string, breaking bool) {
	normalized := strings.ReplaceAll(message, "\r\n", "\n")
	header, rest, _ := strings.Cut(normalized, "\n")
	header = strings.TrimSuffix(header, "\r")

	if parsedType, parsedScope, description, marker, ok := parseHeader(header); ok {
		commitType = parsedType
		scope = parsedScope
		subject = description
		breaking = marker
	} else {
		subject = strings.TrimSpace(header)
	}

	body = strings.TrimLeft(rest, "\n")
	body = strings.TrimRight(body, "\n")
	return subject, body, commitType, scope, breaking || hasBreakingFooter(rest)
}

func parseHeader(header string) (commitType, scope, description string, breaking, ok bool) {
	i := 0
	for i < len(header) && isTypeByte(header[i]) {
		i++
	}
	if i == 0 {
		return "", "", "", false, false
	}
	commitType = header[:i]

	if i < len(header) && header[i] == '(' {
		end := strings.IndexByte(header[i+1:], ')')
		if end < 0 {
			return "", "", "", false, false
		}
		scope = header[i+1 : i+1+end]
		if !validScope(scope) {
			return "", "", "", false, false
		}
		i += end + 2
	}

	if i < len(header) && header[i] == '!' {
		breaking = true
		i++
	}

	if !strings.HasPrefix(header[i:], ": ") {
		return "", "", "", false, false
	}
	return commitType, scope, header[i+2:], breaking, true
}

// hasBreakingFooter reports whether the message has a breaking-change footer.
// Only the final trailer block, separated from the body by a blank line, is
// considered. The block must begin with a valid footer line, and a breaking
// footer needs a non-empty description after its colon and space.
func hasBreakingFooter(rest string) bool {
	lines := strings.Split(rest, "\n")

	end := len(lines) - 1
	for end >= 0 && isBlankLine(lines[end]) {
		end--
	}
	if end < 0 {
		return false
	}

	start := end
	for start > 0 && !isBlankLine(lines[start-1]) {
		start--
	}
	// A footer block is required to be preceded by a blank line. start == 0
	// means the block directly follows the subject line.
	if start == 0 {
		return false
	}
	if _, _, ok := parseFooterLine(lines[start]); !ok {
		return false
	}

	for i := start; i <= end; i++ {
		token, value, ok := parseFooterLine(lines[i])
		if !ok {
			continue
		}
		if isBreakingToken(token) && strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

func isBlankLine(line string) bool {
	return strings.TrimSpace(line) == ""
}

// parseFooterLine recognizes the Conventional Commits footer separators: a
// colon followed by a space, or a space followed by a hash. A token cannot
// contain whitespace; BREAKING CHANGE is the one token that may contain a space.
func parseFooterLine(line string) (token, value string, ok bool) {
	if strings.HasPrefix(line, "BREAKING CHANGE: ") {
		return "BREAKING CHANGE", line[len("BREAKING CHANGE: "):], true
	}

	colon := strings.Index(line, ": ")
	hash := strings.Index(line, " #")
	index := -1
	switch {
	case colon >= 0 && (hash < 0 || colon < hash):
		index = colon
	case hash >= 0:
		index = hash
	}
	if index <= 0 {
		return "", "", false
	}

	token = line[:index]
	if !validFooterToken(token) {
		return "", "", false
	}
	return token, line[index+2:], true
}

func validFooterToken(token string) bool {
	if token == "" {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] <= ' ' || token[i] == 0x7f {
			return false
		}
	}
	return true
}

func isBreakingToken(token string) bool {
	return token == "BREAKING CHANGE" || token == "BREAKING-CHANGE"
}

func isTypeByte(b byte) bool {
	switch b {
	case '(', ')', '!', ':', ' ', '\t', '\r', '\n':
		return false
	}
	return b >= 0x20 && b != 0x7f
}

func validScope(scope string) bool {
	if scope == "" {
		return false
	}
	for i := 0; i < len(scope); i++ {
		switch scope[i] {
		case '(', ')', ' ', '\t', '\r', '\n':
			return false
		}
		if scope[i] < 0x20 || scope[i] == 0x7f {
			return false
		}
	}
	return true
}

func lookupIncrement(commitType string, increments map[string]string) (string, bool) {
	if commitType == "" {
		return "", false
	}
	if value, ok := increments[commitType]; ok {
		return value, true
	}

	wanted := strings.ToLower(strings.TrimSpace(commitType))
	for key, value := range increments {
		if strings.ToLower(strings.TrimSpace(key)) == wanted {
			return value, true
		}
	}
	return "", false
}

func incrementRank(increment string) (int, bool) {
	switch increment {
	case "major":
		return 3, true
	case "minor":
		return 2, true
	case "patch":
		return 1, true
	case "none":
		return 0, true
	default:
		return 0, false
	}
}

func validateRevision(field, revision string, allowEmpty bool) error {
	if revision == "" {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("history: %s revision must not be empty", field)
	}
	if strings.HasPrefix(revision, "-") {
		return fmt.Errorf("history: %s revision %q must not begin with '-'", field, revision)
	}
	for _, r := range revision {
		if r == 0 || r == '\n' || r == '\r' {
			return fmt.Errorf("history: %s revision %q contains a control character", field, revision)
		}
	}
	return nil
}

func parseOID(out []byte) (string, error) {
	oid := strings.TrimSpace(string(out))
	if !validOID(oid) {
		return "", fmt.Errorf("unexpected object id %q", oid)
	}
	return oid, nil
}

func parseRefName(out []byte) (string, error) {
	ref := strings.TrimSpace(string(out))
	if ref == "" || strings.ContainsAny(ref, " \t\r\n\x00") {
		return "", fmt.Errorf("unexpected ref name %q", ref)
	}
	return ref, nil
}

func validOID(oid string) bool {
	if len(oid) != 40 && len(oid) != 64 {
		return false
	}
	for i := 0; i < len(oid); i++ {
		c := oid[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func exitCode(err error, code int) bool {
	var exitErr *execx.ExitError
	return errors.As(err, &exitErr) && exitErr.Code == code
}
