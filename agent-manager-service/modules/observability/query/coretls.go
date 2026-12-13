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

package query

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// coreTimeout bounds one call to amp-api's internal port.
const coreTimeout = 30 * time.Second

// CoreClient is the HTTP client for amp-api's internal port, which must be
// https with no login. It verifies amp-api's certificate against the system's
// trust store and coreURL's host, unless skipVerify is set.
func CoreClient(coreURL string, skipVerify bool) (*http.Client, error) {
	u, err := url.Parse(coreURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, errors.New("the core's internal URL must be https://host[:port] with no login")
	}
	return &http.Client{
		Timeout: coreTimeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS12,
				InsecureSkipVerify: skipVerify, //nolint:gosec // only when the operator sets it; serve logs a warning
			},
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		// The core's internal routes never redirect; a redirect is refused.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}
