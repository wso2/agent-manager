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
	"strings"
	"testing"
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
