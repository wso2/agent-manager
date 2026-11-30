// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Gateway statuses carried by an imported artifact.
const (
	ImportStatusDeployed   = "deployed"
	ImportStatusUndeployed = "undeployed"
)

const (
	// MaxImportItems caps the artifacts accepted in one archive.
	MaxImportItems = 1000
	// MaxImportEntryBytes caps the uncompressed size of artifacts.json.
	MaxImportEntryBytes = 32 << 20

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
	Properties    map[string]any  `json:"properties,omitempty"`
}

// ImportArtifactResult is the outcome for one imported artifact.
type ImportArtifactResult struct {
	ID     string `json:"id,omitempty"`
	Status string `json:"status"`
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

	var items []ImportArtifactRequest
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, fmt.Errorf("%w: %s is not a JSON array of artifacts: %w", ErrImportArchive, importArchiveEntry, err)
	}
	if len(items) > MaxImportItems {
		return nil, fmt.Errorf("%w: %d artifacts exceeds the limit of %d", ErrImportArchive, len(items), MaxImportItems)
	}
	return items, nil
}

// ConfigHash returns the hex HMAC-SHA256 of the configuration under key, ignoring key order in the configuration.
// Numbers keep their exact text so distinct large integers stay distinct.
func ConfigHash(key []byte, cfg json.RawMessage) (string, error) {
	if len(key) == 0 {
		return "", errors.New("the configuration hash key is empty")
	}
	dec := json.NewDecoder(bytes.NewReader(cfg))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", fmt.Errorf("decode configuration: %w", err)
	}
	canonical, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encode configuration: %w", err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(canonical)
	return hex.EncodeToString(mac.Sum(nil)), nil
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
