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
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/nicholas-fedor/shoutrrr/pkg/format"
	shoutrrrsmtp "github.com/nicholas-fedor/shoutrrr/pkg/services/email/smtp"
	"github.com/nicholas-fedor/shoutrrr/pkg/types"
)

// permanentError is a failure that trying again cannot change.
type permanentError struct{ message string }

func (e permanentError) Error() string { return e.message }

var errNotHTTPS = permanentError{"the service URL must use TLS; remove the options that turn it off"}

// tlsOptions are the URL options that turn off TLS or the check of the
// server's certificate, across the offered services.
var tlsOptions = []string{"disabletls", "disabletlsverification", "insecureskipverify", "skiptlsverify"}

// relaxedTransport says which setting of a service URL would send without
// verified TLS, or returns "" when none does.
func relaxedTransport(sender types.Service, u *url.URL) string {
	if _, custom, ok := strings.Cut(u.Scheme, "+"); ok && custom == "http" {
		return "url must be an https URL"
	}
	for key, values := range u.Query() {
		key = strings.ToLower(key)
		for _, value := range values {
			if key == "scheme" && strings.EqualFold(value, "http") {
				return "url must not set scheme=http"
			}
			for _, option := range tlsOptions {
				if on, _ := format.ParseBool(value, false); on && key == option {
					return "url must not set " + option
				}
			}
		}
	}
	if s, ok := sender.(*shoutrrrsmtp.Service); ok && !s.Config.UseStartTLS && !smtpImplicitTLS(s.Config) {
		return "url must not turn STARTTLS off, unless it uses implicit TLS (encryption=ImplicitTLS)"
	}
	return ""
}

// httpsRedirect refuses a redirect that leaves https.
func httpsRedirect(next func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errNotHTTPS
		}
		return next(req, via)
	}
}

// attemptClient sends the requests of one delivery attempt and keeps how they
// went: Shoutrrr reports failures as text.
type attemptClient struct {
	next         types.HTTPClient
	requireHTTPS bool
	refusal      func(body []byte) bool

	mu     sync.Mutex
	status int
	// refused is set when a request failed for good, transient when one failed
	// and may succeed later.
	refused, transient bool
}

// maxAnswerBytes bounds how much of an answer is read to look for a refusal.
const maxAnswerBytes = 64 << 10

func (c *attemptClient) Do(req *http.Request) (*http.Response, error) {
	if c.requireHTTPS && req.URL.Scheme != "https" {
		c.failed(0, true)
		return nil, errNotHTTPS
	}
	resp, err := c.next.Do(req)
	if err != nil {
		c.failed(0, errors.Is(err, errNotHTTPS))
		return resp, err
	}
	if resp.StatusCode/100 != 2 {
		c.failed(resp.StatusCode, permanentStatus(resp.StatusCode))
		return resp, nil
	}
	if c.refusal != nil && resp.Body != nil {
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes))
		if err != nil {
			_ = resp.Body.Close()
			c.failed(0, false)
			return nil, err
		}
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(body), resp.Body), resp.Body}
		if c.refusal(body) {
			c.failed(0, true)
		}
	}
	return resp, nil
}

func (c *attemptClient) failed(status int, permanent bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if status != 0 {
		c.status = status
	}
	if permanent {
		c.refused = true
	} else {
		c.transient = true
	}
}

// outcome returns the HTTP status of the last request a service turned down, 0
// if none, and whether every failure was one that trying again cannot change.
func (c *attemptClient) outcome() (status int, refused bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status, c.refused && !c.transient
}

// permanentStatus reports whether a service answering code will answer the
// same next time: a 4xx, except those that ask to try again later.
func permanentStatus(code int) bool {
	switch code {
	case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
		return false
	}
	return code >= 400 && code < 500
}

// slackRefusal recognises an error of Slack's API that needs the token, the
// channel or the app changed. Slack answers those with HTTP 200.
func slackRefusal(body []byte) bool {
	var answer struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &answer) != nil || answer.OK {
		return false
	}
	switch answer.Error {
	case "access_denied", "account_inactive", "invalid_auth", "not_authed", "token_expired", "token_revoked",
		"no_permission", "missing_scope", "not_allowed_token_type", "org_login_required", "ekm_access_denied",
		"team_access_not_granted", "enterprise_is_restricted",
		"channel_not_found", "is_archived", "not_in_channel", "restricted_action", "user_is_restricted":
		return true
	}
	return false
}

// statusOnlyClient empties the body of a failed response, so a service that
// quotes it in its error reports only the HTTP status.
type statusOnlyClient struct {
	next types.HTTPClient
}

func (c statusOnlyClient) Do(req *http.Request) (*http.Response, error) {
	resp, err := c.next.Do(req)
	if err != nil || resp.StatusCode/100 == 2 {
		return resp, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	resp.Body = http.NoBody
	resp.ContentLength = 0
	return resp, nil
}
