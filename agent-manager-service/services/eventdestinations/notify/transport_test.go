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

package notify

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/services/eventdestinations"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestNormalizeConfigRequiresVerifiedTLS(t *testing.T) {
	const smtp = "smtp://u:p@1.1.1.1:587/?fromaddress=a@x.io&toaddresses=b@x.io"
	for _, tc := range []struct {
		service, url, want string
	}{
		{"mattermost", "mattermost://1.1.1.1/token?disabletls=yes", "disabletls"},
		{"ntfy", "ntfy://1.1.1.1/topic?scheme=http", "scheme=http"},
		{"ntfy", "ntfy://1.1.1.1/topic?DisableTLSVerification=yes", "disabletlsverification"},
		{"gotify", "gotify://1.1.1.1/Aaa.bbb.ccc.ddd?disabletls=yes", "disabletls"},
		{"smtp", smtp + "&skiptlsverify=yes", "skiptlsverify"},
		{"smtp", smtp + "&usestarttls=no", "STARTTLS"},
	} {
		t.Run(tc.url, func(t *testing.T) {
			raw, err := json.Marshal(Config{Service: tc.service, URL: tc.url})
			require.NoError(t, err)
			_, err = New(false).NormalizeConfig(context.Background(), raw)
			require.ErrorIs(t, err, utils.ErrInvalidInput)
			assert.ErrorContains(t, err, tc.want)

			_, err = New(true).NormalizeConfig(context.Background(), raw)
			assert.NoError(t, err, "allowed for local development")
		})
	}
	for service, u := range map[string]string{
		"mattermost": "mattermost://1.1.1.1/token?disabletls=no",
		"ntfy":       "ntfy://1.1.1.1/topic?scheme=https",
		"smtp":       "smtp://u:p@1.1.1.1:465/?fromaddress=a@x.io&toaddresses=b@x.io&usestarttls=no&encryption=ImplicitTLS",
	} {
		raw, err := json.Marshal(Config{Service: service, URL: u})
		require.NoError(t, err)
		_, err = New(false).NormalizeConfig(context.Background(), raw)
		assert.NoError(t, err, u)
	}
}

// A destination saved before the check is not sent to without TLS either.
func TestDeliverRefusesPlainHTTP(t *testing.T) {
	d := New(false)
	d.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("the request must not be sent")
		return nil, io.EOF
	})}
	res := d.Deliver(context.Background(), eventdestinations.Destination{
		Config: json.RawMessage(`{"service":"ntfy"}`), Secret: "ntfy://ntfy.example.com/topic?scheme=http",
	}, message(t))
	require.ErrorContains(t, res.Err, "must use TLS")
	assert.False(t, res.Retryable)
}

func TestHTTPSRedirect(t *testing.T) {
	check := httpsRedirect(func(*http.Request, []*http.Request) error { return nil })
	plain := httptest.NewRequest(http.MethodPost, "http://example.com/", nil)
	secure := httptest.NewRequest(http.MethodPost, "https://example.com/", nil)
	require.ErrorIs(t, check(plain, nil), errNotHTTPS)
	require.NoError(t, check(secure, nil))
}

func TestDeliverRetriesOnlyWhatMaySucceed(t *testing.T) {
	const bot = "slack://xoxb:123456789012-1234567890123-4mt0t4l1YL3g1T5L4cK70k3N@C001CH4NN3L"
	for _, tc := range []struct {
		name, service, url string
		status             int
		body               string
		wantStatus         int
		retryable          bool
	}{
		{"unauthorized", "ntfy", sampleURLs["ntfy"], http.StatusUnauthorized, `{}`, http.StatusUnauthorized, false},
		{"not found", "discord", sampleURLs["discord"], http.StatusNotFound, `{}`, http.StatusNotFound, false},
		{"rate limited", "ntfy", sampleURLs["ntfy"], http.StatusTooManyRequests, `{}`, http.StatusTooManyRequests, true},
		{"timed out", "ntfy", sampleURLs["ntfy"], http.StatusRequestTimeout, `{}`, http.StatusRequestTimeout, true},
		{"server error", "ntfy", sampleURLs["ntfy"], http.StatusBadGateway, `{}`, http.StatusBadGateway, true},
		{"slack webhook removed", "slack", sampleURLs["slack"], http.StatusNotFound, "no_service", http.StatusNotFound, false},
		{"slack token revoked", "slack", bot, http.StatusOK, `{"ok":false,"error":"token_revoked"}`, 0, false},
		{"slack channel archived", "slack", bot, http.StatusOK, `{"ok":false,"error":"is_archived"}`, 0, false},
		{"slack internal error", "slack", bot, http.StatusOK, `{"ok":false,"error":"internal_error"}`, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := New(false)
			d.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: tc.status, Status: http.StatusText(tc.status),
					Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(tc.body)),
				}, nil
			})}
			cfg, err := json.Marshal(Config{Service: tc.service})
			require.NoError(t, err)
			res := d.Deliver(context.Background(), eventdestinations.Destination{Config: cfg, Secret: tc.url}, message(t))
			require.Error(t, res.Err)
			assert.Equal(t, tc.retryable, res.Retryable, res.Err)
			assert.Equal(t, tc.wantStatus, res.StatusCode)
		})
	}
}

// The text is not written as Markdown, so a URL asking for it is overridden.
func TestDeliverNtfySendsPlainText(t *testing.T) {
	d := New(false)
	contentType := ""
	d.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		contentType = r.Header.Get("Content-Type")
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	})}
	cfg, err := json.Marshal(Config{Service: "ntfy"})
	require.NoError(t, err)
	res := d.Deliver(context.Background(), eventdestinations.Destination{Config: cfg, Secret: "ntfy://ntfy.sh/topic?markdown=yes"}, message(t))
	require.NoError(t, res.Err)
	assert.Equal(t, "text/plain; charset=utf-8", contentType)
}

func TestAttemptClientRetriesAMixedFailure(t *testing.T) {
	var c attemptClient
	c.failed(http.StatusForbidden, true)
	_, refused := c.outcome()
	assert.True(t, refused)
	c.failed(0, false)
	status, refused := c.outcome()
	assert.False(t, refused, "one of the requests may still succeed")
	assert.Equal(t, http.StatusForbidden, status)
}

// smtpServer answers one SMTP session, over TLS after STARTTLS when it has a
// certificate, and reports the commands it got.
func smtpServer(t *testing.T, cert *tls.Certificate) (net.Conn, <-chan []string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	commands := make(chan []string, 1)
	go func() {
		var got []string
		defer func() { commands <- got }()
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = fmt.Fprint(conn, "220 mock\r\n")
		r := bufio.NewReader(conn)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			got = append(got, strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(line, "EHLO") && cert != nil:
				_, _ = fmt.Fprint(conn, "250-mock\r\n250 STARTTLS\r\n")
			case strings.HasPrefix(line, "STARTTLS"):
				_, _ = fmt.Fprint(conn, "220 go\r\n")
				conn = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*cert}, MinVersion: tls.VersionTLS12})
				r = bufio.NewReader(conn)
			default:
				_, _ = fmt.Fprint(conn, "250 OK\r\n")
			}
		}
	}()
	conn, err := net.Dial("tcp", listener.Addr().String())
	require.NoError(t, err)
	return conn, commands
}

func TestSendSMTPRequiresVerifiedTLS(t *testing.T) {
	srv := httptest.NewTLSServer(nil)
	defer srv.Close()
	cert := srv.TLS.Certificates[0] // signed by no authority the system trusts

	t.Run("no STARTTLS offered", func(t *testing.T) {
		conn, commands := smtpServer(t, nil)
		err := sendSMTP(context.Background(), conn, smtpTestConfig(t, "mail.example.com:587", "usestarttls=no"), "body", true)
		require.ErrorContains(t, err, "STARTTLS")
		require.ErrorAs(t, err, &permanentError{})
		for _, c := range <-commands {
			assert.True(t, strings.HasPrefix(c, "EHLO"), "nothing is sent without TLS, got %q", c)
		}
	})
	t.Run("certificate not verified", func(t *testing.T) {
		conn, commands := smtpServer(t, &cert)
		err := sendSMTP(context.Background(), conn, smtpTestConfig(t, "mail.example.com:587", "skiptlsverify=yes"), "body", true)
		require.ErrorContains(t, err, "STARTTLS")
		for _, c := range <-commands {
			assert.False(t, strings.HasPrefix(c, "MAIL"), "nothing is sent without TLS, got %q", c)
		}
	})
}

func TestRelaxedTransportCustomScheme(t *testing.T) {
	u, err := url.Parse("gotify+http://example.com/token")
	require.NoError(t, err)
	assert.NotEmpty(t, relaxedTransport(nil, u))
}
