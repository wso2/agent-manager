// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package gwsvc

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Gateway statuses carried by an imported artifact.
const (
	ImportStatusDeployed   = "deployed"
	ImportStatusPending    = "pending"
	ImportStatusFailed     = "failed"
	ImportStatusUndeployed = "undeployed"
)

// ImportOrigin is the origin reported for every imported artifact.
const ImportOrigin = "gateway_api"

const (
	// MaxImportItems caps the artifacts in one archive.
	MaxImportItems = 100_000
	// MaxImportEntryBytes caps the uncompressed size of artifacts.json, as API Platform does.
	MaxImportEntryBytes = 64 << 20

	importArchiveEntry = "artifacts.json"
)

// ErrImportArchive marks an archive that cannot be decoded; the reason is wrapped.
var ErrImportArchive = errors.New("invalid artifacts archive")

// ImportArtifactRequest is one artifact the gateway created itself.
type ImportArtifactRequest struct {
	DPID          string          `json:"dpid"`
	Configuration json.RawMessage `json:"configuration"`
	Status        string          `json:"status"`
	CreatedAt     time.Time       `json:"createdAt"`
	UpdatedAt     time.Time       `json:"updatedAt"`
	DeployedAt    *time.Time      `json:"deployedAt,omitempty"`
	// Properties stay raw, so a large value costs no more than its bytes; each is decoded where it is read.
	Properties map[string]json.RawMessage `json:"properties,omitempty"`
}

// ImportArtifactResult is the outcome for one imported artifact.
type ImportArtifactResult struct {
	ID     string `json:"id,omitempty"`
	Status string `json:"status"`
	Origin string `json:"origin"`
	Error  string `json:"error,omitempty"`
}

// ImportArtifactsResponse is the per-batch response returned to the gateway.
type ImportArtifactsResponse struct {
	Total     int                             `json:"total"`
	Success   int                             `json:"success"`
	Failed    int                             `json:"failed"`
	Artifacts map[string]ImportArtifactResult `json:"artifacts"`
}

// DecodeImportArchive reads the artifacts from the gateway's zip. Other entries
// are ignored and every failure wraps ErrImportArchive.
func DecodeImportArchive(zipData []byte) ([]ImportArtifactRequest, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return nil, fmt.Errorf("%w: not a zip file: %w", ErrImportArchive, err)
	}
	var entry *zip.File
	for _, f := range zr.File {
		if f.Name == importArchiveEntry {
			entry = f
			break
		}
	}
	if entry == nil {
		return nil, fmt.Errorf("%w: missing %s", ErrImportArchive, importArchiveEntry)
	}
	rc, err := entry.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: open %s: %w", ErrImportArchive, importArchiveEntry, err)
	}
	defer func() { _ = rc.Close() }()

	// The header size can lie, so the limit is enforced on the bytes actually read.
	data, err := io.ReadAll(io.LimitReader(rc, MaxImportEntryBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %w", ErrImportArchive, importArchiveEntry, err)
	}
	if len(data) > MaxImportEntryBytes {
		return nil, fmt.Errorf("%w: %s too large (over %d bytes)", ErrImportArchive, importArchiveEntry, MaxImportEntryBytes)
	}

	items, err := decodeImportItems(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrImportArchive, err)
	}
	return items, nil
}

// decodeImportItems decodes the JSON array of items one at a time, stopping at the item limit, so a small archive
// of many tiny items cannot allocate far more than it holds.
func decodeImportItems(data []byte) ([]ImportArtifactRequest, error) {
	notArray := func(err error) error {
		return fmt.Errorf("%s is not a JSON array of artifacts: %w", importArchiveEntry, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := expectDelim(dec, '['); err != nil {
		return nil, notArray(err)
	}
	items := make([]ImportArtifactRequest, 0)
	for dec.More() {
		if len(items) == MaxImportItems {
			return nil, fmt.Errorf("more than %d artifacts exceeds the limit of %d", MaxImportItems, MaxImportItems)
		}
		var item ImportArtifactRequest
		if err := dec.Decode(&item); err != nil {
			return nil, notArray(err)
		}
		items = append(items, item)
	}
	if err := expectDelim(dec, ']'); err != nil {
		return nil, notArray(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, notArray(errors.New("data follows the array"))
	}
	return items, nil
}

// expectDelim reads the next token, which must be delim. The token is not quoted back, since it may be large.
func expectDelim(dec *json.Decoder, delim json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != delim {
		return fmt.Errorf("expected %q", delim)
	}
	return nil
}

// importKindAndHandle returns configuration.kind and configuration.metadata.name.
// A missing kind yields "" so the caller can report it as unsupported.
func importKindAndHandle(cfg json.RawMessage) (kind, handle string, err error) {
	var doc struct {
		Kind     string `json:"kind"`
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(cfg, &probe) != nil || probe == nil {
		return "", "", errors.New("configuration is not a JSON object")
	}
	if err := json.Unmarshal(cfg, &doc); err != nil {
		return "", "", errors.New("configuration is not a JSON object")
	}
	if doc.Metadata.Name == "" {
		return "", "", errors.New("configuration has no metadata.name")
	}
	return doc.Kind, doc.Metadata.Name, nil
}

// withoutSecretRefs is cfg with every secretRef key removed, at any depth, or cfg itself when it has none. A pull
// resolves each secretRef it finds, so a pushed one could name any secret of the organization.
func withoutSecretRefs(cfg json.RawMessage) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(cfg))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if !dropSecretRefs(doc) {
		return cfg, nil
	}
	return json.Marshal(doc)
}

// dropSecretRefs deletes every secretRef key in v and reports whether there was one.
func dropSecretRefs(v any) bool {
	dropped := false
	switch x := v.(type) {
	case map[string]any:
		if _, ok := x["secretRef"]; ok {
			delete(x, "secretRef")
			dropped = true
		}
		for _, child := range x {
			dropped = dropSecretRefs(child) || dropped
		}
	case []any:
		for _, child := range x {
			dropped = dropSecretRefs(child) || dropped
		}
	}
	return dropped
}
