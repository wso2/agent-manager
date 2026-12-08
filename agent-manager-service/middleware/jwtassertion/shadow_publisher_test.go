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

package jwtassertion

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/config"
)

const (
	shadowPublishTestScope = "amp:shadow-agent:publish"
	shadowScanTestClient   = "amp-shadow-scan-client"
)

// withScanClient sets the scan client (the client scan tokens are issued to)
// for one test.
func withScanClient(t *testing.T, clientID string) {
	t.Helper()
	cfg := config.GetConfig()
	orig := cfg.ShadowRunner.ClientID
	t.Cleanup(func() { cfg.ShadowRunner.ClientID = orig })
	cfg.ShadowRunner.ClientID = clientID
}

func TestShadowPublisherOrg(t *testing.T) {
	withIssuingClient(t, buildTestClient)
	withScanClient(t, shadowScanTestClient)
	tests := []struct {
		name   string
		claims *TokenClaims
		want   string
	}{
		{name: "no claims", claims: nil, want: ""},
		{
			name:   "scan token for an organization",
			claims: &TokenClaims{OuId: buildTestOrg, ClientID: shadowScanTestClient, Scope: shadowPublishTestScope},
			want:   buildTestOrg,
		},
		{
			name:   "token of the service's own client with only the publish scope",
			claims: &TokenClaims{OuId: buildTestOrg, ClientID: buildTestClient, Scope: shadowPublishTestScope},
			want:   "",
		},
		{
			name: "user token of an Admin, whose role holds the publish permission",
			claims: &TokenClaims{
				OuId: buildTestOrg, OuHandle: "acme", ClientID: "test-console-client", Sub: "user-1",
				Scope: shadowPublishTestScope,
			},
			want: "",
		},
		{
			name: "user token holding only the publish scope",
			claims: &TokenClaims{
				OuId: buildTestOrg, ClientID: "test-console-client", Sub: "user-1", Scope: shadowPublishTestScope,
			},
			want: "",
		},
		{
			name: "scan client with the publish scope and more",
			claims: &TokenClaims{
				OuId: buildTestOrg, ClientID: shadowScanTestClient, Scope: shadowPublishTestScope + " amp:shadow-agent:manage",
			},
			want: "",
		},
		{
			name:   "a build token is not a scan token",
			claims: &TokenClaims{OuId: buildTestOrg, ClientID: buildTestClient, Scope: buildTestScope},
			want:   "",
		},
		{
			name:   "scan client with the build scope",
			claims: &TokenClaims{OuId: buildTestOrg, ClientID: shadowScanTestClient, Scope: buildTestScope},
			want:   "",
		},
		{
			name:   "scan client without an organization",
			claims: &TokenClaims{ClientID: shadowScanTestClient, Scope: shadowPublishTestScope},
			want:   "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.claims != nil {
				ctx = ContextWithTokenClaims(ctx, tc.claims)
			}
			if got := ShadowPublisherOrg(ctx); got != tc.want {
				t.Errorf("ShadowPublisherOrg() = %q, want %q", got, tc.want)
			}
		})
	}
}

// With no scan client, or one that is the service's own client, no token is
// a scan token: there is no fallback to IDP_CLIENT_ID.
func TestShadowPublisherOrgWithoutAScanClientOfItsOwn(t *testing.T) {
	withIssuingClient(t, buildTestClient)
	for name, scanClient := range map[string]string{
		"no scan client":                        "",
		"scan client is the IDP client":         buildTestClient,
		"scan client is the IDP client, padded": " " + buildTestClient + " ",
	} {
		t.Run(name, func(t *testing.T) {
			withScanClient(t, scanClient)
			for _, client := range []string{"", buildTestClient} {
				ctx := ContextWithTokenClaims(context.Background(),
					&TokenClaims{OuId: buildTestOrg, ClientID: client, Scope: shadowPublishTestScope})
				if got := ShadowPublisherOrg(ctx); got != "" {
					t.Errorf("ShadowPublisherOrg(client %q) = %q, want \"\"", client, got)
				}
			}
		})
	}
}

func TestShadowPublisherAuthMiddleware(t *testing.T) {
	withIssuingClient(t, buildTestClient)
	withScanClient(t, shadowScanTestClient)
	reached := false
	handler := ShadowPublisherAuthMiddleware()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	serve := func(claims *TokenClaims) int {
		reached = false
		req := httptest.NewRequest(http.MethodPost, "/shadow-agent-publisher/scans/s/results", nil)
		if claims != nil {
			req = req.WithContext(ContextWithTokenClaims(req.Context(), claims))
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	refused := map[string]*TokenClaims{
		"user token with the publish scope": {
			OuId: buildTestOrg, OuHandle: "acme", ClientID: "test-console-client", Sub: "user-1", Scope: shadowPublishTestScope,
		},
		"scan client token with extra scopes": {
			OuId: buildTestOrg, ClientID: shadowScanTestClient, Scope: shadowPublishTestScope + " amp:org:view",
		},
		"token of the service's own client with only the publish scope": {
			OuId: buildTestOrg, ClientID: buildTestClient, Scope: shadowPublishTestScope,
		},
		"no claims": nil,
	}
	for name, claims := range refused {
		t.Run("refuses "+name, func(t *testing.T) {
			if code := serve(claims); code != http.StatusForbidden || reached {
				t.Fatalf("status = %d, reached = %v; want 403 and not reached", code, reached)
			}
		})
	}
	t.Run("admits a scan token", func(t *testing.T) {
		code := serve(&TokenClaims{OuId: buildTestOrg, ClientID: shadowScanTestClient, Scope: shadowPublishTestScope})
		if code != http.StatusOK || !reached {
			t.Fatalf("status = %d, reached = %v; want 200 and reached", code, reached)
		}
	})
}

// A token of the scan client is never a build token, even with the build
// scope alone: build tokens come from IDP_CLIENT_ID only.
func TestBuildClientOrgRefusesTheScanClient(t *testing.T) {
	withIssuingClient(t, buildTestClient)
	withScanClient(t, shadowScanTestClient)
	ctx := ContextWithTokenClaims(context.Background(),
		&TokenClaims{OuId: buildTestOrg, ClientID: shadowScanTestClient, Scope: buildTestScope})
	if got := BuildClientOrg(ctx); got != "" {
		t.Errorf("BuildClientOrg(scan client token) = %q, want \"\"", got)
	}
	ctx = ContextWithTokenClaims(context.Background(),
		&TokenClaims{OuId: buildTestOrg, ClientID: buildTestClient, Scope: buildTestScope})
	if got := BuildClientOrg(ctx); got != buildTestOrg {
		t.Errorf("BuildClientOrg(build token) = %q, want %q", got, buildTestOrg)
	}
}
