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

package kvv2

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/vault"
)

func newTestVault(t *testing.T, flavor Flavor, handler http.HandlerFunc) (*Vault, *[]string) {
	t.Helper()
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	v, err := New(flavor, server.URL, staticToken("token"), "")
	require.NoError(t, err)
	return v, &calls
}

func testRef() vault.Ref {
	return vault.Ref{OperationID: uuid.New(), OrgID: uuid.NewString(), SecretID: uuid.New(), OwnerKind: "test"}
}

// The API's policy grants create but not update on data paths, so the server refuses the placeholder write with 403
// once the staged value exists. Abandon must still destroy that value.
func TestAbandonDestroysAValueTheWriterStoredFirst(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		for _, refused := range []int{http.StatusBadRequest, http.StatusForbidden} {
			v, calls := newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPost:
					w.WriteHeader(refused)
				case http.MethodGet:
					_, _ = io.WriteString(w, `{"data":{"metadata":{"version":1}}}`)
				}
			})
			ref := testRef()
			path, err := v.Reserve(ref)
			require.NoError(t, err)
			require.NoError(t, v.Abandon(t.Context(), ref, path), "placeholder answered %d", refused)
			assert.Equal(t, []string{"POST /v1/secret/data/" + path, "GET /v1/secret/data/" + path, "PUT /v1/secret/destroy/" + path}, *calls)
		}
	})
}

func TestAbandonFailsWhenTheTokenCannotDestroy(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		v, calls := newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = io.WriteString(w, `{"data":{"version":1}}`)
		})
		ref := testRef()
		path, err := v.Reserve(ref)
		require.NoError(t, err)
		require.ErrorContains(t, v.Abandon(t.Context(), ref, path), "HTTP 403")
		assert.Contains(t, *calls, "PUT /v1/secret/destroy/"+path)
	})
}

// kvServer imitates a mount. With v2 it answers reads as KV v2 does, with version metadata; otherwise it returns the
// stored write body as KV v1 does. A missing key answers 404 with an empty error list in both.
func kvServer(t *testing.T, v2 bool) http.HandlerFunc {
	stored := map[string]json.RawMessage{}
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			if _, exists := stored[r.URL.Path]; exists {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			stored[r.URL.Path] = body
		case http.MethodGet:
			body, ok := stored[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"errors":[]}`))
				return
			}
			if !v2 {
				_, _ = fmt.Fprintf(w, `{"data":%s}`, body)
				return
			}
			var req writeRequest
			require.NoError(t, json.Unmarshal(body, &req))
			data, err := json.Marshal(req.Data)
			require.NoError(t, err)
			_, _ = fmt.Fprintf(w, `{"data":{"data":%s,"metadata":{"version":1}}}`, data)
		}
	}
}

func TestCheckAcceptsOnlyKVv2(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		v, calls := newTestVault(t, flavor, kvServer(t, true))
		require.NoError(t, v.Check(t.Context()), "first check creates the probe")
		path := "/v1/secret/data/amp/healthz"
		assert.Equal(t, []string{"GET " + path, "POST " + path, "GET " + path}, *calls)
		require.NoError(t, v.Check(t.Context()), "later checks read the existing probe")
		assert.Len(t, *calls, 4)

		v1, _ := newTestVault(t, flavor, kvServer(t, false))
		require.ErrorContains(t, v1.Check(t.Context()), "not KV v2")
		require.ErrorContains(t, v1.Check(t.Context()), "not KV v2", "a KV v1 probe left by an earlier check")
	})
}

func TestCheckFailures(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		for name, tc := range map[string]struct {
			status int
			body   string
			want   string
		}{
			"missing mount": {http.StatusNotFound, `{"errors":["no handler for route \"nope/data/amp/healthz\". route entry not found."]}`, "mount does not exist"},
			"deleted probe": {http.StatusNotFound, `{"data":{"metadata":{"version":1,"destroyed":false}}}`, "health probe amp/healthz is deleted"},
			"404 no body":   {http.StatusNotFound, ``, "mount does not exist"},
			"forbidden":     {http.StatusForbidden, `{"errors":["permission denied"]}`, "HTTP 403"},
			"unavailable":   {http.StatusServiceUnavailable, ``, "HTTP 503"},
			"other value":   {http.StatusOK, `{"data":{"data":{"value":"b3RoZXI="},"metadata":{"version":1}}}`, "not KV v2"},
		} {
			v, _ := newTestVault(t, flavor, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			assert.ErrorContains(t, v.Check(t.Context()), tc.want, name)
		}
	})
}

// A value is refused before it reaches the server unless its read response is sure to fit the decoder's limit.
func TestSealRefusesValuesItCouldNotReadBack(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		stored := map[string][]byte{}
		v, _ := newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/secret/data/amp/healthz" {
				_, _ = fmt.Fprintf(w, `{"data":{"data":{"value":"%s"},"metadata":{"version":1}}}`, "YW1wLWhlYWx0aHo=")
				return
			}
			switch r.Method {
			case http.MethodPost:
				var req writeRequest
				require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				stored[r.URL.Path] = req.Data.Value
				_, _ = io.WriteString(w, `{"data":{"version":1}}`)
			case http.MethodGet:
				var res readResponse
				res.Data.Data.Value = stored[r.URL.Path]
				require.NoError(t, json.NewEncoder(w).Encode(res))
			}
		})
		value := bytes.Repeat([]byte{0xff}, MaxValueBytes)
		ref := testRef()
		sealed, err := v.Seal(t.Context(), ref, value, nil)
		require.NoError(t, err)
		got, err := v.Open(t.Context(), ref, sealed)
		require.NoError(t, err, "the largest accepted value reads back")
		assert.Equal(t, value, got)

		stored = map[string][]byte{}
		_, err = v.Seal(t.Context(), testRef(), append(value, 0), nil)
		require.ErrorContains(t, err, "more than")
		assert.Empty(t, stored, "an oversized value never reaches the server")
	})
}

func TestNewTransportRules(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		for _, tt := range []struct {
			addr  string
			opts  []Option
			allow bool
		}{
			{addr: "https://openbao.example.com:8200", allow: true},
			{addr: "http://127.0.0.1:8200", allow: true},
			{addr: "http://localhost:8200", allow: true},
			{addr: "http://[::1]:8200", allow: true},
			{addr: "http://openbao.example.com:8200"},
			{addr: "http://172.17.0.2:8200"},
			{addr: "http://172.17.0.2:8200", opts: []Option{AllowInsecureHTTP()}, allow: true},
			{addr: "http://host.docker.internal:8200", opts: []Option{AllowInsecureHTTP()}, allow: true},
		} {
			_, err := New(flavor, tt.addr, staticToken("token"), "", tt.opts...)
			if tt.allow {
				assert.NoError(t, err, tt.addr)
			} else {
				assert.ErrorContains(t, err, "must use HTTPS", tt.addr)
			}
		}
	})
}

// An HTTPS server is reached with certificate verification on: an untrusted
// certificate fails, and redirects are not followed.
func TestHTTPSKeepsVerificationAndRefusesRedirects(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		var targetHits atomic.Int32
		target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			targetHits.Add(1)
		}))
		t.Cleanup(target.Close)
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
		}))
		t.Cleanup(server.Close)
		v, err := New(flavor, server.URL, staticToken("token"), "")
		require.NoError(t, err)
		err = v.Check(context.Background())
		var certificateErr *tls.CertificateVerificationError
		require.ErrorAs(t, err, &certificateErr)

		v.client.Transport = server.Client().Transport
		err = v.Check(context.Background())
		require.Error(t, err, "a redirect is an error, not followed")
		require.Zero(t, targetHits.Load(), "the redirect target must not be contacted")
	})
}

func TestNewRejectsBadTokenAndMount(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		_, err := StaticToken(flavor, " ")
		require.Error(t, err)
		_, err = StaticToken(flavor, "a\nb")
		require.Error(t, err)
		_, err = New(flavor, "http://127.0.0.1:8200", staticToken("token"), "kv/nested")
		require.Error(t, err)
		v, err := New(flavor, "http://127.0.0.1:8200", staticToken("token"), "kv")
		require.NoError(t, err)
		assert.Equal(t, flavor.Provider, v.Provider())
	})
}

func TestReferencesMustMatchTheSecret(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		v, calls := newTestVault(t, flavor, func(http.ResponseWriter, *http.Request) {})
		ctx := context.Background()
		ref := testRef()

		bad := ref
		bad.OrgID = "not-a-uuid"
		_, err := v.Reserve(bad)
		require.Error(t, err)
		noOp := ref
		noOp.OperationID = uuid.Nil
		_, err = v.Reserve(noOp)
		require.Error(t, err)
		_, err = v.Seal(ctx, bad, []byte("x"), nil)
		require.Error(t, err)

		other, err := v.Reserve(testRef())
		require.NoError(t, err)
		_, err = v.Open(ctx, ref, vault.Sealed{Ciphertext: nil, KeyID: "", ExternalRef: other})
		require.Error(t, err)
		require.Error(t, v.Destroy(ctx, ref, vault.Sealed{Ciphertext: nil, KeyID: "", ExternalRef: other}))
		require.Error(t, v.Abandon(ctx, ref, other))
		_, err = v.Open(ctx, bad, vault.Sealed{Ciphertext: nil, KeyID: "", ExternalRef: other})
		require.Error(t, err)
		require.Empty(t, *calls, "a mismatched reference must not reach the server")
	})
}

func TestSealOpenDestroyRoundTrip(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		stored := map[string][]byte{}
		v, calls := newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/secret/data/amp/healthz" {
				_, _ = fmt.Fprintf(w, `{"data":{"data":{"value":"%s"},"metadata":{"version":1}}}`, "YW1wLWhlYWx0aHo=")
				return
			}
			switch r.Method {
			case http.MethodPost:
				var body writeRequest
				require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				stored[r.URL.Path] = body.Data.Value
				_, _ = io.WriteString(w, `{"data":{"version":1}}`)
			case http.MethodGet:
				require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": secretData{Value: stored[r.URL.Path]}}}))
			}
		})
		ctx := context.Background()
		ref := testRef()
		_, err := v.Seal(ctx, ref, nil, nil)
		require.ErrorIs(t, err, vault.ErrEmptyValue)

		sealed, err := v.Seal(ctx, ref, []byte("secret"), nil)
		require.NoError(t, err)
		got, err := v.Open(ctx, ref, sealed)
		require.NoError(t, err)
		assert.Equal(t, []byte("secret"), got)
		require.NoError(t, v.Destroy(ctx, ref, sealed))
		assert.Equal(t, "DELETE /v1/secret/metadata/"+sealed.ExternalRef, (*calls)[len(*calls)-1])
	})
}

func TestOpenAndSealFailures(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		ctx := context.Background()
		ref := testRef()
		path, err := (&Vault{}).Reserve(ref)
		require.NoError(t, err)

		cases := map[string]http.HandlerFunc{
			"server error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
			"bad json":     func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{") },
			"no value":     func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"data":{"data":{}}}`) },
		}
		for name, handler := range cases {
			t.Run(name, func(t *testing.T) {
				v, _ := newTestVault(t, flavor, handler)
				_, err := v.Open(ctx, ref, vault.Sealed{Ciphertext: nil, KeyID: "", ExternalRef: path})
				require.Error(t, err)
			})
		}

		v, _ := newTestVault(t, flavor, cases["server error"])
		_, err = v.Seal(ctx, ref, []byte("x"), nil)
		require.Error(t, err)
		require.Error(t, v.Abandon(ctx, ref, path), "a write failure other than 400 or 403 is returned")
	})
}

func TestRequestReportsTransportErrors(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		v, err := New(flavor, server.URL, staticToken("token"), "")
		require.NoError(t, err)
		server.Close()
		require.Error(t, v.Check(context.Background()))
		require.Error(t, v.request(context.Background(), "BAD METHOD", "/x", nil, nil))
		require.Error(t, v.request(context.Background(), http.MethodPost, "/x", func() {}, nil))
	})
}

func TestCheckReportsMissingMountAndProbeFailures(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		v, _ := newTestVault(t, flavor, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"errors":["no handler for route"]}`)
		})
		require.ErrorContains(t, v.Check(context.Background()), "mount does not exist")

		v, _ = newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"errors":[]}`)
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
		})
		require.ErrorContains(t, v.Check(context.Background()), "create the "+flavor.Product+" health probe")
	})
}

// capabilitiesServer is a KV v2 server that answers sys/capabilities-self with caps for each kind of path.
func capabilitiesServer(t *testing.T, caps map[string][]string) http.HandlerFunc {
	kv := kvServer(t, true)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sys/capabilities-self" {
			kv(w, r)
			return
		}
		var body struct {
			Paths []string `json:"paths"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		out := map[string][]string{}
		for _, p := range body.Paths {
			for kind, granted := range caps {
				if strings.HasPrefix(p, "secret/"+kind+"/amp/") && strings.Count(p, "/") == 5 {
					out[p] = granted
				}
			}
			if _, ok := out[p]; !ok {
				out[p] = []string{"deny"}
			}
		}
		require.NoError(t, json.NewEncoder(w).Encode(out))
	}
}

func TestCheckWriteNeedsEveryWriteCapability(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		full := map[string][]string{"data": {"create", "read"}, "destroy": {"update"}, "metadata": {"delete"}}
		v, _ := newTestVault(t, flavor, capabilitiesServer(t, full))
		require.NoError(t, v.CheckWrite(context.Background()))

		v, _ = newTestVault(t, flavor, capabilitiesServer(t, map[string][]string{"data": {"root"}, "destroy": {"root"}, "metadata": {"root"}}))
		require.NoError(t, v.CheckWrite(context.Background()), "root grants everything")

		// The probe exists and reads back, so Check passes, but saves and cleanup would fail.
		readOnly := map[string][]string{"data": {"create", "read"}}
		v, _ = newTestVault(t, flavor, capabilitiesServer(t, readOnly))
		require.NoError(t, v.Check(context.Background()))
		err := v.CheckWrite(context.Background())
		require.ErrorContains(t, err, "lacks update on destroy, delete on metadata")

		v, _ = newTestVault(t, flavor, capabilitiesServer(t, map[string][]string{"data": {"read"}, "destroy": {"update"}, "metadata": {"delete"}}))
		require.NoError(t, v.Check(context.Background()))
		require.ErrorContains(t, v.CheckWrite(context.Background()), "lacks create on data")
	})
}

func TestCheckWriteFailures(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		denied := kvServer(t, true)
		v, _ := newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/sys/capabilities-self" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			denied(w, r)
		})
		require.ErrorContains(t, v.CheckWrite(context.Background()), "capabilities")

		kv := kvServer(t, true)
		v, _ = newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/sys/capabilities-self" {
				_, _ = w.Write([]byte(`{"capabilities":["deny"]}`))
				return
			}
			kv(w, r)
		})
		require.ErrorContains(t, v.CheckWrite(context.Background()), "does not cover")

		v, _ = newTestVault(t, flavor, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
		require.ErrorContains(t, v.CheckWrite(context.Background()), "HTTP 503", "a failed read check comes first")
	})
}

func TestReaderChecksAnUninitializedMountWithoutWriting(t *testing.T) {
	for _, version := range []string{"1", "2"} {
		t.Run(version, func(t *testing.T) {
			v, calls := newTestVault(t, HashiCorpVault, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/secret/data/amp/healthz":
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"errors":[]}`))
				case "/v1/sys/internal/ui/mounts/secret/data/amp/healthz":
					_, _ = fmt.Fprintf(w, `{"data":{"path":"secret/","type":"kv","options":{"version":%q}}}`, version)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})
			local, err := vault.NewLocal(make([]byte, vault.KeySize))
			require.NoError(t, err)
			err = vault.Of(local, v).Check(t.Context())
			if version == "2" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "not KV v2")
			}
			assert.Equal(t, []string{"GET /v1/secret/data/amp/healthz", "GET /v1/sys/internal/ui/mounts/secret/data/amp/healthz"}, *calls)
		})
	}
}

func TestSealChecksMountBeforeSendingCredentials(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		v, calls := newTestVault(t, flavor, kvServer(t, false))
		_, err := v.Seal(t.Context(), testRef(), []byte("credential"), nil)
		require.ErrorContains(t, err, "not KV v2")
		for _, call := range *calls {
			assert.True(t, strings.HasSuffix(call, "/data/amp/healthz"), call)
		}
	})
}

func TestAbandonRequiresEvidenceAfterDeniedMarker(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		for _, body := range []string{`{"errors":[]}`, `{"data":{"metadata":{"version":1,"destroyed":true}}}`} {
			v, calls := newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, body)
			})
			ref := testRef()
			path, err := v.Reserve(ref)
			require.NoError(t, err)
			err = v.Abandon(t.Context(), ref, path)
			if strings.Contains(body, "destroyed") {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			assert.Len(t, *calls, 2)
		}
	})
}

func TestAbandonDestroysSoftDeletedVersion(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		v, calls := newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPost:
				w.WriteHeader(http.StatusForbidden)
			case http.MethodGet:
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"data":{"metadata":{"version":1,"destroyed":false}}}`)
			}
		})
		ref := testRef()
		path, err := v.Reserve(ref)
		require.NoError(t, err)
		require.NoError(t, v.Abandon(t.Context(), ref, path))
		assert.Contains(t, *calls, "PUT /v1/secret/destroy/"+path)
	})
}

func TestUnconfirmedVersionCannotBePublishedOrAbandoned(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		for _, body := range []string{"", `{}`, `{"data":{"version":2}}`} {
			probe := kvServer(t, true)
			v, calls := newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/amp/healthz") {
					probe(w, r)
					return
				}
				_, _ = io.WriteString(w, body)
			})
			ref := testRef()
			path, err := v.Reserve(ref)
			require.NoError(t, err)
			sealed, err := v.Seal(t.Context(), ref, []byte("test"), nil)
			require.Error(t, err)
			assert.Empty(t, sealed.ExternalRef)
			require.Error(t, v.Abandon(t.Context(), ref, path))
			assert.NotContains(t, *calls, "PUT /v1/secret/destroy/"+path)
		}
	})
}

func TestSealVerifiesMountAfterProbeDeletion(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		for _, version := range []string{"1", "2", ""} {
			v, calls := newTestVault(t, flavor, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/secret/data/amp/healthz":
					w.WriteHeader(http.StatusNotFound)
					_, _ = io.WriteString(w, `{"data":{"metadata":{"version":1,"destroyed":false}}}`)
				case "/v1/sys/internal/ui/mounts/secret/data/amp/healthz":
					if version == "" {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					_, _ = fmt.Fprintf(w, `{"data":{"path":"secret/","type":"kv","options":{"version":%q}}}`, version)
				default:
					_, _ = io.WriteString(w, `{"data":{"version":1}}`)
				}
			})
			sealed, err := v.Seal(t.Context(), testRef(), []byte("test"), nil)
			if version == "2" {
				require.NoError(t, err)
				assert.Contains(t, *calls, "POST /v1/secret/data/"+sealed.ExternalRef)
			} else {
				require.ErrorContains(t, err, "health probe amp/healthz is deleted")
				assert.Len(t, *calls, 2)
			}
		}
	})
}
