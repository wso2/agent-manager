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
	"fmt"
	"hash/crc32"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func buildImportZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write([]byte(body))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestDecodeImportArchive(t *testing.T) {
	body := `[
	  {"dpid":"a","configuration":{"kind":"LlmProvider"},"status":"deployed","createdAt":"2026-09-24T10:00:00Z","updatedAt":"2026-09-24T11:00:00Z","deployedAt":"2026-09-24T11:00:00Z","properties":{"deploymentRevision":"r1","labels":[1,{"a":2}]}},
	  {"dpid":"b","configuration":{"kind":"Mcp"},"status":"undeployed","createdAt":"2026-09-24T10:00:00Z","updatedAt":"2026-09-24T11:00:00Z"}
	]`
	items, err := DecodeImportArchive(buildImportZip(t, map[string]string{
		"artifacts.json": body,
		"other.txt":      "ignored",
	}))
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "a", items[0].DPID)
	assert.Equal(t, ImportStatusDeployed, items[0].Status)
	require.NotNil(t, items[0].DeployedAt)
	assert.JSONEq(t, `"r1"`, string(items[0].Properties["deploymentRevision"]))
	assert.JSONEq(t, `[1,{"a":2}]`, string(items[0].Properties["labels"]), "a property is kept as its raw JSON")
	assert.JSONEq(t, `{"kind":"LlmProvider"}`, string(items[0].Configuration))
	assert.Equal(t, "b", items[1].DPID)
	assert.Equal(t, ImportStatusUndeployed, items[1].Status)
	assert.Nil(t, items[1].DeployedAt)
}

func TestDecodeImportArchiveEmptyArray(t *testing.T) {
	for _, body := range []string{"[]", " [ ] \n"} {
		items, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": body}))
		require.NoError(t, err, body)
		assert.Empty(t, items, body)
	}
}

func TestDecodeImportArchiveNotZip(t *testing.T) {
	_, err := DecodeImportArchive([]byte("not a zip"))
	require.ErrorIs(t, err, ErrImportArchive)
	assert.Contains(t, err.Error(), "not a zip file")
}

func TestDecodeImportArchiveNoEntry(t *testing.T) {
	_, err := DecodeImportArchive(buildImportZip(t, map[string]string{"other.json": "[]"}))
	require.ErrorIs(t, err, ErrImportArchive)
	assert.Contains(t, err.Error(), "missing artifacts.json")
}

func TestDecodeImportArchiveTooLarge(t *testing.T) {
	// Spaces compress to a tiny zip but inflate past the limit.
	big := "[]" + strings.Repeat(" ", MaxImportEntryBytes)
	_, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": big}))
	require.ErrorIs(t, err, ErrImportArchive)
	assert.Contains(t, err.Error(), "too large")
}

func TestDecodeImportArchiveTooManyItems(t *testing.T) {
	items := make([]string, MaxImportItems+1)
	for i := range items {
		items[i] = fmt.Sprintf(`{"dpid":"d%d"}`, i)
	}
	body := "[" + strings.Join(items, ",") + "]"
	_, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": body}))
	require.ErrorIs(t, err, ErrImportArchive)
	assert.Contains(t, err.Error(), "exceeds the limit")
}

func TestDecodeImportArchiveAtTheItemLimit(t *testing.T) {
	items := make([]string, MaxImportItems)
	for i := range items {
		items[i] = fmt.Sprintf(`{"dpid":"d%d"}`, i)
	}
	got, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": "[" + strings.Join(items, ",") + "]"}))
	require.NoError(t, err)
	assert.Len(t, got, MaxImportItems)
}

// A gateway pushes all its artifacts in one batch, so a large batch must import.
func TestDecodeImportArchiveAcceptsFiveThousandItems(t *testing.T) {
	items := make([]string, 5000)
	for i := range items {
		items[i] = fmt.Sprintf(`{"dpid":"d%d"}`, i)
	}
	got, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": "[" + strings.Join(items, ",") + "]"}))
	require.NoError(t, err)
	assert.Len(t, got, 5000)
}

func TestDecodeImportArchiveAcceptsAFortyMiBEntry(t *testing.T) {
	body := "[" + strings.Repeat(" ", 40<<20) + `{"dpid":"d1"}]`
	got, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": body}))
	require.NoError(t, err)
	assert.Len(t, got, 1)
}

// A compact array far over the limit is rejected at the limit: what follows is never decoded, so even the invalid
// JSON at its end reports the limit.
func TestDecodeImportArchiveStopsAtTheItemLimit(t *testing.T) {
	body := "[" + strings.Repeat("{},", 10*MaxImportItems) + "not json"
	_, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": body}))
	require.ErrorIs(t, err, ErrImportArchive)
	assert.Contains(t, err.Error(), "exceeds the limit")
}

func TestDecodeImportArchiveNotAnArray(t *testing.T) {
	for name, body := range map[string]string{
		"empty":                     "",
		"truncated":                 "{",
		"a mismatched close":        `[}`,
		"an object":                 `{"dpid":"a"}`,
		"null":                      "null",
		"a string":                  `"text"`,
		"an item not an object":     `[1]`,
		"an unclosed array":         `[{}`,
		"a trailing comma":          `[{},]`,
		"data after the array":      `[] []`,
		"text after the array":      `[{}] x`,
		"an item of the wrong type": `[{"dpid":7}]`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": body}))
			require.ErrorIs(t, err, ErrImportArchive)
			assert.Contains(t, err.Error(), "is not a JSON array of artifacts")
		})
	}
}

// rawImportZip is a zip whose artifacts.json holds body as stored, under method and checksum.
func rawImportZip(t *testing.T, method uint16, checksum uint32, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateRaw(&zip.FileHeader{
		Name: "artifacts.json", Method: method, CRC32: checksum,
		CompressedSize64: uint64(len(body)), UncompressedSize64: uint64(len(body)),
	})
	require.NoError(t, err)
	_, err = w.Write([]byte(body))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// An artifacts.json the zip can't inflate, by an unknown method or with a bad checksum, is an invalid archive.
func TestDecodeImportArchiveUnreadableEntry(t *testing.T) {
	_, err := DecodeImportArchive(rawImportZip(t, 99, crc32.ChecksumIEEE([]byte("[]")), "[]"))
	require.ErrorIs(t, err, ErrImportArchive)
	assert.Contains(t, err.Error(), "open artifacts.json")

	_, err = DecodeImportArchive(rawImportZip(t, zip.Store, 1, "[]"))
	require.ErrorIs(t, err, ErrImportArchive)
	assert.Contains(t, err.Error(), "read artifacts.json")
}

func TestImportKindAndHandle(t *testing.T) {
	kind, handle, err := importKindAndHandle(json.RawMessage(`{"kind":"LlmProvider","metadata":{"name":"gemini-on-gw"}}`))
	require.NoError(t, err)
	assert.Equal(t, "LlmProvider", kind)
	assert.Equal(t, "gemini-on-gw", handle)

	_, _, err = importKindAndHandle(json.RawMessage(`{"kind":"LlmProvider","metadata":{}}`))
	require.EqualError(t, err, "configuration has no metadata.name")
	_, _, err = importKindAndHandle(json.RawMessage(`{"kind":"LlmProvider"}`))
	require.EqualError(t, err, "configuration has no metadata.name")

	for _, cfg := range []string{`[1]`, `null`, `"text"`, `{"kind":1,"metadata":{"name":"x"}}`, ``} {
		_, _, err = importKindAndHandle(json.RawMessage(cfg))
		require.EqualError(t, err, "configuration is not a JSON object", cfg)
	}

	kind, handle, err = importKindAndHandle(json.RawMessage(`{"metadata":{"name":"x"}}`))
	require.NoError(t, err)
	assert.Equal(t, "", kind)
	assert.Equal(t, "x", handle)
}
