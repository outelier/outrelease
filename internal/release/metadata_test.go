package release

import (
	"errors"
	"strings"
	"testing"
)

func TestRenderPlanMetadataExactGolden(t *testing.T) {
	t.Parallel()

	previous := "1.0.0"
	commit := "0123456789abcdef0123456789abcdef01234567"
	metadata := Metadata{
		SchemaVersion:   1,
		Version:         "1.1.0",
		Tag:             "v1.1.0",
		PreviousVersion: &previous,
		Increment:       "minor",
		Channel:         nil,
		Prerelease:      false,
		Commit:          &commit,
		Changelog:       "CHANGELOG.md",
	}

	var out strings.Builder
	if err := RenderPlanMetadata(&out, metadata); err != nil {
		t.Fatal(err)
	}

	const want = `{"schema_version":1,"version":"1.1.0","tag":"v1.1.0","previous_version":"1.0.0","increment":"minor","channel":null,"prerelease":false,"commit":null,"changelog":"CHANGELOG.md"}` + "\n"
	if got := out.String(); got != want {
		t.Fatalf("RenderPlanMetadata() = %q, want %q", got, want)
	}
	if metadata.Commit == nil {
		t.Fatal("RenderPlanMetadata mutated the caller's commit")
	}
}

func TestRenderMetadataEmitsCommitAndOneValue(t *testing.T) {
	t.Parallel()

	channel := "rc"
	commit := "0123456789abcdef0123456789abcdef01234567"
	metadata := Metadata{
		SchemaVersion: 1,
		Version:       "2.0.0-rc.1",
		Tag:           "v2.0.0-rc.1",
		Increment:     "prerelease",
		Channel:       &channel,
		Prerelease:    true,
		Commit:        &commit,
		Changelog:     "CHANGELOG.rc.md",
	}

	var out strings.Builder
	if err := RenderMetadata(&out, metadata); err != nil {
		t.Fatal(err)
	}

	const want = `{"schema_version":1,"version":"2.0.0-rc.1","tag":"v2.0.0-rc.1","previous_version":null,"increment":"prerelease","channel":"rc","prerelease":true,"commit":"0123456789abcdef0123456789abcdef01234567","changelog":"CHANGELOG.rc.md"}` + "\n"
	if got := out.String(); got != want {
		t.Fatalf("RenderMetadata() = %q, want %q", got, want)
	}
}

func TestRenderMetadataReportsWriteFailure(t *testing.T) {
	t.Parallel()

	errWrite := errors.New("write failed")
	if err := RenderPlanMetadata(failWriter{err: errWrite}, Metadata{}); !errors.Is(err, errWrite) {
		t.Fatalf("RenderPlanMetadata() error = %v, want %v", err, errWrite)
	}
	if err := RenderMetadata(failWriter{err: errWrite}, Metadata{}); !errors.Is(err, errWrite) {
		t.Fatalf("RenderMetadata() error = %v, want %v", err, errWrite)
	}
}

type failWriter struct {
	err error
}

func (w failWriter) Write([]byte) (int, error) { return 0, w.err }
