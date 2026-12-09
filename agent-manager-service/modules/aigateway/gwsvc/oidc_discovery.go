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

package gwsvc

import (
	"context"
	"fmt"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/oidc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// DiscoverOIDC fetches the OpenID Connect discovery document for rawURL and
// returns its issuer and jwks_uri. rawURL may be an issuer base URL or a full
// .well-known/openid-configuration URL. The fetch is SSRF-protected (the host
// must resolve to a public IP). Client-fixable failures — a bad or unreachable
// URL, or a malformed document — wrap ssrf.ErrInvalidURL so the controller can
// map them to HTTP 400.
func (s *PlatformGatewayService) DiscoverOIDC(ctx context.Context, rawURL string) (string, string, error) {
	doc, err := oidc.Discover(ctx, rawURL, false)
	if err != nil {
		return "", "", err
	}
	if doc.Issuer == "" || doc.JWKSURI == "" {
		return "", "", fmt.Errorf("%w: discovery document is missing issuer or jwks_uri", ssrf.ErrInvalidURL)
	}
	return doc.Issuer, doc.JWKSURI, nil
}
