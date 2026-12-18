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

package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// discoveryPath is where an OpenID Connect provider publishes its discovery
// document, under its issuer.
const discoveryPath = "/.well-known/openid-configuration"

// maxDiscoveryBytes caps a discovery document.
const maxDiscoveryBytes = 1 << 20

// discoverKeysURL is the public keys address issuer's discovery document
// names. The document must name issuer as its own, so one served for another
// provider is refused.
func discoverKeysURL(ctx context.Context, client *http.Client, issuer string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(issuer, "/")+discoveryPath, nil)
	if err != nil {
		return "", errors.New("invalid issuer")
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", redact(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("answered %d", resp.StatusCode)
	}
	var doc struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxDiscoveryBytes)).Decode(&doc); err != nil {
		return "", errors.New("not a discovery document")
	}
	if doc.Issuer != issuer {
		return "", errors.New("names another issuer")
	}
	if err := CheckKeysURL(doc.JWKSURI); err != nil {
		return "", errors.New("names no usable jwks_uri")
	}
	return doc.JWKSURI, nil
}
