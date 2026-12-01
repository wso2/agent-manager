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
	"crypto/sha256"
	"encoding/hex"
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
	  {"dpid":"a","configuration":{"kind":"LlmProvider"},"status":"deployed","createdAt":"2026-09-24T10:00:00Z","updatedAt":"2026-09-24T11:00:00Z","deployedAt":"2026-09-24T11:00:00Z"},
	  {"dpid":"b","configuration":{"kind":"Mcp"},"status":"undeployed","createdAt":"2026-09-24T10:00:00Z","updatedAt":"2026-09-24T11:00:00Z","properties":{"k":"v"}}
	]`
	items, err := DecodeImportArchive(buildImportZip(t, map[string]string{
		"artifacts.json": body,
		"other.txt":      "ignored",
	}))
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "a", items[0].DPID)
	assert.Equal(t, ImportStatusDeployed, items[0].Status)
	assert.NotNil(t, items[0].DeployedAt)
	assert.JSONEq(t, `{"kind":"LlmProvider"}`, string(items[0].Configuration))
	assert.Equal(t, "b", items[1].DPID)
	assert.Equal(t, ImportStatusUndeployed, items[1].Status)
	assert.Nil(t, items[1].DeployedAt)
}

func TestDecodeImportArchiveEmptyArray(t *testing.T) {
	items, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": "[]"}))
	require.NoError(t, err)
	assert.Empty(t, items)
}

func TestDecodeImportArchiveNotZip(t *testing.T) {
	_, err := DecodeImportArchive([]byte("not a zip"))
	assert.ErrorIs(t, err, ErrImportArchive)
}

func TestDecodeImportArchiveNoEntry(t *testing.T) {
	_, err := DecodeImportArchive(buildImportZip(t, map[string]string{"other.json": "[]"}))
	assert.ErrorIs(t, err, ErrImportArchive)
}

func TestDecodeImportArchiveTooLarge(t *testing.T) {
	// Spaces compress to a tiny zip but inflate past the limit.
	big := "[]" + strings.Repeat(" ", MaxImportEntryBytes)
	_, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": big}))
	assert.ErrorIs(t, err, ErrImportArchive)
	assert.Contains(t, err.Error(), "too large")
}

func TestDecodeImportArchiveTooManyItems(t *testing.T) {
	items := make([]string, MaxImportItems+1)
	for i := range items {
		items[i] = fmt.Sprintf(`{"dpid":"d%d"}`, i)
	}
	body := "[" + strings.Join(items, ",") + "]"
	_, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": body}))
	assert.ErrorIs(t, err, ErrImportArchive)
}

func TestDecodeImportArchiveNotJSON(t *testing.T) {
	_, err := DecodeImportArchive(buildImportZip(t, map[string]string{"artifacts.json": "{"}))
	assert.ErrorIs(t, err, ErrImportArchive)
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

var testHashKey = []byte("0123456789abcdef0123456789abcdef")

func TestConfigHashIgnoresKeyOrder(t *testing.T) {
	a, err := ConfigHash(testHashKey, json.RawMessage(`{"a":1,"b":{"c":2,"d":3}}`))
	require.NoError(t, err)
	b, err := ConfigHash(testHashKey, json.RawMessage(`{"b":{"d":3,"c":2},"a":1}`))
	require.NoError(t, err)
	assert.Equal(t, a, b)
	assert.Len(t, a, 64)

	c, err := ConfigHash(testHashKey, json.RawMessage(`{"a":1,"b":{"c":2,"d":4}}`))
	require.NoError(t, err)
	assert.NotEqual(t, a, c)
}

func TestConfigHashDependsOnKey(t *testing.T) {
	cfg := json.RawMessage(`{"a":1,"b":{"c":2}}`)
	a, err := ConfigHash(testHashKey, cfg)
	require.NoError(t, err)
	b, err := ConfigHash([]byte("another-key-another-key-another!"), cfg)
	require.NoError(t, err)
	assert.NotEqual(t, a, b)

	plain := sha256.Sum256([]byte(`{"a":1,"b":{"c":2}}`))
	assert.NotEqual(t, hex.EncodeToString(plain[:]), a)
	assert.NotEqual(t, hex.EncodeToString(plain[:]), b)
}

func TestConfigHashRejectsEmptyKey(t *testing.T) {
	_, err := ConfigHash(nil, json.RawMessage(`{}`))
	assert.Error(t, err)
	_, err = ConfigHash([]byte{}, json.RawMessage(`{}`))
	assert.Error(t, err)
}

func TestConfigHashKeepsLargeIntegersApart(t *testing.T) {
	a, err := ConfigHash(testHashKey, json.RawMessage(`{"n":9007199254740993}`))
	require.NoError(t, err)
	b, err := ConfigHash(testHashKey, json.RawMessage(`{"n":9007199254740992}`))
	require.NoError(t, err)
	assert.NotEqual(t, a, b)
}

func TestConfigHashInvalidJSON(t *testing.T) {
	_, err := ConfigHash(testHashKey, json.RawMessage(`{`))
	assert.Error(t, err)
}

func TestImportKindAndHandle(t *testing.T) {
	kind, handle, err := importKindAndHandle(json.RawMessage(`{"kind":"LlmProvider","metadata":{"name":"gemini-on-gw"}}`))
	require.NoError(t, err)
	assert.Equal(t, "LlmProvider", kind)
	assert.Equal(t, "gemini-on-gw", handle)

	_, _, err = importKindAndHandle(json.RawMessage(`{"kind":"LlmProvider","metadata":{}}`))
	assert.EqualError(t, err, "configuration has no metadata.name")
	_, _, err = importKindAndHandle(json.RawMessage(`{"kind":"LlmProvider"}`))
	assert.EqualError(t, err, "configuration has no metadata.name")

	_, _, err = importKindAndHandle(json.RawMessage(`[1]`))
	assert.EqualError(t, err, "configuration is not a JSON object")

	kind, handle, err = importKindAndHandle(json.RawMessage(`{"metadata":{"name":"x"}}`))
	require.NoError(t, err)
	assert.Equal(t, "", kind)
	assert.Equal(t, "x", handle)
}
