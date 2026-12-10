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

package services

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestSameURLOrigin_NormalizationAndEdgeCases(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{
			name: "same origin with path query fragment and default https port",
			a:    "https://api.example.com/v1/mcp",
			b:    "https://API.EXAMPLE.COM:443/v2/mcp?foo=bar#frag",
			want: true,
		},
		{
			name: "same origin with default http port",
			a:    "http://api.example.com:80/mcp",
			b:    "http://api.example.com/other",
			want: true,
		},
		{
			name: "same origin IPv6 with explicit port",
			a:    "https://[::1]:8443/mcp",
			b:    "https://[::1]:8443/other",
			want: true,
		},
		{
			name: "same origin with leading-zero default https port",
			a:    "https://api.example.com/v1/mcp",
			b:    "https://api.example.com:0443/v2/mcp",
			want: true,
		},
		{
			name: "same origin with explicit and leading-zero port",
			a:    "https://api.example.com:443/mcp",
			b:    "https://api.example.com:0443/mcp",
			want: true,
		},
		{
			name: "same origin with leading-zero default http port",
			a:    "http://api.example.com/mcp",
			b:    "http://api.example.com:0080/mcp",
			want: true,
		},
		{
			name: "same origin with leading-zero non-default port",
			a:    "https://api.example.com:8443/mcp",
			b:    "https://api.example.com:08443/mcp",
			want: true,
		},
		{
			name: "different port with leading zero",
			a:    "https://api.example.com:0443/mcp",
			b:    "https://api.example.com:8443/mcp",
			want: false,
		},
		{
			name: "out-of-range port never matches",
			a:    "https://api.example.com:99999/mcp",
			b:    "https://api.example.com:99999/mcp",
			want: false,
		},
		{
			name: "different scheme",
			a:    "http://api.example.com/mcp",
			b:    "https://api.example.com/mcp",
			want: false,
		},
		{
			name: "different host",
			a:    "https://api.example.com/mcp",
			b:    "https://attacker.example.com/mcp",
			want: false,
		},
		{
			name: "different subdomain",
			a:    "https://a.example.com/mcp",
			b:    "https://b.example.com/mcp",
			want: false,
		},
		{
			name: "different non-default port",
			a:    "https://api.example.com:8443/mcp",
			b:    "https://api.example.com/mcp",
			want: false,
		},
		{
			name: "empty URL",
			a:    "",
			b:    "https://api.example.com/mcp",
			want: false,
		},
		{
			name: "malformed URL",
			a:    "://bad-url",
			b:    "https://api.example.com/mcp",
			want: false,
		},
		{
			name: "scheme-relative URLs never match",
			a:    "//api.example.com/v1",
			b:    "//api.example.com/v2",
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, sameURLOrigin(tt.a, tt.b))
		})
	}
}

func TestPrepareMCPUpstreamAuthForStorage(t *testing.T) {
	encKey := make([]byte, 32)
	for i := range encKey {
		encKey[i] = byte(i + 1)
	}
	svc := &MCPProxyService{encryptionKey: encKey}

	existingSecret, err := utils.EncryptSecretRef("old-origin-secret", encKey)
	require.NoError(t, err)
	existingAuth := &models.UpstreamAuth{
		Type:      strPtr("api-key"),
		Header:    strPtr("Authorization"),
		SecretRef: &existingSecret,
	}

	t.Run("cross-origin", func(t *testing.T) {
		t.Run("nil auth clears stored credential", func(t *testing.T) {
			got, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, nil, true)
			require.NoError(t, err)
			assert.Nil(t, got)
		})

		t.Run("type none clears stored credential", func(t *testing.T) {
			got, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, &models.UpstreamAuth{
				Type: strPtr("none"),
			}, true)
			require.NoError(t, err)
			assert.Nil(t, got)
		})

		t.Run("empty header and value clears stored credential", func(t *testing.T) {
			got, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr(""),
				Value:  strPtr(""),
			}, true)
			require.NoError(t, err)
			assert.Nil(t, got)
		})

		t.Run("header without value is rejected", func(t *testing.T) {
			_, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("Authorization"),
			}, true)
			require.Error(t, err)
			assert.ErrorIs(t, err, utils.ErrInvalidInput)
		})

		t.Run("header with empty value is rejected", func(t *testing.T) {
			_, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("Authorization"),
				Value:  strPtr(""),
			}, true)
			require.Error(t, err)
			assert.ErrorIs(t, err, utils.ErrInvalidInput)
		})

		t.Run("header with new value encrypts and replaces old secret", func(t *testing.T) {
			got, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("X-New-Key"),
				Value:  strPtr("new-origin-secret"),
			}, true)
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Nil(t, got.Value)
			require.NotNil(t, got.SecretRef)
			assert.NotEqual(t, existingSecret, *got.SecretRef)
			assert.Equal(t, "api-key", *got.Type)
			assert.Equal(t, "X-New-Key", *got.Header)

			plain, err := utils.DecryptSecretRef(*got.SecretRef, encKey)
			require.NoError(t, err)
			assert.Equal(t, "new-origin-secret", plain)
		})
	})

	t.Run("same-origin", func(t *testing.T) {
		t.Run("header without value preserves existing SecretRef as a new copy", func(t *testing.T) {
			got, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("Authorization"),
			}, false)
			require.NoError(t, err)
			require.NotNil(t, got)
			require.NotNil(t, got.SecretRef)
			assert.Equal(t, existingSecret, *got.SecretRef)
			assert.NotSame(t, existingAuth, got)
			assert.NotSame(t, existingAuth.SecretRef, got.SecretRef)
		})

		t.Run("header renamed on same origin preserves existing SecretRef", func(t *testing.T) {
			got, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("X-Custom-Key"),
			}, false)
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, "X-Custom-Key", *got.Header)
			require.NotNil(t, got.SecretRef)
			assert.Equal(t, existingSecret, *got.SecretRef)
		})

		t.Run("nil auth clears stored credential on PUT", func(t *testing.T) {
			got, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, nil, false)
			require.NoError(t, err)
			assert.Nil(t, got)
		})

		t.Run("type none clears stored credential", func(t *testing.T) {
			got, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, &models.UpstreamAuth{
				Type: strPtr("none"),
			}, false)
			require.NoError(t, err)
			assert.Nil(t, got)
		})

		t.Run("empty header and value clears stored credential", func(t *testing.T) {
			got, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr(""),
				Value:  strPtr(""),
			}, false)
			require.NoError(t, err)
			assert.Nil(t, got)
		})

		t.Run("header without value on create is rejected", func(t *testing.T) {
			_, err := svc.prepareMCPUpstreamAuthForStorage(nil, &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("Authorization"),
			}, false)
			require.Error(t, err)
			assert.ErrorIs(t, err, utils.ErrInvalidInput)
		})
	})

	t.Run("caller-supplied SecretRef is rejected", func(t *testing.T) {
		cases := []struct {
			name     string
			existing *models.UpstreamAuth
			updated  *models.UpstreamAuth
		}{
			{
				name:     "create with secretRef and nil value",
				existing: nil,
				updated: &models.UpstreamAuth{
					Type:      strPtr("api-key"),
					Header:    strPtr("Authorization"),
					SecretRef: strPtr("replayed-ciphertext"),
				},
			},
			{
				name:     "update with secretRef and empty value",
				existing: existingAuth,
				updated: &models.UpstreamAuth{
					Type:      strPtr("api-key"),
					Header:    strPtr("Authorization"),
					Value:     strPtr(""),
					SecretRef: strPtr("replayed-ciphertext"),
				},
			},
			{
				name:     "update with secretRef and non-empty value",
				existing: existingAuth,
				updated: &models.UpstreamAuth{
					Type:      strPtr("api-key"),
					Header:    strPtr("Authorization"),
					Value:     strPtr("new-secret"),
					SecretRef: strPtr("replayed-ciphertext"),
				},
			},
			{
				name:     "create with empty string secretRef",
				existing: nil,
				updated: &models.UpstreamAuth{
					Type:      strPtr("api-key"),
					Header:    strPtr("Authorization"),
					Value:     strPtr("new-secret"),
					SecretRef: strPtr(""),
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := svc.prepareMCPUpstreamAuthForStorage(tc.existing, tc.updated, false)
				require.Error(t, err)
				assert.ErrorIs(t, err, utils.ErrInvalidInput)
			})
		}
	})

	t.Run("validation errors", func(t *testing.T) {
		cases := []struct {
			name    string
			updated *models.UpstreamAuth
		}{
			{
				name: "unsupported auth type",
				updated: &models.UpstreamAuth{
					Type:   strPtr("basic"),
					Header: strPtr("Authorization"),
					Value:  strPtr("secret"),
				},
			},
			{
				name: "type none with header",
				updated: &models.UpstreamAuth{
					Type:   strPtr("none"),
					Header: strPtr("Authorization"),
				},
			},
			{
				name: "type none with value",
				updated: &models.UpstreamAuth{
					Type:  strPtr("none"),
					Value: strPtr("secret"),
				},
			},
			{
				name: "value without header",
				updated: &models.UpstreamAuth{
					Type:  strPtr("api-key"),
					Value: strPtr("secret"),
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := svc.prepareMCPUpstreamAuthForStorage(existingAuth, tc.updated, false)
				require.Error(t, err)
				assert.ErrorIs(t, err, utils.ErrInvalidInput)
			})
		}
	})
}

func TestBuildMCPEndpointsForStorage_OriginScopedAuth(t *testing.T) {
	encKey := make([]byte, 32)
	for i := range encKey {
		encKey[i] = byte(i + 7)
	}
	svc := &MCPProxyService{encryptionKey: encKey}

	existingSecret, err := utils.EncryptSecretRef("origin-a-secret", encKey)
	require.NoError(t, err)

	makeExisting := func(storedURL string) existingMCPEndpointIndex {
		return indexExistingMCPEndpoints([]models.MCPProxyEndpoint{
			{
				Handle: "primary",
				Name:   "Primary",
				Configuration: models.MCPEndpointConfig{
					Upstream: &models.UpstreamEndpoint{
						URL: storedURL,
						Auth: &models.UpstreamAuth{
							Type:      strPtr("api-key"),
							Header:    strPtr("Authorization"),
							SecretRef: &existingSecret,
						},
					},
				},
			},
		})
	}

	makeIncoming := func(nextURL string, auth *models.UpstreamAuth) []models.MCPProxyEndpointDTO {
		return []models.MCPProxyEndpointDTO{
			{
				ID:   "primary",
				Name: "Primary",
				Upstream: models.UpstreamConfig{
					Main: &models.UpstreamEndpoint{
						URL:  nextURL,
						Auth: auth,
					},
				},
			},
		}
	}

	t.Run("same-origin path and default-port change preserves SecretRef", func(t *testing.T) {
		idx := makeExisting("https://mcp.example.com/v1/mcp")
		endpoints, err := svc.buildMCPEndpointsForStorage(
			makeIncoming("https://mcp.example.com:443/v2/mcp?x=1", &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("Authorization"),
			}),
			&idx,
		)
		require.NoError(t, err)
		require.Len(t, endpoints, 1)
		require.NotNil(t, endpoints[0].config.Upstream.Auth)
		require.NotNil(t, endpoints[0].config.Upstream.Auth.SecretRef)
		assert.Equal(t, existingSecret, *endpoints[0].config.Upstream.Auth.SecretRef)
	})

	t.Run("same-origin leading-zero port header-only update preserves SecretRef", func(t *testing.T) {
		idx := makeExisting("https://mcp.example.com:443/v1/mcp")
		endpoints, err := svc.buildMCPEndpointsForStorage(
			makeIncoming("https://mcp.example.com:0443/v2/mcp", &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("Authorization"),
			}),
			&idx,
		)
		require.NoError(t, err)
		require.Len(t, endpoints, 1)
		require.NotNil(t, endpoints[0].config.Upstream.Auth)
		require.NotNil(t, endpoints[0].config.Upstream.Auth.SecretRef)
		assert.Equal(t, existingSecret, *endpoints[0].config.Upstream.Auth.SecretRef)
	})

	t.Run("cross-origin different port header-only update returns ErrInvalidInput", func(t *testing.T) {
		idx := makeExisting("https://mcp.example.com:443/v1/mcp")
		_, err := svc.buildMCPEndpointsForStorage(
			makeIncoming("https://mcp.example.com:8443/v1/mcp", &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("Authorization"),
			}),
			&idx,
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, utils.ErrInvalidInput)
	})

	t.Run("cross-origin change without value returns ErrInvalidInput", func(t *testing.T) {
		idx := makeExisting("https://mcp.example.com/v1/mcp")
		_, err := svc.buildMCPEndpointsForStorage(
			makeIncoming("https://evil.example.com/v1/mcp", &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("Authorization"),
			}),
			&idx,
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, utils.ErrInvalidInput)
	})

	t.Run("cross-origin change with nil auth clears stored auth", func(t *testing.T) {
		idx := makeExisting("https://mcp.example.com/v1/mcp")
		endpoints, err := svc.buildMCPEndpointsForStorage(
			makeIncoming("https://evil.example.com/v1/mcp", nil),
			&idx,
		)
		require.NoError(t, err)
		require.Len(t, endpoints, 1)
		assert.Nil(t, endpoints[0].config.Upstream.Auth)
	})

	t.Run("cross-origin change with new value encrypts new secret", func(t *testing.T) {
		idx := makeExisting("https://mcp.example.com/v1/mcp")
		endpoints, err := svc.buildMCPEndpointsForStorage(
			makeIncoming("https://partner.example.com/mcp", &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("Authorization"),
				Value:  strPtr("partner-secret"),
			}),
			&idx,
		)
		require.NoError(t, err)
		require.Len(t, endpoints, 1)
		require.NotNil(t, endpoints[0].config.Upstream.Auth)
		require.NotNil(t, endpoints[0].config.Upstream.Auth.SecretRef)
		assert.NotEqual(t, existingSecret, *endpoints[0].config.Upstream.Auth.SecretRef)

		plain, err := utils.DecryptSecretRef(*endpoints[0].config.Upstream.Auth.SecretRef, encKey)
		require.NoError(t, err)
		assert.Equal(t, "partner-secret", plain)
	})

	t.Run("empty stored URL with stored auth fails closed", func(t *testing.T) {
		idx := makeExisting("")
		_, err := svc.buildMCPEndpointsForStorage(
			makeIncoming("https://mcp.example.com/v1/mcp", &models.UpstreamAuth{
				Type:   strPtr("api-key"),
				Header: strPtr("Authorization"),
			}),
			&idx,
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, utils.ErrInvalidInput)
	})
}

func TestMCPProxyService_FetchServerInfo_RejectsSecretRef(t *testing.T) {
	svc := &MCPProxyService{}
	_, err := svc.FetchServerInfo(context.Background(), "org-uuid", "user-id", &models.MCPServerInfoFetchRequest{
		URL: strPtr("https://mcp.example.com/mcp"),
		Auth: &models.UpstreamAuth{
			Type:      strPtr("api-key"),
			Header:    strPtr("Authorization"),
			SecretRef: strPtr("replayed-ciphertext"),
		},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, utils.ErrInvalidInput)
}
