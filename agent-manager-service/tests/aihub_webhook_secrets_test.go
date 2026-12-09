//go:build integration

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

package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub"
)

const webhookSecretsPath = "/m/ai-hub/webhook-secrets"

type webhookSecretVersionBody struct {
	Version      int    `json:"version"`
	MaskedSecret string `json:"maskedSecret"`
	Hash         string `json:"hash"`
	CreatedBy    string `json:"createdBy"`
}

type webhookSecretBody struct {
	ID          string                     `json:"id"`
	Name        string                     `json:"name"`
	Type        string                     `json:"type"`
	ReferenceID string                     `json:"referenceId"`
	CreatedBy   string                     `json:"createdBy"`
	Versions    []webhookSecretVersionBody `json:"versions"`
	Secret      string                     `json:"secret"`
}

// signedDelivery is a plan delivery signed with secret, naming the organization by ref, as a portal sends it.
func signedDelivery(t *testing.T, secret, ref, eventType string, data map[string]any) *http.Request {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"event_id": uuid.NewString(), "event_type": eventType, "occurred_at": time.Now().UTC().Format(time.RFC3339Nano),
		"org": map[string]any{"ref_id": ref}, "aggregate_type": "subscription_plan",
		"secret_hash": aihub.SecretHash(secret), "encrypted_fields": []string{}, "data": data,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, aihub.WebhookRoutePath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(aihub.DefaultWebhookSignatureHeader, aihub.Sign(secret, body, time.Now()))
	return req
}

// unhashedDelivery is a plan delivery signed with secret that names no secret (no secret_hash).
func unhashedDelivery(t *testing.T, secret, ref, handle string) *http.Request {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"event_id": uuid.NewString(), "event_type": "subscription_plan.created",
		"occurred_at": time.Now().UTC().Format(time.RFC3339Nano), "org": map[string]any{"ref_id": ref},
		"aggregate_type": "subscription_plan", "encrypted_fields": []string{}, "data": portalPlan(handle),
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, aihub.WebhookRoutePath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(aihub.DefaultWebhookSignatureHeader, aihub.Sign(secret, body, time.Now()))
	return req
}

func portalPlan(handle string) map[string]any {
	return map[string]any{"handle": handle, "display_name": handle, "pricing": nil}
}

// TestWebhookSecrets drives the organizations' webhook secrets through the module's API, and the deliveries they
// sign through the receiver: several portals sending to one organization,
// two organizations whose portals send the same reference, rotation, and deletion.
func TestWebhookSecrets(t *testing.T) {
	w := newPlansWorld(t)
	ctx := context.Background()
	deactivatePlans(ctx, t, w)
	installPlans(ctx, t, w)
	suffix := uuid.NewString()[:6]
	acmePortal, acmeSecond, globexPortal := "acme-portal-"+suffix, "acme-second-"+suffix, "globex-portal-"+suffix

	create := func(h http.Handler, id string) webhookSecretBody {
		t.Helper()
		code, body := w.call(t, h, http.MethodPost, webhookSecretsPath, map[string]any{"id": id, "name": "Portal " + id})
		require.Equal(t, http.StatusCreated, code, string(body))
		created := decodeAs[webhookSecretBody](t, body)
		assert.Equal(t, "PORTAL", created.Type)
		return created
	}
	deliver := func(secret, ref, handle string) (int, string) {
		t.Helper()
		return send(t, w.internal, signedDelivery(t, secret, ref, "subscription_plan.created", portalPlan(handle)))
	}
	// planCode is what an organization gets reading the plan: 200 when it has it, 404 when it doesn't. Any other
	// answer fails the check it is used in.
	planCode := func(h http.Handler, handle string) int {
		t.Helper()
		code, _ := w.call(t, h, http.MethodGet, plansPath+"/"+handle, nil)
		return code
	}

	t.Run("changes are audited fail-closed, as credential changes", func(t *testing.T) {
		got := map[string]bool{}
		for _, r := range w.host.Routes(aihub.Name) {
			if strings.HasPrefix(r.Path, "/webhook-secrets") {
				got[r.Method+" "+r.Path] = r.AuditFailClosed
			}
			if r.Path == "/webhook-secrets/{webhookSecretId}/versions/{version}" {
				assert.Equal(t, modkit.PermissionNamespace(aihub.Name)+":"+aihub.ActionWebhookSecretVersionDelete, r.AuditAction,
					"deleting a version is its own action, though the delete permission gates it")
			}
		}
		assert.Equal(t, map[string]bool{
			"POST /webhook-secrets":                                        true,
			"GET /webhook-secrets":                                         false,
			"GET /webhook-secrets/{webhookSecretId}":                       false,
			"DELETE /webhook-secrets/{webhookSecretId}":                    true,
			"POST /webhook-secrets/{webhookSecretId}/rotate":               true,
			"DELETE /webhook-secrets/{webhookSecretId}/versions/{version}": true,
		}, got)
	})

	var acme, second, globex webhookSecretBody
	t.Run("create: the value is returned once, then only masked, with the hash deliveries name", func(t *testing.T) {
		code, body := w.call(t, w.limited, http.MethodPost, webhookSecretsPath, map[string]any{"id": acmePortal})
		assert.Equal(t, http.StatusForbidden, code, "creating one needs its permission: "+string(body))

		acme = create(w.full, acmePortal)
		require.True(t, strings.HasPrefix(acme.Secret, "whsec_"), acme.Secret)
		assert.Len(t, acme.Secret, len("whsec_")+64)
		require.Len(t, acme.Versions, 1)
		assert.Equal(t, 1, acme.Versions[0].Version)
		assert.Equal(t, aihub.SecretHash(acme.Secret), acme.Versions[0].Hash)
		assert.Equal(t, "module-tester", acme.CreatedBy)

		code, body = w.call(t, w.full, http.MethodGet, webhookSecretsPath+"/"+acmePortal, nil)
		require.Equal(t, http.StatusOK, code, string(body))
		assert.NotContains(t, string(body), acme.Secret, "a read never returns the value")
		assert.NotContains(t, string(body), `"secret"`)
		got := decodeAs[webhookSecretBody](t, body)
		assert.Equal(t, "whsec_****"+acme.Secret[len(acme.Secret)-4:], got.Versions[0].MaskedSecret)

		code, body = w.call(t, w.full, http.MethodPost, webhookSecretsPath, map[string]any{"id": acmePortal})
		assert.Equal(t, http.StatusConflict, code, string(body))
		assert.Contains(t, string(body), "WEBHOOK_SECRET_EXISTS")
		code, body = w.call(t, w.full, http.MethodPost, webhookSecretsPath, map[string]any{"id": "Not A Handle"})
		assert.Equal(t, http.StatusBadRequest, code, string(body))

		second = create(w.full, acmeSecond)
		globex = create(w.other, globexPortal)
	})

	t.Run("several portals send to one organization; the secret, not org.ref_id, decides which", func(t *testing.T) {
		code, body := deliver(acme.Secret, "default", "by-ref-"+suffix)
		require.Equal(t, http.StatusOK, code, body)
		assert.Equal(t, http.StatusOK, planCode(w.full, "by-ref-"+suffix), "the secret's organization got it")
		assert.Equal(t, http.StatusNotFound, planCode(w.other, "by-ref-"+suffix), "not the other organization")

		code, body = deliver(acme.Secret, w.org, "by-id-"+suffix)
		require.Equal(t, http.StatusOK, code, "the organization id is accepted too: "+body)

		// org.ref_id naming the other organization, or its handle, changes nothing: the secret's organization gets it.
		for name, ref := range map[string]string{"other-id": w.otherOrg, "handle": w.handle} {
			code, body = deliver(acme.Secret, ref, "ref-"+name+"-"+suffix)
			require.Equal(t, http.StatusOK, code, name+": "+body)
			assert.Equal(t, http.StatusOK, planCode(w.full, "ref-"+name+"-"+suffix), name)
			assert.Equal(t, http.StatusNotFound, planCode(w.other, "ref-"+name+"-"+suffix), name)
		}

		code, body = deliver(second.Secret, w.org, "second-"+suffix)
		require.Equal(t, http.StatusOK, code, body)
		assert.Equal(t, http.StatusOK, planCode(w.full, "second-"+suffix))

		code, body = deliver(globex.Secret, "default", "globex-"+suffix)
		require.Equal(t, http.StatusOK, code, body)
		assert.Equal(t, http.StatusOK, planCode(w.other, "globex-"+suffix))
		assert.Equal(t, http.StatusNotFound, planCode(w.full, "globex-"+suffix))
	})

	t.Run("a delivery not signed with a held secret is refused", func(t *testing.T) {
		for name, req := range map[string]*http.Request{
			"an unknown secret": signedDelivery(t, "whsec_unknown", w.org, "subscription_plan.created", portalPlan("x-"+suffix)),
			"an empty secret":   signedDelivery(t, "", w.org, "subscription_plan.created", portalPlan("x-"+suffix)),
		} {
			code, body := send(t, w.internal, req)
			assert.Equal(t, http.StatusUnauthorized, code, name+": "+body)
		}
		assert.Equal(t, http.StatusNotFound, planCode(w.full, "x-"+suffix))
		assert.Equal(t, http.StatusNotFound, planCode(w.other, "x-"+suffix))
	})

	var v2, v3 string
	t.Run("rotation: the old version signs until it is deleted; versions are capped", func(t *testing.T) {
		code, body := w.call(t, w.full, http.MethodPost, webhookSecretsPath+"/"+acmePortal+"/rotate", nil)
		require.Equal(t, http.StatusOK, code, string(body))
		rotated := decodeAs[webhookSecretBody](t, body)
		v2 = rotated.Secret
		require.NotEqual(t, acme.Secret, v2)
		require.Len(t, rotated.Versions, 2)
		assert.Equal(t, 2, rotated.Versions[0].Version, "newest first")

		for _, secret := range []string{acme.Secret, v2} {
			code, body := deliver(secret, "default", "rot-"+uuid.NewString()[:6])
			assert.Equal(t, http.StatusOK, code, body)
		}
		code, body = w.call(t, w.full, http.MethodPost, webhookSecretsPath+"/"+acmePortal+"/rotate", nil)
		require.Equal(t, http.StatusOK, code, string(body))
		v3 = decodeAs[webhookSecretBody](t, body).Secret
		code, body = w.call(t, w.full, http.MethodPost, webhookSecretsPath+"/"+acmePortal+"/rotate", nil)
		assert.Equal(t, http.StatusConflict, code, string(body))
		assert.Contains(t, string(body), "WEBHOOK_SECRET_VERSION_LIMIT")

		code, body = w.call(t, w.full, http.MethodDelete, webhookSecretsPath+"/"+acmePortal+"/versions/1", nil)
		require.Equal(t, http.StatusNoContent, code, string(body))
		code, got := deliver(acme.Secret, "default", "old-"+suffix)
		assert.Equal(t, http.StatusUnauthorized, code, "a deleted version signs nothing: "+got)
		code, got = deliver(v3, "default", "new-"+suffix)
		assert.Equal(t, http.StatusOK, code, got)

		code, body = w.call(t, w.full, http.MethodDelete, webhookSecretsPath+"/"+acmePortal+"/versions/1", nil)
		assert.Equal(t, http.StatusNotFound, code, string(body))
		code, body = w.call(t, w.full, http.MethodDelete, webhookSecretsPath+"/"+acmeSecond+"/versions/1", nil)
		assert.Equal(t, http.StatusConflict, code, string(body))
		assert.Contains(t, string(body), "WEBHOOK_SECRET_LAST_VERSION")
	})

	t.Run("delete: every version stops signing; list and read follow", func(t *testing.T) {
		code, body := w.call(t, w.other, http.MethodDelete, webhookSecretsPath+"/"+acmePortal, nil)
		assert.Equal(t, http.StatusNotFound, code, "another organization can't reach it: "+string(body))

		code, body = w.call(t, w.full, http.MethodDelete, webhookSecretsPath+"/"+acmePortal, nil)
		require.Equal(t, http.StatusNoContent, code, string(body))
		for _, secret := range []string{v2, v3} {
			code, got := deliver(secret, "default", "gone-"+uuid.NewString()[:6])
			assert.Equal(t, http.StatusUnauthorized, code, got)
		}
		code, _ = w.call(t, w.full, http.MethodGet, webhookSecretsPath+"/"+acmePortal, nil)
		assert.Equal(t, http.StatusNotFound, code)

		code, body = w.call(t, w.full, http.MethodGet, webhookSecretsPath, nil)
		require.Equal(t, http.StatusOK, code, string(body))
		var list struct {
			List  []webhookSecretBody `json:"list"`
			Count int                 `json:"count"`
		}
		require.NoError(t, json.Unmarshal(body, &list))
		var ids []string
		for _, s := range list.List {
			ids = append(ids, s.ID)
			assert.Empty(t, s.Secret)
		}
		assert.Contains(t, ids, acmeSecond)
		assert.NotContains(t, ids, acmePortal)
		assert.NotContains(t, ids, globexPortal, "only the caller's organization")
	})
}

// TestWebhookSecretsUnhashedAndBadRequests covers deliveries that name no secret_hash, which are refused, and the
// requests the webhook secrets API refuses.
func TestWebhookSecretsUnhashedAndBadRequests(t *testing.T) {
	w := newPlansWorld(t)
	ctx := context.Background()
	deactivatePlans(ctx, t, w)
	installPlans(ctx, t, w)
	suffix := uuid.NewString()[:6]

	code, body := w.call(t, w.full, http.MethodPost, webhookSecretsPath, map[string]any{"id": "plain-" + suffix})
	require.Equal(t, http.StatusCreated, code, string(body))
	plain := decodeAs[webhookSecretBody](t, body)

	t.Run("a delivery with no secret_hash is refused, even signed with a held secret", func(t *testing.T) {
		for name, req := range map[string]*http.Request{
			"the organization's id": unhashedDelivery(t, plain.Secret, w.org, "unhashed-"+suffix),
			"a handle":              unhashedDelivery(t, plain.Secret, w.handle, "unhashed-"+suffix),
		} {
			code, body := send(t, w.internal, req)
			assert.Equal(t, http.StatusUnauthorized, code, name+": "+body)
		}
		code, _ := w.call(t, w.full, http.MethodGet, plansPath+"/unhashed-"+suffix, nil)
		assert.Equal(t, http.StatusNotFound, code)
	})

	t.Run("the API refuses bad requests", func(t *testing.T) {
		raw := func(method, path, body string) (int, string) {
			t.Helper()
			req := httptest.NewRequest(method, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			return send(t, w.full, req)
		}
		code, body := raw(http.MethodPost, webhookSecretsPath, "{not json")
		assert.Equal(t, http.StatusBadRequest, code, body)
		code, body = raw(http.MethodPost, webhookSecretsPath, `{"id":"big","name":"`+strings.Repeat("a", 20<<10)+`"}`)
		assert.Equal(t, http.StatusRequestEntityTooLarge, code, body)
		code, body = raw(http.MethodPost, webhookSecretsPath, `{"id":"long-ref-`+suffix+`","referenceId":"`+strings.Repeat("r", 51)+`"}`)
		assert.Equal(t, http.StatusBadRequest, code, body)
		assert.Contains(t, body, "referenceId must be at most 50 characters")
		refID := "ref-" + suffix
		ref := "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
		code, body = raw(http.MethodPost, webhookSecretsPath, `{"id":"`+refID+`","referenceId":" `+ref+` "}`)
		require.Equal(t, http.StatusCreated, code, body)
		assert.Equal(t, ref, decodeAs[webhookSecretBody](t, []byte(body)).ReferenceID)
		gotCode, got := w.call(t, w.full, http.MethodGet, webhookSecretsPath+"/"+refID, nil)
		require.Equal(t, http.StatusOK, gotCode, string(got))
		assert.Equal(t, ref, decodeAs[webhookSecretBody](t, got).ReferenceID)
		assert.Empty(t, plain.ReferenceID, "a secret made without a referenceId has none")

		// Listing by reference returns only the secrets created with it.
		refID2 := "ref2-" + suffix
		code, body = raw(http.MethodPost, webhookSecretsPath, `{"id":"`+refID2+`","referenceId":"`+ref+`"}`)
		require.Equal(t, http.StatusCreated, code, body)
		other := "other-ref-" + suffix
		code, body = raw(http.MethodPost, webhookSecretsPath, `{"id":"`+other+`","referenceId":"`+ref+`-x"}`)
		require.Equal(t, http.StatusCreated, code, body)
		byRef := func(q string) []string {
			t.Helper()
			code, got := w.call(t, w.full, http.MethodGet, webhookSecretsPath+"?referenceId="+url.QueryEscape(q), nil)
			require.Equal(t, http.StatusOK, code, string(got))
			list := decodeAs[struct {
				List  []webhookSecretBody `json:"list"`
				Count int                 `json:"count"`
			}](t, got)
			ids := make([]string, 0, len(list.List))
			for _, s := range list.List {
				assert.Empty(t, s.Secret, "a list never carries a value")
				ids = append(ids, s.ID)
			}
			assert.Equal(t, len(ids), list.Count)
			return ids
		}
		// Ordered by handle in the database's collation, which differs between databases.
		assert.ElementsMatch(t, []string{refID, refID2}, byRef(ref))
		assert.Equal(t, []string{other}, byRef(ref+"-x"))
		assert.Empty(t, byRef("no-such-ref-"+suffix))
		assert.Empty(t, byRef(strings.ToUpper(ref)), "the reference is matched case-sensitively")
		code, got = w.call(t, w.full, http.MethodGet, webhookSecretsPath+"?referenceId="+strings.Repeat("r", 51), nil)
		assert.Equal(t, http.StatusBadRequest, code, string(got))
		// A blank reference is refused rather than read as no filter, which would list every secret.
		for _, q := range []string{"", "%20%20"} {
			code, got = w.call(t, w.full, http.MethodGet, webhookSecretsPath+"?referenceId="+q, nil)
			assert.Equal(t, http.StatusBadRequest, code, "referenceId=%q: %s", q, got)
			assert.Contains(t, string(got), "referenceId must not be blank")
		}
		// The limits count characters: 50 two-byte characters are stored, listed by and returned whole.
		accented := strings.Repeat("é", 50)
		code, body = raw(http.MethodPost, webhookSecretsPath,
			`{"id":"accent-`+suffix+`","referenceId":"`+accented+`"}`)
		require.Equal(t, http.StatusCreated, code, body)
		assert.Equal(t, accented, decodeAs[webhookSecretBody](t, []byte(body)).ReferenceID)
		assert.Equal(t, []string{"accent-" + suffix}, byRef(accented))
		for _, id := range []string{refID2, other, "accent-" + suffix} {
			code, got := w.call(t, w.full, http.MethodDelete, webhookSecretsPath+"/"+id, nil)
			require.Equal(t, http.StatusNoContent, code, string(got))
		}
		// Any type is stored as given (trimmed), and a blank one is PORTAL. Only PORTAL secrets verify deliveries.
		for _, c := range []struct{ typ, want string }{{" PLANE ", "PLANE"}, {"portal", "portal"}, {"  ", "PORTAL"}} {
			typed := "typed-" + suffix
			code, body = raw(http.MethodPost, webhookSecretsPath, `{"id":"`+typed+`","type":"`+c.typ+`"}`)
			require.Equal(t, http.StatusCreated, code, body)
			created := decodeAs[webhookSecretBody](t, []byte(body))
			assert.Equal(t, c.want, created.Type)
			dc, db := send(t, w.internal, signedDelivery(t, created.Secret, w.org, "subscription_plan.created",
				portalPlan("typed-plan-"+suffix)))
			if c.want == "PORTAL" {
				assert.Equal(t, http.StatusOK, dc, "a PORTAL secret verifies deliveries: "+db)
			} else {
				assert.Equal(t, http.StatusUnauthorized, dc, c.want+" secrets don't verify deliveries: "+db)
			}
			code, got = w.call(t, w.full, http.MethodDelete, webhookSecretsPath+"/"+typed, nil)
			require.Equal(t, http.StatusNoContent, code, string(got))
		}
		code, body = raw(http.MethodPost, webhookSecretsPath, `{"id":"long-type-`+suffix+`","type":"`+strings.Repeat("t", 21)+`"}`)
		assert.Equal(t, http.StatusBadRequest, code, body)
		assert.Contains(t, body, "type must be at most 20 characters")

		for _, v := range []string{"abc", "0"} {
			code, body := w.call(t, w.full, http.MethodDelete, webhookSecretsPath+"/"+plain.ID+"/versions/"+v, nil)
			assert.Equal(t, http.StatusBadRequest, code, v+": "+string(body))
		}

		missing := webhookSecretsPath + "/missing-" + suffix
		for _, c := range []struct{ method, path string }{
			{http.MethodGet, missing},
			{http.MethodPost, missing + "/rotate"},
			{http.MethodDelete, missing},
			{http.MethodDelete, missing + "/versions/1"},
		} {
			code, body := w.call(t, w.full, c.method, c.path, nil)
			assert.Equal(t, http.StatusNotFound, code, c.method+" "+c.path+": "+string(body))
			assert.Contains(t, string(body), "WEBHOOK_SECRET_NOT_FOUND")
		}
	})
}
