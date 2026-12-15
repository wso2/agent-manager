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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// One connection's scan keeps at most MaxFindings agents; the evidence of
// an agent already kept still lands on it.
func TestFindingsKeepAtMostMaxFindings(t *testing.T) {
	fs := NewFindings()
	for i := range MaxFindings {
		fs.Get("k", fmt.Sprint(i))
	}
	assert.False(t, fs.Full(), "exactly MaxFindings is not past the limit")
	calls := NewCalls()
	fs.RecordLimit(calls)
	assert.Empty(t, calls.Results())

	extra := fs.Get("k", "one more")
	extra.DisplayName = "filled in as usual"
	assert.True(t, fs.Full())
	_, kept := fs.Lookup("k", "one more")
	assert.False(t, kept)
	assert.Len(t, fs.All(), MaxFindings)
	assert.Same(t, fs.Get("k", "0"), fs.All()[0], "a kept agent is still found")

	fs.RecordLimit(calls)
	res := calls.Results()
	require.Len(t, res, 1)
	assert.Equal(t, CallAgentLimit, res[0].Call)
	assert.Equal(t, models.ShadowCallFailed, res[0].Outcome)
	assert.Contains(t, res[0].Message, "stopped after 20000 agents; the rest were not listed")
}

// The Azure SDK retries failed reads, so an oversized body must be read once,
// not once per retry.
func TestAzureClientReadsAnOversizedBodyOnce(t *testing.T) {
	rt := &bodyTransport{body: bytes.Repeat([]byte("a"), MaxJSONBody+1)}
	c := NewAzureClient(NewHTTPClient(rt), staticToken{}, "https://management.azure.com/.default")
	err := c.GetJSON(context.Background(), "https://management.azure.com/subscriptions", new(any))
	var ce *CallError
	require.True(t, errors.As(err, &ce), "%v", err)
	assert.Equal(t, "response larger than the allowed size", ce.Message)
	assert.Equal(t, 1, rt.calls, "the oversized body is not downloaded again")
}

type staticToken struct{}

func (staticToken) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "t", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

// bodyTransport answers every request with body.
type bodyTransport struct {
	body  []byte
	calls int
}

func (t *bodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.calls++
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(bytes.NewReader(t.body)), Request: req,
	}, nil
}

// Every response the shared client reads is bounded, whoever reads it: an
// SDK reading a body whole fails past MaxJSONBody instead of reading it all.
func TestHTTPClientBoundsEveryResponseBody(t *testing.T) {
	get := func(body []byte) ([]byte, error) {
		resp, err := NewHTTPClient(&bodyTransport{body: body}).Get("https://platform.example.com/agents")
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		return io.ReadAll(resp.Body)
	}
	got, err := get(bytes.Repeat([]byte("a"), MaxJSONBody))
	require.NoError(t, err, "a body of exactly the bound is read")
	assert.Len(t, got, MaxJSONBody)

	got, err = get(bytes.Repeat([]byte("a"), MaxJSONBody+1))
	require.ErrorIs(t, err, ErrResponseTooLarge, "a longer body fails rather than ending early")
	assert.Len(t, got, MaxJSONBody)

	api := &API{HTTP: NewHTTPClient(&bodyTransport{body: []byte(`"` + strings.Repeat("a", MaxJSONBody) + `"`)})}
	err = api.GetJSON(context.Background(), "https://platform.example.com/agents", nil, new(string))
	var ce *CallError
	require.True(t, errors.As(err, &ce), "%v", err)
	assert.Equal(t, "response larger than the allowed size", ce.Message)

	assert.IsType(t, limitedBodies{}, NewPublicHTTPClient().Transport, "the public client is bounded too")
}

// zerosBody is {"data":[0,0,...]} with n zeros: n+1 JSON values as
// jsonValueCounter counts them (the object, the list, and a comma between
// each two zeros).
func zerosBody(n int) []byte {
	var b bytes.Buffer
	b.WriteString(`{"data":[`)
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('0')
	}
	b.WriteString(`]}`)
	return b.Bytes()
}

// A body under MaxJSONBody can still hold more values than decoding can
// afford: a list of zeros decodes to one empty agent per zero. The shared
// client refuses a body past MaxJSONValues values while reading it, whoever
// reads it.
func TestHTTPClientBoundsTheValuesOfEveryResponse(t *testing.T) {
	get := func(body []byte) ([]byte, error) {
		resp, err := NewHTTPClient(&bodyTransport{body: body}).Get("https://platform.example.com/agents")
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		return io.ReadAll(resp.Body)
	}
	_, err := get(zerosBody(MaxJSONValues - 1))
	require.NoError(t, err, "a body of exactly MaxJSONValues values is read")

	_, err = get(zerosBody(MaxJSONValues))
	require.ErrorIs(t, err, ErrResponseTooLarge, "one value more fails")
	assert.EqualError(t, err, "response has more than 100000 JSON values", "the text names the value limit")

	// Commas and brackets inside strings are not values.
	_, err = get([]byte(`["` + strings.Repeat(`,[{\"`, MaxJSONValues) + `"]`))
	require.NoError(t, err)
}

// 32 MiB of zeros, under MaxJSONBody, would decode to gigabytes. The read
// fails at MaxJSONValues, so decoding never starts and little is allocated.
func TestAListOfZerosIsRefusedBeforeItIsDecoded(t *testing.T) {
	body := zerosBody(MaxJSONBody/2 - 16)
	require.LessOrEqual(t, len(body), MaxJSONBody)
	api := &API{HTTP: NewHTTPClient(&bodyTransport{body: body})}

	var out struct {
		Data []struct{ ID, Name, Description, Model string }
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	err := api.GetJSON(context.Background(), "https://platform.example.com/agents", nil, &out)
	runtime.ReadMemStats(&after)

	var ce *CallError
	require.True(t, errors.As(err, &ce), "%v", err)
	assert.Equal(t, "response has more than 100000 JSON values", ce.Message)
	assert.Empty(t, out.Data)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(16<<20), "the list is not decoded")
}

// The count does not depend on where the body is split into reads.
func TestJSONValueCounterAcrossReads(t *testing.T) {
	bodies := map[string]int{
		`{"data":[0,0,0]}`:                   4,
		`[{"a":1,"b":[1,2]},{}]`:             7,
		`["a,b","[{",0]`:                     3,
		`["a\",[{,",0]`:                      2,
		`["a\\",0,0]`:                        3,
		`{"k":"\\\"","v":[true,null,"x,y"]}`: 5,
		`not json, but, commas`:              2,
	}
	for body, want := range bodies {
		for split := 0; split <= len(body); split++ {
			var c jsonValueCounter
			c.add([]byte(body[:split]))
			c.add([]byte(body[split:]))
			assert.Equal(t, want, c.n, "%s split at %d", body, split)
		}
		r := &limitedBody{
			rc:        io.NopCloser(iotest.OneByteReader(strings.NewReader(body))),
			left:      MaxJSONBody,
			maxValues: want - 1,
		}
		_, err := io.ReadAll(r)
		assert.ErrorIs(t, err, ErrResponseTooLarge, "%s read a byte at a time", body)
	}
}

// The value bound holds when the read that crosses it also ends the body,
// and when the same read crosses the byte bound too.
func TestLimitedBodyAtTheEndOfTheBody(t *testing.T) {
	read := func(body string, left int64, maxValues int) error {
		r := &limitedBody{
			rc:        io.NopCloser(iotest.DataErrReader(strings.NewReader(body))),
			left:      left,
			maxValues: maxValues,
		}
		_, err := io.ReadAll(r)
		return err
	}
	require.NoError(t, read(`[0,0,0]`, 7, 3), "a body at both bounds is read")

	err := read(`[0,0,0]`, 7, 2)
	require.ErrorIs(t, err, ErrResponseTooLarge, "data and io.EOF in one read still fail")
	assert.EqualError(t, err, errTooManyValues.Error())

	err = read(`[0,0,0]`, 6, 2)
	require.ErrorIs(t, err, ErrResponseTooLarge, "one read past both bounds fails")
}
