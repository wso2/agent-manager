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

package shadowagents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

func TestPublicHTTPClientRefusesNonPublicHosts(t *testing.T) {
	var reached bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	client := NewPublicHTTPClient()
	// https://, since plain http:// is refused before any address is checked.
	for _, target := range []string{
		strings.Replace(srv.URL, "http://", "https://", 1) + "/v1/agents", // loopback IP literal
		"https://localhost:8200/v1/sys",                                   // localhost name
		"https://169.254.169.254/latest",                                  // link-local metadata address
		"https://10.0.0.1:8080/api",                                       // private address
		"https://no-such-host.invalid/v1/agents",                          // name that does not resolve
	} {
		resp, err := client.Get(target) //nolint:noctx // test request
		if resp != nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, ssrf.ErrHostNotPublic) {
			t.Errorf("Get(%s) error = %v, want ssrf.ErrHostNotPublic", target, err)
			continue
		}
		// The resolver's detail would tell an internal host that exists from one
		// that does not, so every refusal reads the same.
		for _, detail := range []string{"resolve", "lookup", "localhost", "non-public IP"} {
			if strings.Contains(strings.TrimPrefix(err.Error(), "Get \""+target+"\""), detail) {
				t.Errorf("Get(%s) error %q shows the host detail %q", target, err, detail)
			}
		}
	}
	if reached {
		t.Error("the loopback server was reached")
	}
}

// TestPublicHTTPClientRefusesPlainHTTP: a stored credential is never sent in
// cleartext, even to a public host, unless private endpoints are allowed
// (and the connectors then use NewHTTPClient instead).
func TestPublicHTTPClientRefusesPlainHTTP(t *testing.T) {
	client := NewPublicHTTPClient()
	req, err := http.NewRequest(http.MethodGet, "http://8.8.8.8/v1/agents", nil) //nolint:noctx // test request
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer sk-test")
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.ErrorIs(t, err, ErrPlainHTTP)

	ce := NotPublicCallError(errors.New(`Post "http://8.8.8.8/token": ` + ErrPlainHTTP.Error()))
	require.NotNil(t, ce, "an SDK that keeps only the error text is still told apart")
	assert.Equal(t, models.ShadowCallFailed, ce.Outcome)
}

func TestPublicHTTPClientRedirects(t *testing.T) {
	client := NewPublicHTTPClient()
	req := func(raw string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, raw, nil) //nolint:noctx // test request
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// Another host: not followed, so a stored credential stays on the configured endpoint.
	if err := client.CheckRedirect(req("https://8.8.4.4/next"), []*http.Request{req("https://8.8.8.8/start")}); !errors.Is(err, http.ErrUseLastResponse) {
		t.Errorf("cross-origin redirect error = %v, want http.ErrUseLastResponse", err)
	}
	// Same public origin: followed.
	if err := client.CheckRedirect(req("https://8.8.8.8/next"), []*http.Request{req("https://8.8.8.8/start")}); err != nil {
		t.Errorf("same-origin public redirect error = %v, want nil", err)
	}
	// Same origin, but not public: refused without the host detail.
	if err := client.CheckRedirect(req("http://10.0.0.1/next"), []*http.Request{req("http://10.0.0.1/start")}); !errors.Is(err, ssrf.ErrHostNotPublic) || err.Error() != ssrf.ErrHostNotPublic.Error() {
		t.Errorf("private redirect error = %v, want exactly ssrf.ErrHostNotPublic", err)
	}
}

type failingTokenSource struct{ err error }

func (f failingTokenSource) Token() (*oauth2.Token, error) { return nil, f.err }

func TestARefusedHostIsNotReportedAsACredentialProblem(t *testing.T) {
	// The Google token exchange and Microsoft Entra sign-in keep only the text
	// of the error they wrap.
	textOnly := errors.New(`oauth2: cannot fetch token: Post "http://10.0.0.1/token": ` + ssrf.ErrHostNotPublic.Error())
	for name, err := range map[string]error{
		"wrapped":   fmt.Errorf("dial: %w", ssrf.ErrHostNotPublic),
		"text only": textOnly,
	} {
		ce := NotPublicCallError(err)
		if ce == nil || ce.Outcome != models.ShadowCallFailed {
			t.Errorf("%s: NotPublicCallError = %+v, want a failed call", name, ce)
		}
	}
	if ce := NotPublicCallError(errors.New("invalid_grant")); ce != nil {
		t.Errorf("NotPublicCallError(invalid_grant) = %+v, want nil", ce)
	}

	err := BearerAuthorizer(failingTokenSource{err: textOnly})(context.Background(), &http.Request{Header: http.Header{}}, nil)
	if OutcomeOf(err) != models.ShadowCallFailed || !strings.Contains(MessageOf(err), "not publicly reachable") {
		t.Errorf("BearerAuthorizer error = %v (%s), want a failed call saying the host is not publicly reachable", err, OutcomeOf(err))
	}
	err = BearerAuthorizer(failingTokenSource{err: errors.New("invalid_grant")})(context.Background(), &http.Request{Header: http.Header{}}, nil)
	if err == nil || strings.Contains(err.Error(), "publicly") {
		t.Errorf("BearerAuthorizer error = %v, want the usual refusal", err)
	}
}
