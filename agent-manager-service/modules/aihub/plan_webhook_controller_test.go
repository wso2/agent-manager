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

package aihub

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

const testSecret = "s3cret-shared-with-the-sender"

func TestVerifySignature(t *testing.T) {
	body := []byte(`{"event_id":"e1"}`)
	now := time.Unix(1_800_000_000, 0)
	good := Sign(testSecret, body, now)

	assert.NoError(t, verifySignature(testSecret, good, body, 5*time.Minute, now))
	assert.NoError(t, verifySignature(testSecret, good, body, 5*time.Minute, now.Add(4*time.Minute)))
	assert.ErrorIs(t, verifySignature(testSecret, good, body, 5*time.Minute, now.Add(6*time.Minute)),
		errTimestampOutOfTolerance, "a stale signature is a possible replay")
	assert.ErrorIs(t, verifySignature(testSecret, good, body, 5*time.Minute, now.Add(-6*time.Minute)),
		errTimestampOutOfTolerance, "so is a future-dated one")
	assert.ErrorIs(t, verifySignature("another-secret", good, body, 5*time.Minute, now), errSignatureInvalid)
	assert.ErrorIs(t, verifySignature(testSecret, good, []byte(`{"event_id":"e2"}`), 5*time.Minute, now),
		errSignatureInvalid, "the signature covers the body")
	assert.ErrorIs(t, verifySignature(testSecret, "", body, 5*time.Minute, now), errSignatureMissing)
	assert.ErrorIs(t, verifySignature(testSecret, "t=abc,v1=00", body, 5*time.Minute, now), errSignatureInvalid)
	assert.ErrorIs(t, verifySignature(testSecret, "v1=00", body, 5*time.Minute, now), errSignatureInvalid)
}

func TestSecretHash(t *testing.T) {
	h := SecretHash(testSecret)
	assert.Len(t, h, 64, "hex SHA3-256")
	assert.Equal(t, h, SecretHash(testSecret))
	assert.NotEqual(t, h, SecretHash(testSecret+"x"))
	assert.Equal(t, strings.ToLower(h), h)
}

// Only an organization's webhook secret signs: there is no secret shared by every organization, so a delivery
// naming a secret this receiver doesn't hold is refused, whatever organization it names.
func TestAuthenticate(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	org := uuid.NewString()
	portal := webhookSigner{Secret: testSecret, OrgID: org}
	r := &webhookReceiver{
		cfg:     webhookConfig{SignatureTolerance: time.Minute},
		secrets: stubSecrets{signers: []webhookSigner{portal}},
		core:    knownOrgs{ids: []string{org}},
		now:     func() time.Time { return now },
	}
	withHash := []byte(`{"event_id":"e1","org":{"ref_id":"` + org + `"},"secret_hash":"` + SecretHash(testSecret) + `"}`)
	signer, err := r.authenticate(ctx, Sign(testSecret, withHash, now), withHash)
	require.NoError(t, err)
	assert.Equal(t, portal, signer)

	otherHash := []byte(`{"event_id":"e1","org":{"ref_id":"` + org + `"},"secret_hash":"` + SecretHash("other") + `"}`)
	_, err = r.authenticate(ctx, Sign("other", otherHash, now), otherHash)
	assert.ErrorIs(t, err, errSignatureInvalid, "a delivery naming a secret this receiver doesn't hold is refused")

	noHash := []byte(`{"event_id":"e1","org":{"ref_id":"` + org + `"}}`)
	_, err = r.authenticate(ctx, Sign(testSecret, noHash, now), noHash)
	assert.ErrorIs(t, err, errSignatureInvalid, "a delivery naming no secret_hash is refused, whatever org it names")

	noOrg := []byte(`{"event_id":"e1","secret_hash":"` + SecretHash(testSecret) + `"}`)
	signer, err = r.authenticate(ctx, Sign(testSecret, noOrg, now), noOrg)
	require.NoError(t, err, "the envelope's org isn't needed: the secret decides the organization")
	assert.Equal(t, portal, signer)

	_, err = r.orgOf(ctx, webhookSigner{Secret: testSecret})
	assert.ErrorIs(t, err, errOrganizationNotFound, "a secret of no organization names none")
	_, err = (&webhookReceiver{cfg: r.cfg, now: r.now}).authenticate(ctx, Sign(testSecret, withHash, now), withHash)
	assert.ErrorIs(t, err, errSignatureInvalid, "with no secrets held, nothing verifies")
}

// stubSecrets holds organizations' webhook secrets in memory, as the receiver reads them.
type stubSecrets struct {
	signers []webhookSigner
	err     error
}

func (s stubSecrets) signerByHash(_ context.Context, hash string) (webhookSigner, bool, error) {
	if s.err != nil {
		return webhookSigner{}, false, s.err
	}
	// secret_hash is unique in the database, so the stub returns the first match.
	for _, sg := range s.signers {
		if SecretHash(sg.Secret) == hash {
			return sg, true, nil
		}
	}
	return webhookSigner{}, false, nil
}

// An organization's webhook secret signs only for that organization: the secret_hash alone finds the secret and its
// organization, whatever org.ref_id says.
func TestAuthenticateWithOrganizationSecrets(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	acme, globex := uuid.NewString(), uuid.NewString()
	acmePortal := webhookSigner{Secret: "whsec_acme", OrgID: acme}
	acmeSecondPortal := webhookSigner{Secret: "whsec_acme2", OrgID: acme}
	globexPortal := webhookSigner{Secret: "whsec_globex", OrgID: globex}
	r := &webhookReceiver{
		cfg:     webhookConfig{SignatureTolerance: time.Minute},
		secrets: stubSecrets{signers: []webhookSigner{acmePortal, acmeSecondPortal, globexPortal}},
		core:    knownOrgs{ids: []string{acme, globex}},
		now:     func() time.Time { return now },
	}
	body := func(ref, secret string) []byte {
		return []byte(`{"event_id":"e1","org":{"ref_id":"` + ref + `"},"secret_hash":"` + SecretHash(secret) + `"}`)
	}

	t.Run("the secret a delivery names verifies it and fixes the organization, whatever org.ref_id is", func(t *testing.T) {
		for _, tc := range []struct {
			signer webhookSigner
			ref    string
		}{
			{acmePortal, "default"},
			{acmePortal, acme},
			{acmePortal, ""},
			{acmeSecondPortal, acme},
			{globexPortal, "globex"},
			{globexPortal, globex},
			{acmePortal, globex},
			{globexPortal, acme},
		} {
			b := body(tc.ref, tc.signer.Secret)
			signer, err := r.authenticate(ctx, Sign(tc.signer.Secret, b, now), b)
			require.NoError(t, err, tc.ref)
			assert.Equal(t, tc.signer, signer)
			org, err := r.orgOf(ctx, signer)
			require.NoError(t, err, tc.ref)
			assert.Equal(t, tc.signer.OrgID, org, tc.ref)
		}
	})

	t.Run("a secret of an organization that no longer exists signs for none", func(t *testing.T) {
		_, err := r.orgOf(ctx, webhookSigner{Secret: "whsec_gone", OrgID: uuid.NewString()})
		assert.ErrorIs(t, err, errOrganizationNotFound)
	})

	t.Run("a delivery signed with another secret than it names is refused", func(t *testing.T) {
		b := body("default", acmePortal.Secret)
		_, err := r.authenticate(ctx, Sign(globexPortal.Secret, b, now), b)
		assert.ErrorIs(t, err, errSignatureInvalid)
	})

	t.Run("an empty secret never verifies", func(t *testing.T) {
		// The provider holds a secret with no value, so the delivery's hash is found: it is refused for the
		// empty value, not as an unknown hash.
		withEmpty := &webhookReceiver{
			cfg: r.cfg, secrets: stubSecrets{signers: []webhookSigner{{Secret: "", OrgID: acme}}}, core: r.core, now: r.now,
		}
		b := body(acme, "")
		_, err := withEmpty.authenticate(ctx, Sign("", b, now), b)
		assert.ErrorIs(t, err, errSignatureInvalid, "anyone can sign with an empty secret")
	})

	t.Run("refused: no secret_hash (even signed with a held secret), or a stale signature", func(t *testing.T) {
		b := []byte(`{"event_id":"e1","org":{"ref_id":"` + globex + `"}}`)
		_, err := r.authenticate(ctx, Sign(globexPortal.Secret, b, now), b)
		assert.ErrorIs(t, err, errSignatureInvalid)
		b = body(globex, globexPortal.Secret)
		_, err = r.authenticate(ctx, Sign(globexPortal.Secret, b, now.Add(-time.Hour)), b)
		assert.ErrorIs(t, err, errTimestampOutOfTolerance)
	})

	t.Run("a failure reading the secrets is ours, not the sender's", func(t *testing.T) {
		failing := &webhookReceiver{cfg: r.cfg, secrets: stubSecrets{err: errors.New("database is down")}, now: r.now}
		b := body(acme, acmePortal.Secret)
		_, err := failing.authenticate(ctx, Sign(acmePortal.Secret, b, now), b)
		require.Error(t, err)
		assert.False(t, isClientFault(err))

		// An unsigned delivery is refused before any secret is read, so it is the sender's fault even then.
		_, err = failing.authenticate(ctx, "", b)
		assert.ErrorIs(t, err, errSignatureMissing)
		assert.True(t, isClientFault(err))
	})
}

func TestWebhookSecretValue(t *testing.T) {
	v, err := newWebhookSecretValue()
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(v, "whsec_"))
	assert.Len(t, v, len("whsec_")+64)
	other, err := newWebhookSecretValue()
	require.NoError(t, err)
	assert.NotEqual(t, v, other)
	assert.Equal(t, "whsec_****"+v[len(v)-4:], maskWebhookSecret(v))
	assert.Equal(t, "whsec_****", maskWebhookSecret("short"))
	assert.Equal(t, "webhook-secrets/abc/v2", webhookSecretPath("abc", 2))
}

func TestWebhookSecretInput(t *testing.T) {
	in := webhookSecretInput{Handle: " acme-portal "}
	require.NoError(t, in.normalize())
	assert.Equal(t, webhookSecretInput{Handle: "acme-portal", DisplayName: "acme-portal", Type: webhookSecretTypePortal}, in)
	in = webhookSecretInput{Handle: "acme-portal", Type: " PORTAL ", ReferenceID: " 0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b "}
	require.NoError(t, in.normalize())
	assert.Equal(t, webhookSecretTypePortal, in.Type)
	assert.Equal(t, "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b", in.ReferenceID)
	// Any type is kept as given, trimmed; a blank one is PORTAL.
	for _, typ := range []string{"portal", "PLANE", "gateway", strings.Repeat("t", maxWebhookSecretTypeChars)} {
		in = webhookSecretInput{Handle: "a", Type: " " + typ + " "}
		require.NoError(t, in.normalize(), typ)
		assert.Equal(t, typ, in.Type)
	}
	in = webhookSecretInput{Handle: "a", Type: "   "}
	require.NoError(t, in.normalize())
	assert.Equal(t, webhookSecretTypePortal, in.Type)
	in = webhookSecretInput{Handle: "a", ReferenceID: strings.Repeat("r", maxWebhookSecretReferenceChars)}
	require.NoError(t, in.normalize())
	// The limits count characters, not bytes.
	in = webhookSecretInput{
		Handle: "a", ReferenceID: strings.Repeat("é", maxWebhookSecretReferenceChars),
		Type: strings.Repeat("é", maxWebhookSecretTypeChars),
	}
	require.NoError(t, in.normalize())
	for name, bad := range map[string]webhookSecretInput{
		"no id":       {},
		"bad id":      {Handle: "Acme Portal"},
		"long id":     {Handle: strings.Repeat("a", maxHandleChars+1)},
		"long name":   {Handle: "a", DisplayName: strings.Repeat("n", maxWebhookSecretNameChars+1)},
		"hyphen end":  {Handle: "acme-"},
		"long type":   {Handle: "a", Type: strings.Repeat("t", maxWebhookSecretTypeChars+1)},
		"long é type": {Handle: "a", Type: strings.Repeat("é", maxWebhookSecretTypeChars+1)},
		"long é ref":  {Handle: "a", ReferenceID: strings.Repeat("é", maxWebhookSecretReferenceChars+1)},
		"long ref":    {Handle: "a", ReferenceID: strings.Repeat("r", maxWebhookSecretReferenceChars+1)},
	} {
		var v *validationError
		assert.ErrorAs(t, bad.normalize(), &v, name)
	}
}

func TestEnvelope(t *testing.T) {
	env, err := decodeEnvelope([]byte(`{"event_id":"e1","event_type":"subscription_plan.created","org":{"ref_id":"acme"},"occurred_at":"2026-11-18T10:00:00Z"}`))
	require.NoError(t, err)
	require.NoError(t, env.validate())
	assert.Equal(t, time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC), env.occurredAt())

	noOrg, err := decodeEnvelope([]byte(`{"event_id":"e1","event_type":"x"}`))
	require.NoError(t, err)
	assert.NoError(t, noOrg.validate(), "the envelope's org isn't read, so it isn't required")

	for name, body := range map[string]string{
		"no event id":   `{"event_type":"x","org":{"ref_id":"acme"}}`,
		"no event type": `{"event_id":"e1","org":{"ref_id":"acme"}}`,
	} {
		env, err := decodeEnvelope([]byte(body))
		require.NoError(t, err, name)
		assert.ErrorIs(t, env.validate(), errInvalidEnvelope, name)
	}
	_, err = decodeEnvelope([]byte(`not json`))
	assert.ErrorIs(t, err, errInvalidEnvelope)
}

func TestRequestWindowsFrom(t *testing.T) {
	got := requestWindowsFrom([]webhookLimit{
		{LimitType: "REQUEST_COUNT", LimitCount: 100, TimeUnit: "minute", TimeAmount: 0},
		{LimitType: "REQUEST_COUNT", LimitCount: -1, TimeUnit: "HOUR"},                 // unlimited
		{LimitType: "BANDWIDTH", LimitCount: 5, TimeUnit: "HOUR"},                      // unsupported
		{LimitType: "REQUEST_COUNT", LimitCount: 7, TimeUnit: "WEEK"},                  // unknown unit
		{LimitType: "REQUEST_COUNT", LimitCount: 9, TimeUnit: "MINUTE", TimeAmount: 1}, // same window length
		{LimitType: "request_count", LimitCount: 1000, TimeUnit: "DAY", TimeAmount: 1},
	})
	assert.Equal(t, []subscriptionplan.Window{{Count: 100, TimeAmount: 1, TimeUnit: "MINUTE"}, {Count: 1000, TimeAmount: 1, TimeUnit: "DAY"}}, got)
}

func TestWebhookConfigFrom(t *testing.T) {
	settings := map[string]string{}
	get := func(k string) string { return settings[k] }
	cfg, err := webhookConfigFrom(get)
	require.NoError(t, err)
	assert.True(t, cfg.Enabled, "on by default: a delivery still needs one of an organization's webhook secrets")
	assert.Equal(t, DefaultWebhookSignatureHeader, cfg.SignatureHeader)
	assert.Equal(t, 5*time.Minute, cfg.SignatureTolerance)
	assert.EqualValues(t, 1<<20, cfg.MaxBodyBytes)
	assert.Equal(t, DefaultWebhookSecretMaxVersions, cfg.SecretMaxVersions)

	settings["webhook_signature_tolerance"] = "90s"
	settings["webhook_max_body_size"] = "2048"
	settings["webhook_secret_max_versions"] = "5"
	cfg, err = webhookConfigFrom(get)
	require.NoError(t, err)
	assert.True(t, cfg.Enabled)
	assert.Equal(t, 90*time.Second, cfg.SignatureTolerance)
	assert.EqualValues(t, 2048, cfg.MaxBodyBytes)
	assert.Equal(t, 5, cfg.SecretMaxVersions)

	settings["webhook_signature_header"] = "X-Custom-Signature"
	cfg, err = webhookConfigFrom(get)
	require.NoError(t, err)
	assert.Equal(t, "X-Custom-Signature", cfg.SignatureHeader, "any HTTP header name is taken")

	settings["webhook_enabled"] = "false"
	cfg, err = webhookConfigFrom(get)
	require.NoError(t, err)
	assert.False(t, cfg.Enabled, "and can be switched off")

	// A setting that is set but invalid stops the module from activating, rather than leaving a default in place.
	for key, value := range map[string]string{
		"webhook_enabled":             "flase",
		"webhook_secret_max_versions": "1",
		"webhook_signature_tolerance": "-1m",
		"webhook_max_body_size":       "lots",
		"webhook_signature_header":    "X-Portal-Signature:",
	} {
		bad := map[string]string{key: value}
		_, err := webhookConfigFrom(func(k string) string { return bad[k] })
		require.Error(t, err, key)
		assert.Contains(t, err.Error(), key)
	}
}

func TestReceiverRejectsAlike(t *testing.T) {
	org := uuid.NewString()
	r := &webhookReceiver{
		cfg: webhookConfig{
			Enabled: true, SignatureHeader: DefaultWebhookSignatureHeader,
			SignatureTolerance: time.Minute, MaxBodyBytes: 1 << 20,
		}, secrets: stubSecrets{signers: []webhookSigner{{Secret: testSecret, OrgID: org}}},
		core: knownOrgs{ids: []string{org}}, log: slog.New(slog.DiscardHandler), now: time.Now,
	}
	// Both name a secret the receiver holds, so both reach the signature check: one has no signature, the other
	// a current timestamp with the wrong HMAC.
	body := `{"event_id":"e1","org":{"ref_id":"` + org + `"},"secret_hash":"` + SecretHash(testSecret) + `"}`
	wrong := fmt.Sprintf("t=%d,v1=%s", time.Now().Unix(), strings.Repeat("0", 64))
	for name, header := range map[string]string{"no signature": "", "wrong signature": wrong} {
		req := httptest.NewRequest(http.MethodPost, WebhookRoutePath, strings.NewReader(body))
		if header != "" {
			req.Header.Set(DefaultWebhookSignatureHeader, header)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code, name)
		assert.JSONEq(t, `{"status":"error","code":"UNAUTHORIZED","message":"Invalid or expired credentials."}`, rec.Body.String(), name)
	}
	assert.True(t, isClientFault(errSignatureInvalid))
	assert.False(t, isClientFault(errors.New("database is down")))
}

// knownOrgs answers organization lookups for the ids it holds.
type knownOrgs struct {
	modkit.CoreAPI
	ids []string
}

func (k knownOrgs) GetOrg(_ context.Context, id string) (modkit.Org, error) {
	for _, known := range k.ids {
		if known == id {
			return modkit.Org{ID: id, Handle: id}, nil
		}
	}
	return modkit.Org{}, modkit.ErrNotFound
}

// failingCore fails every organization lookup, as a database that is down would.
type failingCore struct{ modkit.CoreAPI }

func (failingCore) GetOrg(context.Context, string) (modkit.Org, error) {
	return modkit.Org{}, errors.New("database is down")
}

// A failure on this side answers 503, not 401, which would blame the sender for it.
func TestReceiverAnswersOurFailuresWithServiceUnavailable(t *testing.T) {
	org := uuid.NewString()
	r := &webhookReceiver{
		cfg: webhookConfig{
			Enabled: true, SignatureHeader: DefaultWebhookSignatureHeader,
			SignatureTolerance: time.Minute, MaxBodyBytes: 1 << 20,
		}, secrets: stubSecrets{signers: []webhookSigner{{Secret: testSecret, OrgID: org}}},
		core: failingCore{}, log: slog.New(slog.DiscardHandler), now: time.Now,
	}
	body := []byte(`{"event_id":"e1","event_type":"subscription_plan.deleted","org":{"ref_id":"` + org + `"},` +
		`"secret_hash":"` + SecretHash(testSecret) + `","data":{"handle":"gold"}}`)
	req := httptest.NewRequest(http.MethodPost, WebhookRoutePath, bytes.NewReader(body))
	req.Header.Set(DefaultWebhookSignatureHeader, Sign(testSecret, body, time.Now()))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.JSONEq(t, `{"status":"error","code":"SERVICE_UNAVAILABLE","message":"The delivery could not be processed. Retry later."}`,
		rec.Body.String())
	assert.True(t, isClientFault(errWebhookDisabled), "a disabled webhook stays a 401: a retry can't succeed")
}

// recordedAudit keeps what a request adds to its audit record.
type recordedAudit struct {
	resource []string
	details  map[string]any
}

func (a *recordedAudit) AuditDetail(key string, value any) { a.details[key] = value }
func (a *recordedAudit) AuditResource(kind, id, name string) {
	a.resource = []string{kind, id, name}
}
func (a *recordedAudit) AuditEnvironment(string)                                    {}
func (a *recordedAudit) AuditProject(string)                                        {}
func (a *recordedAudit) AuditInternalCaller(context.Context, modkit.InternalCaller) {}

// A webhook secret change names the secret by its handle and the version, and nothing of the value.
func TestWebhookSecretAuditRecord(t *testing.T) {
	rec := &recordedAudit{details: map[string]any{}}
	ctx := modkit.WithAuditScope(context.Background(), rec)
	secret := &webhookSecret{
		Handle: "acme-portal", DisplayName: "Acme portal",
		Versions: []webhookSecretVersion{{Version: 3}, {Version: 1}, {Version: 2}},
	}

	auditSecretVersion(ctx, secret.Handle, secret.DisplayName, newestVersion(secret))
	assert.Equal(t, []string{auditResourceWebhookSecret, "acme-portal", "Acme portal"}, rec.resource)
	assert.Equal(t, map[string]any{auditDetailVersion: 3}, rec.details)

	rec.details = map[string]any{}
	auditSecretVersion(ctx, "acme-portal", "acme-portal", 0)
	assert.Empty(t, rec.details, "no version, no detail")

	declared := map[string]bool{}
	for _, a := range Module().Manifest().AuditActions {
		// Publishing's portal actions are credential actions too; this checks the webhook secrets' only.
		if a.Class == "credential" && strings.HasPrefix(a.Name, "webhook_secret") {
			declared[a.Name] = a.Details[auditDetailVersion] == "count"
		}
	}
	assert.Equal(t, map[string]bool{
		PermWebhookSecretCreate: true, PermWebhookSecretRotate: true, PermWebhookSecretDelete: false,
		ActionWebhookSecretVersionDelete: true,
	}, declared, "each change is a credential action; those that make or remove a version declare it")
}

// deprecationsCore knows one organization and records the plans the webhook deprecates and deletes.
type deprecationsCore struct {
	knownOrgs
	deprecated *[]string
	deleted    *[]string
}

func (c deprecationsCore) DeprecateSubscriptionPlanFromSource(_ context.Context, orgID, origin, handle string, occurredAt time.Time) error {
	*c.deprecated = append(*c.deprecated, orgID+"/"+origin+"/"+handle+"@"+occurredAt.UTC().Format(time.RFC3339))
	return nil
}

func (c deprecationsCore) DeleteSubscriptionPlanFromSource(_ context.Context, orgID, origin, handle string, occurredAt time.Time) error {
	*c.deleted = append(*c.deleted, orgID+"/"+origin+"/"+handle+"@"+occurredAt.UTC().Format(time.RFC3339))
	return nil
}

// subscription_plan.deprecated deprecates the plan by its handle and subscription_plan.deleted deletes it, each
// dated by the portal and only for a plan that came from it (its source name).
func TestReceiverDeprecatesOnDeprecatedAndDeletesOnDeletedEvents(t *testing.T) {
	for _, eventType := range []string{EventSubscriptionPlanDeprecated, EventSubscriptionPlanDeleted} {
		t.Run(eventType, func(t *testing.T) {
			org := uuid.NewString()
			var deprecated, deleted []string
			core := deprecationsCore{knownOrgs: knownOrgs{ids: []string{org}}, deprecated: &deprecated, deleted: &deleted}
			r := &webhookReceiver{
				cfg: webhookConfig{
					Enabled: true, SignatureHeader: DefaultWebhookSignatureHeader,
					SignatureTolerance: time.Minute, MaxBodyBytes: 1 << 20, SourceName: "devportal",
				}, secrets: stubSecrets{signers: []webhookSigner{{Secret: testSecret, OrgID: org}}},
				core: core, plans: corePlans{core: func() modkit.CoreAPI { return core }},
				log: slog.New(slog.DiscardHandler), now: time.Now,
			}
			body := []byte(`{"event_id":"e1","event_type":"` + eventType + `","occurred_at":"2026-12-16T09:30:00Z",` +
				`"org":{"ref_id":"` + org + `"},"secret_hash":"` + SecretHash(testSecret) + `","data":{"handle":"gold"}}`)
			req := httptest.NewRequest(http.MethodPost, WebhookRoutePath, bytes.NewReader(body))
			req.Header.Set(DefaultWebhookSignatureHeader, Sign(testSecret, body, time.Now()))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			want, other := deprecated, deleted
			if eventType == EventSubscriptionPlanDeleted {
				want, other = deleted, deprecated
			}
			assert.Equal(t, []string{org + "/devportal/gold@2026-12-16T09:30:00Z"}, want, "by its handle, as the portal's plan")
			assert.Empty(t, other)
		})
	}
}
