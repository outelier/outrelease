package history

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outelier/core/execx"
	"github.com/outelier/core/gitx"
	"github.com/outelier/outrelease/internal/semver"
	"github.com/outelier/outrelease/internal/testgit"
)

func TestMain(m *testing.M) {
	if err := testgit.IsolateRepositoryEnvironment(); err != nil {
		panic(err)
	}
	m.Run()
}

func TestParseMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		message      string
		wantSubject  string
		wantBody     string
		wantType     string
		wantScope    string
		wantBreaking bool
	}{
		{
			name:        "simple feature",
			message:     "feat: add parser\n",
			wantSubject: "add parser",
			wantType:    "feat",
		},
		{
			name:         "scope and breaking marker",
			message:      "fix(core)!: drop legacy api\n\nbody text\n",
			wantSubject:  "drop legacy api",
			wantBody:     "body text",
			wantType:     "fix",
			wantScope:    "core",
			wantBreaking: true,
		},
		{
			name:         "breaking footer",
			message:      "feat: change config\n\nDetails.\n\nBREAKING CHANGE: extends is now a merge\n",
			wantSubject:  "change config",
			wantBody:     "Details.\n\nBREAKING CHANGE: extends is now a merge",
			wantType:     "feat",
			wantBreaking: true,
		},
		{
			name:         "hyphenated breaking footer",
			message:      "chore: tidy\n\nBREAKING-CHANGE: nothing\n",
			wantSubject:  "tidy",
			wantBody:     "BREAKING-CHANGE: nothing",
			wantType:     "chore",
			wantBreaking: true,
		},
		{
			name:        "lowercase footer is not breaking",
			message:     "fix: x\n\nbreaking change: not a footer\n",
			wantSubject: "x",
			wantBody:    "breaking change: not a footer",
			wantType:    "fix",
		},
		{
			name:        "empty breaking footer is not breaking",
			message:     "feat: x\n\nBREAKING CHANGE:\n",
			wantSubject: "x",
			wantBody:    "BREAKING CHANGE:",
			wantType:    "feat",
		},
		{
			name:        "whitespace-only breaking footer is not breaking",
			message:     "feat: x\n\nBREAKING CHANGE:   \n",
			wantSubject: "x",
			wantBody:    "BREAKING CHANGE:   ",
			wantType:    "feat",
		},
		{
			name:        "footer-like prose without a blank separator is not breaking",
			message:     "feat: add parser\n\nNotes:\nBREAKING CHANGE: explanatory prose",
			wantSubject: "add parser",
			wantBody:    "Notes:\nBREAKING CHANGE: explanatory prose",
			wantType:    "feat",
		},
		{
			name:        "footer-like prose after a non-footer line is not breaking",
			message:     "feat: add parser\n\nBody\n\nSome paragraph\nBREAKING CHANGE: explanatory prose",
			wantSubject: "add parser",
			wantBody:    "Body\n\nSome paragraph\nBREAKING CHANGE: explanatory prose",
			wantType:    "feat",
		},
		{
			name:        "footer without a blank separator is not breaking",
			message:     "feat: x\n\nBody\nBREAKING CHANGE: explanatory prose",
			wantSubject: "x",
			wantBody:    "Body\nBREAKING CHANGE: explanatory prose",
			wantType:    "feat",
		},
		{
			name:        "breaking footer after a body is breaking",
			message:     "feat: x\n\nBody.\n\nBREAKING CHANGE: description\n",
			wantSubject: "x",
			wantBody:    "Body.\n\nBREAKING CHANGE: description",
			wantType:    "feat",

			wantBreaking: true,
		},
		{
			name:        "breaking footer with other trailers and multiline value",
			message:     "feat: x\n\nBody.\n\nReviewed-by: Z\nBREAKING CHANGE: first line\ncontinued detail\nRefs: #123\n",
			wantSubject: "x",
			wantBody:    "Body.\n\nReviewed-by: Z\nBREAKING CHANGE: first line\ncontinued detail\nRefs: #123",
			wantType:    "feat",

			wantBreaking: true,
		},
		{
			name:        "hyphenated breaking footer after a body is breaking",
			message:     "fix: x\n\nBody.\n\nBREAKING-CHANGE: description\n",
			wantSubject: "x",
			wantBody:    "Body.\n\nBREAKING-CHANGE: description",
			wantType:    "fix",

			wantBreaking: true,
		},
		{
			name:        "crlf breaking footer block is breaking",
			message:     "feat(ui): windows\r\n\r\nBody\r\n\r\nBREAKING CHANGE: description\r\n",
			wantSubject: "windows",
			wantBody:    "Body\n\nBREAKING CHANGE: description",
			wantType:    "feat",
			wantScope:   "ui",

			wantBreaking: true,
		},
		{
			name:         "unconventional message",
			message:      "Update the readme\n",
			wantSubject:  "Update the readme",
			wantBreaking: false,
		},
		{
			name:         "unconventional message with footer",
			message:      "Update the readme\n\nBREAKING CHANGE: old removed\n",
			wantSubject:  "Update the readme",
			wantBody:     "BREAKING CHANGE: old removed",
			wantBreaking: true,
		},
		{
			name:        "crlf message",
			message:     "feat(ui): windows\r\n\r\nbody\r\n",
			wantSubject: "windows",
			wantBody:    "body",
			wantType:    "feat",
			wantScope:   "ui",
		},
		{
			name:        "no blank separator",
			message:     "fix: x\nbody line\n",
			wantSubject: "x",
			wantBody:    "body line",
			wantType:    "fix",
		},
		{
			name:        "header only without newline",
			message:     "docs: x",
			wantSubject: "x",
			wantType:    "docs",
		},
		{
			name: "empty message",
		},
		{
			name:        "unclosed scope",
			message:     "feat(unclosed: x\n",
			wantSubject: "feat(unclosed: x",
		},
		{
			name:        "empty scope",
			message:     "feat(): x\n",
			wantSubject: "feat(): x",
		},
		{
			name:        "space before colon",
			message:     "feat : x\n",
			wantSubject: "feat : x",
		},
		{
			name:        "no space after colon",
			message:     "feat:x\n",
			wantSubject: "feat:x",
		},
		{
			name:         "bang without scope",
			message:      "feat!: x\n",
			wantSubject:  "x",
			wantType:     "feat",
			wantBreaking: true,
		},
		{
			name:        "type casing preserved",
			message:     "FEAT: x\n",
			wantSubject: "x",
			wantType:    "FEAT",
		},
		{
			name:        "scope with slash",
			message:     "feat(api/v2): x\n",
			wantSubject: "x",
			wantType:    "feat",
			wantScope:   "api/v2",
		},
		{
			name:        "scope with tab",
			message:     "feat(a\tb): x\n",
			wantSubject: "feat(a\tb): x",
		},
		{
			name:        "scope with control character",
			message:     "feat(a\x01b): x\n",
			wantSubject: "feat(a\x01b): x",
		},
		{
			name:        "type with no trailing character",
			message:     "feat",
			wantSubject: "feat",
		},
		{
			name:        "control character in type",
			message:     "feat\x01: x\n",
			wantSubject: "feat\x01: x",
		},
		{
			name:        "subject keeps colons",
			message:     "feat: a: b\n",
			wantSubject: "a: b",
			wantType:    "feat",
		},
		{
			name:        "trailing body newlines trimmed",
			message:     "docs: x\n\nbody\n\n",
			wantSubject: "x",
			wantBody:    "body",
			wantType:    "docs",
		},
		{
			name:        "breaking footer in body paragraph",
			message:     "feat: x\n\nBREAKING CHANGE: still detected\n",
			wantSubject: "x",
			wantBody:    "BREAKING CHANGE: still detected",
			wantType:    "feat",

			wantBreaking: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			subject, body, commitType, scope, breaking := parseMessage(tt.message)
			if subject != tt.wantSubject {
				t.Fatalf("subject = %q, want %q", subject, tt.wantSubject)
			}
			if body != tt.wantBody {
				t.Fatalf("body = %q, want %q", body, tt.wantBody)
			}
			if commitType != tt.wantType {
				t.Fatalf("type = %q, want %q", commitType, tt.wantType)
			}
			if scope != tt.wantScope {
				t.Fatalf("scope = %q, want %q", scope, tt.wantScope)
			}
			if breaking != tt.wantBreaking {
				t.Fatalf("breaking = %v, want %v", breaking, tt.wantBreaking)
			}
		})
	}
}

func TestHasBreakingFooter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		rest string
		want bool
	}{
		{name: "no content", rest: ""},
		{name: "only a blank line", rest: "\n"},
		{name: "valid footer after header blank", rest: "\nBREAKING CHANGE: description", want: true},
		{name: "valid footer with trailing newline", rest: "\nBREAKING CHANGE: description\n", want: true},
		{name: "valid hyphenated footer", rest: "\nBREAKING-CHANGE: description\n", want: true},
		{name: "valid footer after body", rest: "\nBody\n\nBREAKING CHANGE: description\n", want: true},
		{name: "extra blank lines before footer", rest: "\n\nBREAKING CHANGE: description\n", want: true},
		{name: "trailing blank lines after footer", rest: "\nBody\n\nBREAKING CHANGE: description\n\n", want: true},
		{name: "footer with trailers before it", rest: "\nBody\n\nReviewed-by: Z\nBREAKING CHANGE: description\n", want: true},
		{name: "footer with trailers after it", rest: "\nBody\n\nBREAKING CHANGE: description\nRefs: #123\n", want: true},
		{name: "footer with existing trailer and multiline value", rest: "\nBody\n\nReviewed-by: Z\nBREAKING CHANGE: first line\ncontinued detail\nRefs: #123\n", want: true},
		{name: "footer value with url", rest: "\nBREAKING CHANGE: see https://example.com/docs\n", want: true},
		{name: "footer after header without a blank line", rest: "BREAKING CHANGE: description", want: false},
		{name: "footer after body without a blank line", rest: "\nBody\nBREAKING CHANGE: description", want: false},
		{name: "footer-like prose after a non-footer line", rest: "\nBody\n\nSome paragraph\nBREAKING CHANGE: description", want: false},
		{name: "footer-like prose after Notes without a value", rest: "\nNotes:\nBREAKING CHANGE: description", want: false},
		{name: "empty breaking footer", rest: "\nBREAKING CHANGE:\n", want: false},
		{name: "empty breaking footer with a space", rest: "\nBREAKING CHANGE: \n", want: false},
		{name: "empty breaking footer with whitespace", rest: "\nBREAKING CHANGE:   \n", want: false},
		{name: "empty first line with continuation", rest: "\nBREAKING CHANGE: \ncontinuation\n", want: false},
		{name: "lowercase breaking change token", rest: "\nBody\n\nbreaking change: description\n", want: false},
		{name: "lowercase hyphenated token", rest: "\nBody\n\nbreaking-change: description\n", want: false},
		{name: "hash separator is not a breaking marker", rest: "\nBody\n\nBREAKING CHANGE #123\n", want: false},
		{name: "space before colon is not a footer", rest: "\nBody\n\nBREAKING CHANGE : description\n", want: false},
		{name: "ordinary trailers only", rest: "\nBody\n\nReviewed-by: Z\nRefs: #123\n", want: false},
		{name: "ordinary hash trailer only", rest: "\nBody\n\nFix #42\n", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := hasBreakingFooter(tt.rest); got != tt.want {
				t.Fatalf("hasBreakingFooter(%q) = %v, want %v", tt.rest, got, tt.want)
			}
		})
	}
}

func TestValidFooterToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		token string
		want  bool
	}{
		{token: "", want: false},
		{token: "Reviewed-by", want: true},
		{token: "BREAKING-CHANGE", want: true},
		{token: "Fix", want: true},
		{token: "has space", want: false},
		{token: "has\ttab", want: false},
		{token: "has\x7fdelete", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.token, func(t *testing.T) {
			t.Parallel()

			if got := validFooterToken(tt.token); got != tt.want {
				t.Fatalf("validFooterToken(%q) = %v, want %v", tt.token, got, tt.want)
			}
		})
	}
}

func TestRangeWalksRealHistory(t *testing.T) {
	t.Parallel()

	dir, repo := newTestRepo(t)
	ctx := context.Background()

	c1 := commitMessage(t, dir, "feat: one\n")
	c2 := commitMessage(t, dir, "fix(core)!: two\n\nbreaking body text\n")
	c3 := commitMessage(t, dir, "chore: three\n")
	runGit(t, dir, "tag", "v1.0.0", c2)

	all, err := Range(ctx, repo, "", "HEAD")
	if err != nil {
		t.Fatalf("Range(all) returned error: %v", err)
	}
	wantOIDs := []string{c3, c2, c1}
	if len(all) != len(wantOIDs) {
		t.Fatalf("Range(all) returned %d commits, want %d", len(all), len(wantOIDs))
	}
	for i, want := range wantOIDs {
		if all[i].OID != want {
			t.Fatalf("Range(all)[%d].OID = %q, want %q", i, all[i].OID, want)
		}
	}
	if all[1].Type != "fix" || all[1].Scope != "core" || !all[1].Breaking {
		t.Fatalf("Range(all)[1] = %#v, want breaking fix(core)", all[1])
	}
	if all[1].Subject != "two" {
		t.Fatalf("Range(all)[1].Subject = %q, want %q", all[1].Subject, "two")
	}
	if all[1].Body != "breaking body text" {
		t.Fatalf("Range(all)[1].Body = %q, want %q", all[1].Body, "breaking body text")
	}
	if all[0].Type != "chore" || all[0].Breaking {
		t.Fatalf("Range(all)[0] = %#v, want non-breaking chore", all[0])
	}

	afterC1, err := Range(ctx, repo, c1, "HEAD")
	if err != nil {
		t.Fatalf("Range(afterC1) returned error: %v", err)
	}
	if len(afterC1) != 2 || afterC1[0].OID != c3 || afterC1[1].OID != c2 {
		t.Fatalf("Range(afterC1) = %#v, want [%s %s]", afterC1, c3, c2)
	}

	afterTag, err := Range(ctx, repo, "v1.0.0", c3)
	if err != nil {
		t.Fatalf("Range(afterTag) returned error: %v", err)
	}
	if len(afterTag) != 1 || afterTag[0].OID != c3 {
		t.Fatalf("Range(afterTag) = %#v, want [%s]", afterTag, c3)
	}

	empty, err := Range(ctx, repo, c3, "HEAD")
	if err != nil {
		t.Fatalf("Range(empty) returned error: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("Range(empty) returned %d commits, want 0", len(empty))
	}
}

func TestRangeRejectsArgumentInjection(t *testing.T) {
	t.Parallel()

	_, repo := newTestRepo(t)
	ctx := context.Background()

	tests := []struct {
		name string
		from string
		to   string
	}{
		{name: "from option", from: "--all", to: "HEAD"},
		{name: "to option", to: "--all"},
		{name: "from short option", from: "-n1", to: "HEAD"},
		{name: "to short option", to: "-n1"},
		{name: "empty to", from: "HEAD"},
		{name: "nul from", from: "HEAD\x00", to: "HEAD"},
		{name: "newline to", to: "HEAD\n"},
		{name: "carriage return from", from: "HEAD\r", to: "HEAD"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if commits, err := Range(ctx, repo, tt.from, tt.to); err == nil {
				t.Fatalf("Range(%q, %q) = %#v, want error", tt.from, tt.to, commits)
			}
		})
	}
}

func TestInfer(t *testing.T) {
	t.Parallel()

	increments := map[string]string{
		"feat":     "minor",
		"fix":      "patch",
		"perf":     "patch",
		"refactor": "none",
		"chore":    "none",
	}

	tests := []struct {
		name           string
		commits        []Commit
		increments     map[string]string
		breakingChange string
		want           string
		wantErr        error
	}{
		{name: "no commits", increments: increments, breakingChange: "major", wantErr: ErrNoChanges},
		{name: "empty type", commits: []Commit{{}}, increments: increments, breakingChange: "major", wantErr: ErrNoChanges},
		{name: "chore only", commits: []Commit{{Type: "chore"}}, increments: increments, breakingChange: "major", wantErr: ErrNoChanges},
		{name: "refactor only", commits: []Commit{{Type: "refactor"}}, increments: increments, breakingChange: "major", wantErr: ErrNoChanges},
		{name: "fix is patch", commits: []Commit{{Type: "fix"}}, increments: increments, breakingChange: "major", want: "patch"},
		{name: "perf is patch", commits: []Commit{{Type: "perf"}}, increments: increments, breakingChange: "major", want: "patch"},
		{name: "feat is minor", commits: []Commit{{Type: "feat"}}, increments: increments, breakingChange: "major", want: "minor"},
		{name: "mixed history uses strongest", commits: []Commit{{Type: "fix"}, {Type: "feat"}, {Type: "perf"}, {Type: "chore"}}, increments: increments, breakingChange: "major", want: "minor"},
		{name: "breaking marker is major", commits: []Commit{{Type: "feat", Breaking: true}}, increments: increments, breakingChange: "major", want: "major"},
		{name: "breaking footer is major", commits: []Commit{{Type: "fix", Breaking: true}}, increments: increments, breakingChange: "major", want: "major"},
		{name: "configured breaking increment wins over type", commits: []Commit{{Type: "feat", Breaking: true}}, increments: increments, breakingChange: "patch", want: "patch"},
		{name: "breaking can raise a fix to minor", commits: []Commit{{Type: "fix", Breaking: true}}, increments: increments, breakingChange: "minor", want: "minor"},
		{name: "breaking none means no change", commits: []Commit{{Type: "fix", Breaking: true}}, increments: increments, breakingChange: "none", wantErr: ErrNoChanges},
		{name: "empty breaking increment means no change", commits: []Commit{{Type: "feat", Breaking: true}}, increments: increments, breakingChange: "", wantErr: ErrNoChanges},
		{name: "type is case insensitive", commits: []Commit{{Type: "FEAT"}}, increments: increments, breakingChange: "major", want: "minor"},
		{name: "map key is case insensitive", commits: []Commit{{Type: "feat"}}, increments: map[string]string{"Feat": "major"}, breakingChange: "major", want: "major"},
		{name: "nil increments with breaking", increments: nil, commits: []Commit{{Type: "feat", Breaking: true}}, breakingChange: "major", want: "major"},
		{name: "unconfigured type means no change", commits: []Commit{{Type: "docs"}}, increments: increments, breakingChange: "major", wantErr: ErrNoChanges},
		{name: "unused invalid increment is ignored", commits: []Commit{{Type: "docs"}}, increments: map[string]string{"feat": "huge"}, breakingChange: "major", wantErr: ErrNoChanges},
		{name: "used invalid increment is an error", commits: []Commit{{Type: "feat"}}, increments: map[string]string{"feat": "huge"}, breakingChange: "major", wantErr: errInvalidIncrement},
		{name: "used invalid breaking increment is an error", commits: []Commit{{Type: "fix", Breaking: true}}, increments: increments, breakingChange: "huge", wantErr: errInvalidIncrement},
		{name: "unused invalid breaking increment is ignored", commits: []Commit{{Type: "fix"}}, increments: increments, breakingChange: "huge", want: "patch"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := Infer(tt.commits, tt.increments, tt.breakingChange)
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("Infer() = %q, want error %v", got, tt.wantErr)
				}
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Infer() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Infer() returned error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("Infer() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHead(t *testing.T) {
	t.Parallel()

	t.Run("unborn repository", func(t *testing.T) {
		t.Parallel()

		_, repo := newTestRepo(t)
		head, err := Head(context.Background(), repo)
		if err != nil {
			t.Fatalf("Head() returned error: %v", err)
		}
		if head != "" {
			t.Fatalf("Head() = %q, want empty", head)
		}
	})

	t.Run("existing repository", func(t *testing.T) {
		t.Parallel()

		dir, repo := newTestRepo(t)
		want := commitMessage(t, dir, "feat: one\n")
		head, err := Head(context.Background(), repo)
		if err != nil {
			t.Fatalf("Head() returned error: %v", err)
		}
		if head != want {
			t.Fatalf("Head() = %q, want %q", head, want)
		}
	})

	t.Run("deleted branch ref is unborn", func(t *testing.T) {
		t.Parallel()

		dir, repo := newTestRepo(t)
		commitMessage(t, dir, "feat: one\n")
		runGit(t, dir, "update-ref", "-d", "refs/heads/main")
		head, err := Head(context.Background(), repo)
		if err != nil {
			t.Fatalf("Head() returned error: %v", err)
		}
		if head != "" {
			t.Fatalf("Head() = %q, want empty", head)
		}
	})

	t.Run("garbage HEAD is malformed", func(t *testing.T) {
		t.Parallel()

		_, repo := newTestRepo(t)
		writeFile(t, filepath.Join(repo.GitDir, "HEAD"), "garbage\n")
		if _, err := Head(context.Background(), repo); err == nil {
			t.Fatal("Head() = nil error, want malformed repository error")
		}
	})

	t.Run("missing HEAD is malformed", func(t *testing.T) {
		t.Parallel()

		_, repo := newTestRepo(t)
		if err := os.Remove(filepath.Join(repo.GitDir, "HEAD")); err != nil {
			t.Fatalf("remove HEAD: %v", err)
		}
		if _, err := Head(context.Background(), repo); err == nil {
			t.Fatal("Head() = nil error, want malformed repository error")
		}
	})

	t.Run("detached missing commit is malformed", func(t *testing.T) {
		t.Parallel()

		dir, repo := newTestRepo(t)
		oid := commitMessage(t, dir, "feat: one\n")
		writeFile(t, filepath.Join(repo.GitDir, "HEAD"), strings.Repeat("0", len(oid))+"\n")
		if _, err := Head(context.Background(), repo); err == nil {
			t.Fatal("Head() = nil error, want malformed repository error")
		}
	})

	t.Run("corrupt branch ref is malformed", func(t *testing.T) {
		t.Parallel()

		dir, repo := newTestRepo(t)
		commitMessage(t, dir, "feat: one\n")
		branch := strings.TrimSpace(runGit(t, dir, "symbolic-ref", "--short", "HEAD"))
		writeFile(t, filepath.Join(repo.GitDir, "refs", "heads", branch), "not-an-oid\n")
		if _, err := Head(context.Background(), repo); err == nil {
			t.Fatal("Head() = nil error, want malformed repository error")
		}
	})
}

func TestLatestTagSelectsHighestReachableSemver(t *testing.T) {
	t.Parallel()

	dir, repo := newTestRepo(t)
	ctx := context.Background()

	c1 := commitMessage(t, dir, "feat: one\n")
	runGit(t, dir, "tag", "v1.0.0", c1)

	c2 := commitMessage(t, dir, "fix: two\n")
	runGit(t, dir, "tag", "-a", "v1.1.0", "-m", "one one", c2)
	runGit(t, dir, "tag", "-a", "v1.2.0", "-m", "one two", c2)
	runGit(t, dir, "tag", "-a", "v1.9.0", "-m", "nested", "v1.1.0")
	runGit(t, dir, "tag", "v1.10.0-beta.1", c2)

	runGit(t, dir, "switch", "-q", "-c", "side")
	side := commitMessage(t, dir, "feat: side\n")
	runGit(t, dir, "tag", "-a", "v2.0.0", "-m", "side two", side)
	runGit(t, dir, "tag", "2.0.0", side)
	runGit(t, dir, "switch", "-q", "main")

	c3 := commitMessage(t, dir, "feat: three\n")
	runGit(t, dir, "tag", "-a", "v1.10.0", "-m", "one ten", c3)
	runGit(t, dir, "tag", "v1.3.0", strings.TrimSpace(runGit(t, dir, "rev-parse", c3+"^{tree}")))
	runGit(t, dir, "tag", "release-1.4.0", c3)
	runGit(t, dir, "tag", "vnot-semver", c3)
	runGit(t, dir, "tag", "1.4.0", c2)

	tag, ok, err := LatestTag(ctx, repo, "HEAD", "v")
	if err != nil {
		t.Fatalf("LatestTag(v) returned error: %v", err)
	}
	if !ok {
		t.Fatal("LatestTag(v) ok = false, want true")
	}
	if tag.Name != "v1.10.0" {
		t.Fatalf("LatestTag(v).Name = %q, want %q", tag.Name, "v1.10.0")
	}
	if tag.Commit != c3 {
		t.Fatalf("LatestTag(v).Commit = %q, want %q", tag.Commit, c3)
	}
	if got := tag.Version.String(); got != "1.10.0" {
		t.Fatalf("LatestTag(v).Version = %q, want %q", got, "1.10.0")
	}

	tag, ok, err = LatestTag(ctx, repo, "HEAD", "release-")
	if err != nil {
		t.Fatalf("LatestTag(release-) returned error: %v", err)
	}
	if !ok || tag.Name != "release-1.4.0" || tag.Version.String() != "1.4.0" || tag.Commit != c3 {
		t.Fatalf("LatestTag(release-) = %#v, %v; want release-1.4.0 at %s", tag, ok, c3)
	}

	tag, ok, err = LatestTag(ctx, repo, "HEAD", "")
	if err != nil {
		t.Fatalf("LatestTag(bare) returned error: %v", err)
	}
	if !ok || tag.Name != "1.4.0" || tag.Version.String() != "1.4.0" || tag.Commit != c2 {
		t.Fatalf("LatestTag(bare) = %#v, %v; want 1.4.0 at %s", tag, ok, c2)
	}

	tag, ok, err = LatestTag(ctx, repo, side, "v")
	if err != nil {
		t.Fatalf("LatestTag(side) returned error: %v", err)
	}
	if !ok || tag.Name != "v2.0.0" || tag.Commit != side {
		t.Fatalf("LatestTag(side) = %#v, %v; want v2.0.0 at %s", tag, ok, side)
	}
}

func TestLatestTagPeelsAnnotatedTags(t *testing.T) {
	t.Parallel()

	dir, repo := newTestRepo(t)
	commitOID := commitMessage(t, dir, "feat: one\n")
	runGit(t, dir, "tag", "-a", "v1.0.0", "-m", "annotated", commitOID)
	tagObjectOID := strings.TrimSpace(runGit(t, dir, "rev-parse", "v1.0.0"))
	if tagObjectOID == commitOID {
		t.Fatal("test fixture did not create a tag object")
	}

	tag, ok, err := LatestTag(context.Background(), repo, "HEAD", "v")
	if err != nil {
		t.Fatalf("LatestTag() returned error: %v", err)
	}
	if !ok {
		t.Fatal("LatestTag() ok = false, want true")
	}
	if tag.Commit != commitOID {
		t.Fatalf("LatestTag().Commit = %q, want peeled commit %q", tag.Commit, commitOID)
	}
	if tag.Commit == tagObjectOID {
		t.Fatalf("LatestTag().Commit = %q, want peeled commit not tag object", tag.Commit)
	}
}

func TestLatestTagNoMatch(t *testing.T) {
	t.Parallel()

	dir, repo := newTestRepo(t)
	ctx := context.Background()

	if _, ok, err := LatestTag(ctx, repo, "HEAD", "v"); err != nil || ok {
		t.Fatalf("LatestTag(empty repo) = ok %v, err %v; want false, nil", ok, err)
	}

	c1 := commitMessage(t, dir, "feat: one\n")
	runGit(t, dir, "tag", "release-1.0.0", c1)
	runGit(t, dir, "tag", "vnot-semver", c1)

	if _, ok, err := LatestTag(ctx, repo, "HEAD", "v"); err != nil || ok {
		t.Fatalf("LatestTag(no match) = ok %v, err %v; want false, nil", ok, err)
	}

	if _, ok, err := LatestTag(ctx, repo, "", "v"); err != nil || ok {
		t.Fatalf("LatestTag(empty head) = ok %v, err %v; want false, nil", ok, err)
	}
}

func TestLatestTagRejectsArgumentInjection(t *testing.T) {
	t.Parallel()

	dir, repo := newTestRepo(t)
	commitMessage(t, dir, "feat: one\n")
	ctx := context.Background()

	for _, head := range []string{"-n1", "--all", "HEAD\n", "HEAD\x00", "HEAD\r"} {
		if _, _, err := LatestTag(ctx, repo, head, "v"); err == nil {
			t.Fatalf("LatestTag(head=%q) = nil error, want rejection", head)
		}
	}
}

func TestLatestTagMalformedRepositoryReturnsError(t *testing.T) {
	t.Parallel()

	dir, repo := newTestRepo(t)
	commitMessage(t, dir, "feat: one\n")
	writeFile(t, filepath.Join(repo.GitDir, "HEAD"), "garbage\n")

	if _, _, err := LatestTag(context.Background(), repo, "HEAD", "v"); err == nil {
		t.Fatal("LatestTag() = nil error, want malformed repository error")
	}
}

func TestRangeGitFailure(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")
	fail := stubRunner{run: func(context.Context, ...string) ([]byte, error) {
		return nil, boom
	}}

	if _, err := rangeCommits(context.Background(), fail, "", "HEAD"); !errors.Is(err, boom) {
		t.Fatalf("rangeCommits() error = %v, want %v", err, boom)
	}
}

func TestParseLog(t *testing.T) {
	t.Parallel()

	oid1 := strings.Repeat("1", 40)
	oid2 := strings.Repeat("2", 40)

	tests := []struct {
		name    string
		out     []byte
		want    []Commit
		wantErr bool
	}{
		{name: "empty output", out: nil, want: []Commit{}},
		{
			name: "one commit",
			out:  []byte(oid1 + "\x00feat: one\n\x00"),
			want: []Commit{{OID: oid1, Subject: "one", Type: "feat"}},
		},
		{
			name: "two commits",
			out:  []byte(oid1 + "\x00fix: one\n\x00" + oid2 + "\x00feat: two\n\x00"),
			want: []Commit{{OID: oid1, Subject: "one", Type: "fix"}, {OID: oid2, Subject: "two", Type: "feat"}},
		},
		{name: "missing trailing separator", out: []byte(oid1 + "\x00feat: one"), wantErr: true},
		{name: "missing record separator", out: []byte(oid1 + "\x00feat: one\x00" + oid2), wantErr: true},
		{name: "invalid object id", out: []byte("nope\x00feat: one\x00"), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseLog(tt.out)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseLog() = %#v, want error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseLog() returned error: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("parseLog() returned %d commits, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("parseLog()[%d] = %#v, want %#v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestParseOIDAndRefName(t *testing.T) {
	t.Parallel()

	valid := strings.Repeat("a", 40)
	if got, err := parseOID([]byte(valid + "\n")); err != nil || got != valid {
		t.Fatalf("parseOID(valid) = %q, %v", got, err)
	}
	if _, err := parseOID([]byte("not-an-oid\n")); err == nil {
		t.Fatal("parseOID(invalid) = nil error")
	}

	if got, err := parseRefName([]byte("refs/heads/main\n")); err != nil || got != "refs/heads/main" {
		t.Fatalf("parseRefName(valid) = %q, %v", got, err)
	}
	for _, input := range []string{"", "bad ref\n", "refs/heads/main\x00\n"} {
		if _, err := parseRefName([]byte(input)); err == nil {
			t.Fatalf("parseRefName(%q) = nil error", input)
		}
	}
}

func TestValidOID(t *testing.T) {
	t.Parallel()

	valid := []string{strings.Repeat("a", 40), strings.Repeat("F", 64)}
	for _, oid := range valid {
		if !validOID(oid) {
			t.Fatalf("validOID(%q) = false, want true", oid)
		}
	}
	for _, oid := range []string{"", strings.Repeat("a", 39), strings.Repeat("a", 41), strings.Repeat("g", 40), strings.Repeat("-", 40)} {
		if validOID(oid) {
			t.Fatalf("validOID(%q) = true, want false", oid)
		}
	}
}

func TestValidScope(t *testing.T) {
	t.Parallel()

	for _, scope := range []string{"core", "api/v2", "x-y_z"} {
		if !validScope(scope) {
			t.Fatalf("validScope(%q) = false, want true", scope)
		}
	}
	for _, scope := range []string{"", "a b", "a\tb", "a\x01b", "a(b"} {
		if validScope(scope) {
			t.Fatalf("validScope(%q) = true, want false", scope)
		}
	}
}

func TestReadHeadFailurePaths(t *testing.T) {
	t.Parallel()

	exit1 := &execx.ExitError{Code: 1}
	exit128 := &execx.ExitError{Code: 128}
	validRef := []byte("refs/heads/main\n")

	tests := []struct {
		name    string
		results map[string]stubResult
	}{
		{
			name:    "rev-parse returns malformed output",
			results: map[string]stubResult{"rev-parse": {out: []byte("garbage\n")}},
		},
		{
			name:    "rev-parse fails hard",
			results: map[string]stubResult{"rev-parse": {err: exit128}},
		},
		{
			name: "symbolic-ref returns malformed ref",
			results: map[string]stubResult{
				"rev-parse":    {err: exit1},
				"symbolic-ref": {out: []byte("bad ref\n")},
			},
		},
		{
			name: "symbolic-ref fails with a non-1 status",
			results: map[string]stubResult{
				"rev-parse":    {err: exit1},
				"symbolic-ref": {err: exit128},
			},
		},
		{
			name: "symbolic-ref reports a detached HEAD",
			results: map[string]stubResult{
				"rev-parse":    {err: exit1},
				"symbolic-ref": {err: exit1},
			},
		},
		{
			name: "show-ref fails with a non-1 status",
			results: map[string]stubResult{
				"rev-parse":    {err: exit1},
				"symbolic-ref": {out: validRef},
				"show-ref":     {err: exit128},
			},
		},
		{
			name: "ref exists but does not resolve",
			results: map[string]stubResult{
				"rev-parse":    {err: exit1},
				"symbolic-ref": {out: validRef},
				"show-ref":     {out: nil},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if oid, err := readHead(context.Background(), resultRunner(tt.results)); err == nil {
				t.Fatalf("readHead() = %q, nil; want error", oid)
			}
		})
	}
}

func TestResolveHeadFailurePaths(t *testing.T) {
	t.Parallel()

	exit1 := &execx.ExitError{Code: 1}
	exit128 := &execx.ExitError{Code: 128}
	validOIDText := strings.Repeat("a", 40)

	t.Run("malformed resolved output", func(t *testing.T) {
		t.Parallel()

		runner := resultRunner(map[string]stubResult{"rev-parse": {out: []byte("garbage\n")}})
		if _, _, err := resolveHead(context.Background(), runner, "main"); err == nil {
			t.Fatal("resolveHead() = nil error, want malformed output error")
		}
	})

	t.Run("hard failure", func(t *testing.T) {
		t.Parallel()

		runner := resultRunner(map[string]stubResult{"rev-parse": {err: exit128}})
		if _, _, err := resolveHead(context.Background(), runner, "HEAD"); err == nil {
			t.Fatal("resolveHead() = nil error, want error")
		}
	})

	t.Run("non-HEAD missing revision", func(t *testing.T) {
		t.Parallel()

		runner := resultRunner(map[string]stubResult{"rev-parse": {err: exit1}})
		if _, _, err := resolveHead(context.Background(), runner, "main"); err == nil {
			t.Fatal("resolveHead() = nil error, want error")
		}
	})

	t.Run("HEAD with malformed repository", func(t *testing.T) {
		t.Parallel()

		runner := stubRunner{run: func(_ context.Context, argv ...string) ([]byte, error) {
			switch argv[0] {
			case "rev-parse":
				return nil, exit1
			case "symbolic-ref":
				return nil, exit128
			default:
				return nil, errors.New("unexpected command")
			}
		}}
		if _, _, err := resolveHead(context.Background(), runner, "HEAD"); err == nil {
			t.Fatal("resolveHead() = nil error, want malformed repository error")
		}
	})

	t.Run("HEAD in unborn repository", func(t *testing.T) {
		t.Parallel()

		calls := 0
		runner := stubRunner{run: func(_ context.Context, argv ...string) ([]byte, error) {
			switch argv[0] {
			case "rev-parse":
				calls++
				if calls == 1 {
					return nil, exit1
				}
				return nil, exit1
			case "symbolic-ref":
				return []byte("refs/heads/main\n"), nil
			case "show-ref":
				return nil, exit1
			default:
				return nil, errors.New("unexpected command")
			}
		}}
		got, unborn, err := resolveHead(context.Background(), runner, "HEAD")
		if err != nil || !unborn || got != "" {
			t.Fatalf("resolveHead() = %q, %v, %v; want \"\", true, nil", got, unborn, err)
		}
	})

	t.Run("resolved commit", func(t *testing.T) {
		t.Parallel()

		runner := resultRunner(map[string]stubResult{"rev-parse": {out: []byte(validOIDText + "\n")}})
		got, unborn, err := resolveHead(context.Background(), runner, "HEAD")
		if err != nil || unborn || got != validOIDText {
			t.Fatalf("resolveHead() = %q, %v, %v; want %q, false, nil", got, unborn, err, validOIDText)
		}
	})
}

func TestLatestTagPlumbingFailure(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")
	commit := strings.Repeat("a", 40)
	runner := stubRunner{run: func(_ context.Context, argv ...string) ([]byte, error) {
		switch argv[0] {
		case "rev-parse":
			return []byte(commit + "\n"), nil
		case "for-each-ref":
			return nil, boom
		default:
			return nil, errors.New("unexpected command")
		}
	}}

	if _, _, err := latestTag(context.Background(), runner, "HEAD", "v"); !errors.Is(err, boom) {
		t.Fatalf("latestTag() error = %v, want %v", err, boom)
	}
}

func TestSelectLatestTag(t *testing.T) {
	t.Parallel()

	commitA := strings.Repeat("a", 40)
	commitB := strings.Repeat("b", 40)
	commitC := strings.Repeat("c", 40)

	tests := []struct {
		name      string
		lines     []tagLine
		prefix    string
		want      Tag
		wantFound bool
		wantErr   bool
	}{
		{name: "empty", prefix: "v"},
		{
			name:      "lightweight tag",
			lines:     []tagLine{{tag: "v1.2.3", objectType: "commit", objectOID: commitA}},
			prefix:    "v",
			want:      Tag{Name: "v1.2.3", Commit: commitA, Version: mustParseVersion(t, "1.2.3")},
			wantFound: true,
		},
		{
			name: "annotated tag is peeled",
			lines: []tagLine{{
				tag: "v1.2.3", objectType: "tag", objectOID: strings.Repeat("f", 40),
				peeledType: "commit", peeledOID: commitA,
			}},
			prefix:    "v",
			want:      Tag{Name: "v1.2.3", Commit: commitA, Version: mustParseVersion(t, "1.2.3")},
			wantFound: true,
		},
		{
			name:   "tag to tree is ignored",
			lines:  []tagLine{{tag: "v9.0.0", objectType: "tag", objectOID: strings.Repeat("f", 40), peeledType: "tree", peeledOID: strings.Repeat("d", 40)}},
			prefix: "v",
		},
		{
			name:   "tag to blob is ignored",
			lines:  []tagLine{{tag: "v9.0.0", objectType: "blob", objectOID: strings.Repeat("d", 40)}},
			prefix: "v",
		},
		{
			name:      "highest version wins",
			lines:     []tagLine{{tag: "v1.9.0", objectType: "commit", objectOID: commitA}, {tag: "v1.10.0", objectType: "commit", objectOID: commitB}},
			prefix:    "v",
			want:      Tag{Name: "v1.10.0", Commit: commitB, Version: mustParseVersion(t, "1.10.0")},
			wantFound: true,
		},
		{
			name:      "stable beats prerelease",
			lines:     []tagLine{{tag: "v2.0.0-rc.1", objectType: "commit", objectOID: commitA}, {tag: "v1.0.0", objectType: "commit", objectOID: commitB}},
			prefix:    "v",
			want:      Tag{Name: "v2.0.0-rc.1", Commit: commitA, Version: mustParseVersion(t, "2.0.0-rc.1")},
			wantFound: true,
		},
		{
			name:      "first name wins a precedence tie",
			lines:     []tagLine{{tag: "v1.0.0", objectType: "commit", objectOID: commitA}, {tag: "v1.0.0+meta", objectType: "commit", objectOID: commitB}},
			prefix:    "v",
			want:      Tag{Name: "v1.0.0", Commit: commitA, Version: mustParseVersion(t, "1.0.0")},
			wantFound: true,
		},
		{
			name:   "prefix mismatch",
			lines:  []tagLine{{tag: "release-1.0.0", objectType: "commit", objectOID: commitC}},
			prefix: "v",
		},
		{
			name:   "invalid semver",
			lines:  []tagLine{{tag: "v1.0", objectType: "commit", objectOID: commitC}},
			prefix: "v",
		},
		{
			name:    "malformed field count",
			lines:   []tagLine{{raw: "refs/tags/v1.0.0\x00commit"}},
			prefix:  "v",
			wantErr: true,
		},
		{
			name:    "malformed ref name",
			lines:   []tagLine{{raw: "heads/v1.0.0\x00commit\x00" + commitA + "\x00\x00"}},
			prefix:  "v",
			wantErr: true,
		},
		{
			name:    "malformed commit id",
			lines:   []tagLine{{tag: "v1.0.0", objectType: "commit", objectOID: "not-an-oid"}},
			prefix:  "v",
			wantErr: true,
		},
		{
			name:      "crlf output",
			lines:     []tagLine{{tag: "v1.2.3", objectType: "commit", objectOID: commitA, crlf: true}},
			prefix:    "v",
			want:      Tag{Name: "v1.2.3", Commit: commitA, Version: mustParseVersion(t, "1.2.3")},
			wantFound: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			out := buildTagOutput(tt.lines)
			got, found, err := selectLatestTag(out, tt.prefix)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("selectLatestTag() = %#v, %v; want error", got, found)
				}
				return
			}
			if err != nil {
				t.Fatalf("selectLatestTag() returned error: %v", err)
			}
			if found != tt.wantFound || !equalTag(got, tt.want) {
				t.Fatalf("selectLatestTag() = %#v, %v; want %#v, %v", got, found, tt.want, tt.wantFound)
			}
		})
	}
}

type stubResult struct {
	out []byte
	err error
}

type stubRunner struct {
	run func(context.Context, ...string) ([]byte, error)
}

func (s stubRunner) Run(ctx context.Context, argv ...string) ([]byte, error) {
	return s.run(ctx, argv...)
}

func resultRunner(results map[string]stubResult) stubRunner {
	return stubRunner{run: func(_ context.Context, argv ...string) ([]byte, error) {
		result, ok := results[argv[0]]
		if !ok {
			return nil, errors.New("unexpected command " + argv[0])
		}
		return result.out, result.err
	}}
}

type tagLine struct {
	tag        string
	raw        string
	objectType string
	objectOID  string
	peeledType string
	peeledOID  string
	crlf       bool
}

func buildTagOutput(lines []tagLine) []byte {
	var builder strings.Builder
	for _, line := range lines {
		if line.raw != "" {
			builder.WriteString(line.raw)
		} else {
			builder.WriteString("refs/tags/" + line.tag)
			builder.WriteByte(0)
			builder.WriteString(line.objectType)
			builder.WriteByte(0)
			builder.WriteString(line.objectOID)
			builder.WriteByte(0)
			builder.WriteString(line.peeledType)
			builder.WriteByte(0)
			builder.WriteString(line.peeledOID)
		}
		if line.crlf {
			builder.WriteString("\r\n")
		} else {
			builder.WriteByte('\n')
		}
	}
	return []byte(builder.String())
}

func equalTag(a, b Tag) bool {
	return a.Name == b.Name && a.Commit == b.Commit && a.Version.String() == b.Version.String()
}

func mustParseVersion(t *testing.T, version string) semver.Version {
	t.Helper()

	parsed, err := semver.Parse(version)
	if err != nil {
		t.Fatalf("semver.Parse(%q): %v", version, err)
	}
	return parsed
}

func newTestRepo(t *testing.T) (string, gitx.Repository) {
	t.Helper()

	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "commit.gpgsign", "false")
	runGit(t, dir, "config", "tag.gpgsign", "false")
	runGit(t, dir, "config", "user.name", "Test Author")
	runGit(t, dir, "config", "user.email", "test@example.com")

	repo, err := gitx.Discover(context.Background(), dir)
	if err != nil {
		t.Fatalf("gitx.Discover(%q): %v", dir, err)
	}
	return dir, repo
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()

	command := gitCommand(t, dir, args...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}

func commitMessage(t *testing.T, dir, message string) string {
	t.Helper()

	command := gitCommand(t, dir, "commit", "--allow-empty", "--cleanup=verbatim", "-F", "-")
	command.Stdin = strings.NewReader(message)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git commit: %v\n%s", err, output)
	}
	return strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
}

func gitCommand(t *testing.T, dir string, args ...string) *exec.Cmd {
	t.Helper()

	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Test Author",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test Author",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"LC_ALL=C",
	)
	return command
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}
