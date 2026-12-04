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

package utils

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/spec"
)

// errHostNotPublic stands in for ssrf.ErrHostNotPublic, which this package
// cannot import; the chain below has the same shape ssrf.ResolvePublicIPs and
// the MCP proxy service build.
var errHostNotPublic = errors.New("url host is not public")

// unresolvableHostError is the error fetch-server-info returned for the
// security report's probe: a resolver failure that names the in-cluster DNS
// server, wrapped by the SSRF check and then by the service.
func unresolvableHostError() error {
	dnsErr := &net.DNSError{
		Err:        "no such host",
		Name:       "hacktron-b131-probe.invalid",
		Server:     "10.43.0.10:53",
		IsNotFound: true,
	}
	ssrfErr := errors.Join(fmt.Errorf("url host could not be resolved: %w", dnsErr), errHostNotPublic)
	return fmt.Errorf("%w: %w", ErrInvalidURL, ssrfErr)
}

func TestPublicReason_DropsTheResolverDetailFromAnSSRFFailure(t *testing.T) {
	err := unresolvableHostError()
	require.Contains(t, err.Error(), "10.43.0.10:53", "the full error keeps the detail for logs")

	reason := PublicReason(err)

	assert.Equal(t, "invalid URL: url host could not be resolved", reason)
	assert.NotContains(t, reason, "10.43.0.10")
	assert.NotContains(t, reason, ":53")
}

func TestPublicReason_CutsWrappedPlatformErrors(t *testing.T) {
	cases := map[string]struct {
		err  error
		want string
	}{
		"outbound HTTP call": {
			err: fmt.Errorf("failed to sync gateway: %w",
				&url.Error{Op: "Post", URL: "http://gateway-controller.amp-system.svc:9090/apis", Err: errors.New("connection refused")}),
			want: "failed to sync gateway",
		},
		"dial failure": {
			err: fmt.Errorf("%w: MCP server did not answer: %w", ErrURLUnreachable,
				&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("i/o timeout")}),
			want: ErrURLUnreachable.Error() + ": MCP server did not answer",
		},
		"database error": {
			err: fmt.Errorf("%w: failed to save proxy: %w", ErrInvalidInput,
				&pgconn.PgError{Severity: "ERROR", Code: "23514", Message: "new row violates check constraint \"mcp_proxies_chk\"", TableName: "mcp_proxies"}),
			want: "invalid input: failed to save proxy",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, PublicReason(tc.err))
		})
	}
}

func TestPublicReason_KeepsTheServiceWording(t *testing.T) {
	err := fmt.Errorf("%w: endpoint %q upstream url: url must use http or https", ErrInvalidURL, "orders")

	assert.Equal(t, err.Error(), PublicReason(err))
}

func TestPublicReason_ValidationErrorReasonIsKept(t *testing.T) {
	err := NewValidationError("Please provide a valid path", "inputInterface.schema.path must start with /")

	assert.Equal(t, "inputInterface.schema.path must start with /", PublicReason(err))
}

func TestPublicReason_RedactsNonPublicAddresses(t *testing.T) {
	cases := map[string]string{
		"private IPv4 with port":  "upstream 10.1.2.3:8080 refused the connection",
		"loopback":                "upstream 127.0.0.1 refused the connection",
		"link-local metadata":     "upstream 169.254.169.254 refused the connection",
		"carrier-grade NAT":       "upstream 100.64.1.1 refused the connection",
		"IPv6 unique local":       "upstream fd00::1 refused the connection",
		"bracketed IPv6 loopback": "upstream [::1] refused the connection",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, "upstream [internal address] refused the connection", PublicReason(errors.New(text)))
		})
	}

	t.Run("public addresses are the caller's own input and stay", func(t *testing.T) {
		text := "upstream 8.8.8.8 and 2001:4860:4860::8888 refused the connection"
		assert.Equal(t, text, PublicReason(errors.New(text)))
	})
}

func TestPublicMessage_FallsBackWhenNothingSafeIsLeft(t *testing.T) {
	err := &net.DNSError{Err: "no such host", Name: "x.invalid", Server: "10.43.0.10:53"}

	assert.Empty(t, PublicReason(err))
	assert.Equal(t, "Invalid request", PublicMessage(err, "Invalid request"))
	assert.Empty(t, PublicReason(nil))
}

func TestWriteValidationErrorResponse_FallbackSendsOnlyPublicText(t *testing.T) {
	rec := httptest.NewRecorder()

	WriteValidationErrorResponse(rec, unresolvableHostError())

	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.NotContains(t, rec.Body.String(), "10.43.0.10")
	var body spec.ErrorResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "invalid URL: url host could not be resolved", body.Message)
	assert.Nil(t, body.Reason, "the fallback has no reason written for the caller")
}

func TestWriteValidationErrorResponse_ValidationErrorIsUnchanged(t *testing.T) {
	rec := httptest.NewRecorder()

	WriteValidationErrorResponse(rec, NewValidationError("Please provide a valid path", "path must start with /"))

	var body spec.ErrorResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "Please provide a valid path", body.Message)
	require.NotNil(t, body.Reason)
	assert.Equal(t, "path must start with /", *body.Reason)
}
