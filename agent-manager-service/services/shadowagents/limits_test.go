// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package shadowagents

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// streamBytes answers every request with size bytes of filler, written a
// megabyte at a time, so the test never holds it whole.
func streamBytes(size int) http.HandlerFunc {
	chunk := []byte(strings.Repeat(" ", 1<<20))
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for sent := 0; sent < size; sent += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}
}

// A reply larger than MaxJSONBody stops at MaxJSONBody bytes for any reader
// of the shared client, and DoJSON reports the call as failed.
func TestHTTPClientStopsAReplyLargerThanMaxJSONBody(t *testing.T) {
	srv := httptest.NewServer(streamBytes(MaxJSONBody + 2<<20))
	defer srv.Close()

	resp, err := NewHTTPClient(nil).Get(srv.URL)
	require.NoError(t, err)
	n, err := io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	require.ErrorIs(t, err, ErrResponseTooLarge)
	assert.Equal(t, int64(MaxJSONBody), n, "no byte past the limit is handed back")

	api := &API{HTTP: NewHTTPClient(nil), Sleep: func(context.Context, time.Duration) error { return nil }}
	err = api.GetJSON(context.Background(), srv.URL, nil, &struct{}{})
	var ce *CallError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, models.ShadowCallFailed, ce.Outcome)
	assert.Equal(t, "response larger than the allowed size", ce.Message)
}

// A compressed reply counts at its decompressed size.
func TestHTTPClientCountsACompressedReplyDecompressed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		chunk := []byte(strings.Repeat(" ", 1<<20))
		for sent := 0; sent < MaxJSONBody+2<<20; sent += len(chunk) {
			if _, err := gz.Write(chunk); err != nil {
				return
			}
		}
		_ = gz.Close()
	}))
	defer srv.Close()

	resp, err := NewHTTPClient(nil).Get(srv.URL)
	require.NoError(t, err)
	_, err = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	assert.ErrorIs(t, err, ErrResponseTooLarge)
}

type fakeAzureToken struct{}

func (fakeAzureToken) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "token", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

// The Azure SDK reads a whole reply with no limit of its own: the shared
// client stops it at MaxJSONBody, and the SDK does not ask again.
func TestAzureClientStopsAReplyLargerThanMaxJSONBody(t *testing.T) {
	var requests atomic.Int32
	big := streamBytes(MaxJSONBody + 2<<20)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		big(w, r)
	}))
	defer srv.Close()

	client := NewAzureClient(NewHTTPClient(srv.Client().Transport), fakeAzureToken{}, AzureFoundryScope)
	err := client.GetJSON(context.Background(), srv.URL, &struct{}{})
	var ce *CallError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, "response larger than the allowed size", ce.Message)
	assert.Equal(t, int32(1), requests.Load(), "a reply too large is not asked for again")
}

// valueCounter counts lists, objects and commas outside strings, the same
// whether the reply arrives whole or a byte at a time.
func TestValueCounter(t *testing.T) {
	cases := map[string]int{
		`{}`:                        1,
		`[{},{"a":{}}]`:             5,
		`{"a":"{ not an object }"}`: 1,
		`{"a":"quote \" { , ["}`:    1,
		`{"a":"backslash \\"}{}`:    2,
		`[1,"x",true]`:              3,
		`{"data":[0,0,0]}`:          4,
	}
	for in, want := range cases {
		var whole valueCounter
		whole.add([]byte(in))
		assert.Equal(t, want, whole.n, in)
		var bytewise valueCounter
		for i := range len(in) {
			bytewise.add([]byte{in[i]})
		}
		assert.Equal(t, want, bytewise.n, in+" (a byte at a time)")
	}
}

// A reply of more than MaxReplyValues values is stopped by the shared
// client before anything decodes it; one of exactly that many is read. The
// values are zeros: a reply need not hold a single object to cost memory.
func TestHTTPClientStopsAReplyOfTooManyValues(t *testing.T) {
	// reply returns {"data":[0,...]} with n values in all: the object, the
	// list, and the n-2 commas between n-1 zeros.
	reply := func(n int) string {
		return `{"data":[` + strings.TrimSuffix(strings.Repeat("0,", n-1), ",") + `]}`
	}
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	api := &API{HTTP: NewHTTPClient(nil), Sleep: func(context.Context, time.Duration) error { return nil }}

	var out struct {
		Data []int `json:"data"`
	}
	body = reply(MaxReplyValues)
	require.NoError(t, api.GetJSON(context.Background(), srv.URL, nil, &out))
	assert.Len(t, out.Data, MaxReplyValues-1)

	body = reply(MaxReplyValues + 1)
	err := api.GetJSON(context.Background(), srv.URL, nil, &out)
	var ce *CallError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, models.ShadowCallFailed, ce.Outcome)
	assert.Equal(t, "the response holds more than 100000 items, so it was not read", ce.Message)
}

// The sources of one scan share its agent limit; each knows whether it
// was refused an agent.
func TestFindingsKeepsNoMoreAgentsThanTheLimit(t *testing.T) {
	const kind = models.ShadowKindPlatformAgent
	scan := NewAgentLimit(3)
	a, b := scan.ForSource(), scan.ForSource()
	fa := NewFindingsFor(WithAgentLimit(context.Background(), a))
	fb := NewFindingsFor(WithAgentLimit(context.Background(), b))

	fa.Get(kind, "1")
	fa.Get(kind, "1") // the same agent counts once
	fa.Get(kind, "2")
	fb.Get(kind, "3")
	refused := fb.Get(kind, "4")
	refused.DisplayName = "filled in, not kept"

	assert.Len(t, fa.All(), 2)
	assert.Len(t, fb.All(), 1)
	assert.False(t, fa.LimitReached(), "source a kept every agent it found")
	assert.True(t, fb.LimitReached())
	_, kept := fb.Lookup(kind, "4")
	assert.False(t, kept)

	// A removed finding gives its place back.
	fa.Remove(kind, "2")
	fb.Get(kind, "5")
	assert.Len(t, fb.All(), 2)

	// Without a limit in the context, every agent is kept.
	free := NewFindingsFor(context.Background())
	for _, id := range []string{"1", "2", "3", "4", "5"} {
		free.Get(kind, id)
	}
	assert.Len(t, free.All(), 5)
	assert.False(t, free.LimitReached())
}
