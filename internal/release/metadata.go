// Package release produces the release metadata contract and, starting with
// later release tasks, the local release transaction.
package release

import (
	"encoding/json"
	"io"
)

// Metadata is the nine-key release metadata document described by
// outelier.md §5.2. Pointer fields render as null when absent.
type Metadata struct {
	SchemaVersion   int     `json:"schema_version"`
	Version         string  `json:"version"`
	Tag             string  `json:"tag"`
	PreviousVersion *string `json:"previous_version"`
	Increment       string  `json:"increment"`
	Channel         *string `json:"channel"`
	Prerelease      bool    `json:"prerelease"`
	Commit          *string `json:"commit"`
	Changelog       string  `json:"changelog"`
}

// RenderPlanMetadata emits plan metadata as exactly one newline-terminated JSON
// value. A plan has no commit yet, so commit is always null.
func RenderPlanMetadata(out io.Writer, metadata Metadata) error {
	metadata.Commit = nil
	return write(out, metadata)
}

// RenderMetadata emits verified release metadata as exactly one
// newline-terminated JSON value.
func RenderMetadata(out io.Writer, metadata Metadata) error {
	return write(out, metadata)
}

func write(out io.Writer, metadata Metadata) error {
	return json.NewEncoder(out).Encode(metadata)
}
