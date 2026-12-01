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
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha3"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/subplanv1"
)

// The webhook receiver for subscription plans made, changed or deleted elsewhere (including an MCP
// hub), so those plans are copied into Agent Manager:
//
//   - POST /m/ai-hub/webhooks/events on the internal server (no user sign-in: the request is
//     authenticated by its signature);
//   - a signature header "t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<raw body>">", with the
//     timestamp within the tolerance (replay guard);
//   - the envelope's secret_hash, the hex SHA3-256 of "<label>:<secret>", names the secret that signed
//     the delivery; it is only trusted once the signature verifies. The secret is one of an organization's
//     webhook secrets (webhook_secret_service.go), one per portal that sends to it: there is no secret shared
//     by every organization;
//   - org.ref_id names the organization: the secret's organization, by its id (the ouId in its tokens) or the
//     reference the secret was given (orgRef), such as the organization handle the portal organization's
//     reference holds for another control plane. A secret of one organization never signs for another;
//   - events subscription_plan.created / .updated (both upsert) and subscription_plan.deleted;
//   - events subscription.created / .updated / .plan_changed / .token_regenerated / .deleted, for
//     subscriptions to MCP servers (subscription_service.go); subscription.billing_updated is accepted
//     and changes nothing.
//
// A delivery the sender got wrong (signature, envelope, organization, event) is answered alike (401), so a
// caller learns nothing from the response; a failure on this side (the database, publishing the change, a
// panic) answers 503: the delivery wasn't applied (the developer portal sends each delivery once). The reason is logged.

// webhookPath is the receiver's route below the module's webhooks (Runtime.HandleWebhook).
const webhookPath = "/events"

// WebhookRoutePath is the receiver's path on the internal server, the URL path a developer portal's
// subscriber is configured with.
const WebhookRoutePath = "/m/" + Name + "/webhooks" + webhookPath

// Subscription plan event types.
const (
	EventSubscriptionPlanCreated = "subscription_plan.created"
	EventSubscriptionPlanUpdated = "subscription_plan.updated"
	EventSubscriptionPlanDeleted = "subscription_plan.deleted"
)

// Subscription event types. The event's data names the subscription, its artifact (api) and plan, and
// carries the subscription key sealed in its token field (encrypted_fields).
const (
	EventSubscriptionCreated          = "subscription.created"
	EventSubscriptionUpdated          = "subscription.updated"
	EventSubscriptionPlanChanged      = "subscription.plan_changed"
	EventSubscriptionTokenRegenerated = "subscription.token_regenerated"
	EventSubscriptionDeleted          = "subscription.deleted"
	EventSubscriptionBillingUpdated   = "subscription.billing_updated"
)

const (
	// webhookSecretHashLabel and DefaultWebhookSignatureHeader are part of the delivery protocol:
	// they must stay byte-identical to the sender's. The header can be changed with the setting
	// webhook_signature_header.
	webhookSecretHashLabel = "api-portal-webhook-secret-hash-v1"

	DefaultWebhookSignatureHeader = "X-Api-Portal-Signature"
	// DefaultWebhookSourceName is the origin of the plans the webhook copies in, unless webhook_source_name names
	// the developer portal.
	DefaultWebhookSourceName  = "developer-portal"
	defaultSignatureTolerance = 5 * time.Minute
	defaultMaxBodyBytes       = 1 << 20 // 1 MiB
)

var (
	errSignatureMissing        = errors.New("webhook signature header missing")
	errSignatureInvalid        = errors.New("webhook signature invalid")
	errTimestampOutOfTolerance = errors.New("webhook signature timestamp outside tolerance")
	errInvalidEnvelope         = errors.New("invalid webhook envelope")
	errUnsupportedEvent        = errors.New("unsupported webhook event type")
	errOrganizationNotFound    = errors.New("organization not found")
	// errWebhookDisabled refuses every delivery while webhook_enabled is false: a retry can't succeed.
	errWebhookDisabled = errors.New("the subscription plan webhook is disabled (webhook_enabled is false)")
)

// webhookConfig is the receiver's configuration, from the module's settings.
type webhookConfig struct {
	// Enabled registers nothing new: with it off (webhook_enabled false), every delivery is refused. It is on by
	// default: a delivery is still refused unless it is signed with one of an organization's webhook secrets.
	Enabled bool
	// SignatureHeader carries "t=...,v1=...".
	SignatureHeader string
	// SignatureTolerance bounds how old a signed delivery may be.
	SignatureTolerance time.Duration
	// MaxBodyBytes caps the request body.
	MaxBodyBytes int64
	// LegacySharedSecret accepts a delivery with no secret_hash (a sender that predates it), verified
	// against the webhook secrets of the organization it names. Off by default. The name is the setting's in
	// the other control planes' receivers, so a portal's operators find it under the same key.
	LegacySharedSecret bool
	// SourceName names the developer portal that sends the deliveries: the origin of the plans it creates.
	SourceName string
	// SecretMaxVersions is how many versions an organization's webhook secret keeps (webhook_secret_max_versions).
	SecretMaxVersions int
}

// headerNamePattern is an HTTP header field name: a token (RFC 9110, section 5.6.2).
var headerNamePattern = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// settings are the module's settings, read by webhookConfigFrom: the manifest declares them, so they reach the
// configuration reference (make config-docs).
var settings = []modkit.Setting{
	{Key: "webhook_enabled", Default: "true", Description: "Accept developer portal deliveries at /m/ai-hub/webhooks/events, each signed with one of an organization's webhook secrets; false refuses every delivery."},
	{Key: "webhook_secret_max_versions", Default: strconv.Itoa(DefaultWebhookSecretMaxVersions), Description: "Versions an organization's webhook secret keeps through rotation; at least 2."},
	{Key: "webhook_legacy_shared_secret", Default: "false", Description: "Accept deliveries with no secret_hash, from a portal that predates it, checked against the named organization's webhook secrets (at most 32)."},
	{Key: "webhook_signature_header", Default: DefaultWebhookSignatureHeader, Description: "The header carrying a delivery's t=...,v1=... signature; must match the portal's."},
	{Key: "webhook_signature_tolerance", Default: "5m", Description: "How far a delivery's signature time may be from the server's clock (replay protection)."},
	{Key: "webhook_max_body_size", Default: strconv.Itoa(defaultMaxBodyBytes), Description: "The largest delivery body accepted, in bytes."},
	{Key: "webhook_source_name", Default: DefaultWebhookSourceName, Description: "The origin recorded on plans the developer portal copies in."},
}

// webhookConfigFrom reads the module settings (amp.yaml modules[].config, or MODULE_AI_HUB_<KEY>). A setting that
// isn't set keeps its default; one that is set but invalid is an error, so the module doesn't activate with a
// configuration the operator didn't ask for (a misspelt webhook_enabled, say, leaving the receiver on).
func webhookConfigFrom(get func(key string) string) (webhookConfig, error) {
	cfg := webhookConfig{
		SignatureHeader:    DefaultWebhookSignatureHeader,
		SignatureTolerance: defaultSignatureTolerance,
		MaxBodyBytes:       defaultMaxBodyBytes,
		SourceName:         DefaultWebhookSourceName,
		SecretMaxVersions:  DefaultWebhookSecretMaxVersions,
		Enabled:            true,
	}
	var errs []error
	invalid := func(key, value, want string) {
		errs = append(errs, fmt.Errorf("%s: %q is not %s", key, value, want))
	}
	if v := strings.TrimSpace(get("webhook_source_name")); v != "" {
		cfg.SourceName = v
	}
	if v := strings.TrimSpace(get("webhook_signature_header")); v != "" {
		// A name that isn't an HTTP token matches no request header, so every delivery would be refused.
		if !headerNamePattern.MatchString(v) {
			invalid("webhook_signature_header", v, "an HTTP header name, such as X-Api-Portal-Signature")
		} else {
			cfg.SignatureHeader = v
		}
	}
	if v := strings.TrimSpace(get("webhook_enabled")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			invalid("webhook_enabled", v, "true or false")
		}
		cfg.Enabled = b
	}
	if v := strings.TrimSpace(get("webhook_legacy_shared_secret")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			invalid("webhook_legacy_shared_secret", v, "true or false")
		}
		cfg.LegacySharedSecret = b
	}
	if v := strings.TrimSpace(get("webhook_secret_max_versions")); v != "" {
		n, err := strconv.Atoi(v)
		// A secret always keeps a version, so with fewer than 2 it could never be rotated.
		if err != nil || n < 2 {
			invalid("webhook_secret_max_versions", v, "a whole number of at least 2")
		} else {
			cfg.SecretMaxVersions = n
		}
	}
	if v := strings.TrimSpace(get("webhook_signature_tolerance")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			invalid("webhook_signature_tolerance", v, "a positive duration, such as 5m")
		} else {
			cfg.SignatureTolerance = d
		}
	}
	if v := strings.TrimSpace(get("webhook_max_body_size")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			invalid("webhook_max_body_size", v, "a positive number of bytes")
		} else {
			cfg.MaxBodyBytes = n
		}
	}
	if err := errors.Join(errs...); err != nil {
		return webhookConfig{}, fmt.Errorf("invalid %s module settings: %w", Name, err)
	}
	return cfg, nil
}

// SecretHash returns the identifier a sender puts in the envelope's secret_hash: the lowercase
// hex SHA3-256 of "<label>:<secret>". One-way; not key material.
func SecretHash(secret string) string {
	sum := sha3.Sum256([]byte(webhookSecretHashLabel + ":" + secret))
	return hex.EncodeToString(sum[:])
}

// Sign returns the signature header value for body at t, as a sender computes it. It is used
// by tests and by anything that needs to send the receiver a delivery.
func Sign(secret string, body []byte, t time.Time) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "." + string(body)))
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

// verifySignature checks a "t=...,v1=..." header against the raw body.
func verifySignature(secret, header string, body []byte, tolerance time.Duration, now time.Time) error {
	if strings.TrimSpace(header) == "" {
		return errSignatureMissing
	}
	var tsStr, sigStr string
	for _, part := range strings.Split(header, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch strings.TrimSpace(kv[0]) {
		case "t":
			tsStr = strings.TrimSpace(kv[1])
		case "v1":
			sigStr = strings.TrimSpace(kv[1])
		}
	}
	if tsStr == "" || sigStr == "" {
		return fmt.Errorf("%w: malformed signature header", errSignatureInvalid)
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: invalid timestamp", errSignatureInvalid)
	}
	// Stale or future-dated signatures are refused (replay guard).
	if tolerance > 0 {
		delta := now.Sub(time.Unix(ts, 0))
		if delta < 0 {
			delta = -delta
		}
		if delta > tolerance {
			return errTimestampOutOfTolerance
		}
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(tsStr + "." + string(body)))
	got, err := hex.DecodeString(sigStr)
	if err != nil || !hmac.Equal(mac.Sum(nil), got) {
		return errSignatureInvalid
	}
	return nil
}

// envelope is the webhook envelope every delivery carries.
type envelope struct {
	EventID    string `json:"event_id"`
	EventType  string `json:"event_type"`
	OccurredAt string `json:"occurred_at"`
	Org        struct {
		RefID string `json:"ref_id"`
	} `json:"org"`
	// OrgID is the legacy flat org identifier, superseded by org.ref_id.
	OrgID         string          `json:"org_id"`
	AggregateType string          `json:"aggregate_type"`
	AggregateID   string          `json:"aggregate_id"`
	SchemaVersion string          `json:"schema_version"`
	SecretHash    string          `json:"secret_hash"`
	Data          json.RawMessage `json:"data"`
}

func decodeEnvelope(body []byte) (*envelope, error) {
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidEnvelope, err)
	}
	if env.Org.RefID != "" {
		env.OrgID = env.Org.RefID
	}
	return &env, nil
}

func (e *envelope) validate() error {
	switch {
	case e.EventID == "":
		return fmt.Errorf("%w: event_id is required", errInvalidEnvelope)
	case e.EventType == "":
		return fmt.Errorf("%w: event_type is required", errInvalidEnvelope)
	case e.OrgID == "":
		return fmt.Errorf("%w: org.ref_id is required", errInvalidEnvelope)
	}
	return nil
}

// occurredAt is when the change was made at the source, or now when the envelope doesn't say.
func (e *envelope) occurredAt() time.Time {
	value := strings.TrimSpace(e.OccurredAt)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t.UTC()
		}
	}
	return time.Now().UTC()
}

// planEventData is the data of subscription_plan.* events. handle is the only field on .deleted.
type planEventData struct {
	Handle      string           `json:"handle"`
	DisplayName string           `json:"display_name"`
	Description string           `json:"description"`
	Limits      []webhookLimit   `json:"limits"`
	Conditions  *[]Condition     `json:"conditions"` // absent from senders that predate conditions
	Pricing     *json.RawMessage `json:"pricing"`    // null for a free plan
}

// webhookLimit is one plan limit, as older senders describe it. limit_count -1 means unlimited.
type webhookLimit struct {
	LimitType  string `json:"limit_type"`
	LimitCount int    `json:"limit_count"`
	TimeUnit   string `json:"time_unit"`
	TimeAmount int    `json:"time_amount"`
}

// requestWindowsFrom maps REQUEST_COUNT limits to request-count windows. Unlimited,
// unsupported and repeated-length limits are skipped; a plan holds at most ten windows.
func requestWindowsFrom(limits []webhookLimit) []Window {
	var windows []Window
	seen := map[string]bool{}
	for _, l := range limits {
		if !strings.EqualFold(l.LimitType, "REQUEST_COUNT") || l.LimitCount < 1 {
			continue
		}
		unit := strings.ToUpper(strings.TrimSpace(l.TimeUnit))
		if !timeUnits[unit] {
			continue
		}
		amount := max(l.TimeAmount, 1)
		key := windowKey(amount, unit)
		if seen[key] || len(windows) == maxConditionWindows {
			continue
		}
		seen[key] = true
		windows = append(windows, Window{Count: l.LimitCount, TimeAmount: amount, TimeUnit: unit})
	}
	return windows
}

func (d *planEventData) requireHandle() error {
	d.Handle = strings.TrimSpace(d.Handle)
	if d.Handle == "" {
		return fmt.Errorf("%w: data.handle is required", errInvalidEnvelope)
	}
	if utf8.RuneCountInString(d.Handle) > maxHandleChars {
		return fmt.Errorf("%w: data.handle must be at most %d characters", errInvalidEnvelope, maxHandleChars)
	}
	return nil
}

// webhookReceiver receives the deliveries for subscription plans.
type webhookReceiver struct {
	cfg   webhookConfig
	plans *planService
	// subscriptions copies in the subscriptions made at the portal.
	subscriptions *subscriptionService
	// secrets are the organizations' webhook secrets: the only secrets a delivery may be signed with.
	secrets webhookSecrets
	core    modkit.CoreAPI
	log     *slog.Logger
	now     func() time.Time
}

// webhookCaller is how the audit record names the sender: no user signs in, the signature authenticates it.
func webhookCaller(refused string, signed bool) modkit.InternalCaller {
	return modkit.InternalCaller{
		Kind: "developer-portal", AuthMethod: "webhook-signature",
		Refused: refused, CredentialPresent: signed,
	}
}

// ServeHTTP runs the flow: size-limited read, signature check, envelope, organization, dispatch.
// The sender's faults are answered alike (401), except a signed request the plans here refuse (409, refusal); ours
// answer 503: the delivery wasn't applied. The reason is logged.
func (r *webhookReceiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			r.log.Error("webhook delivery panicked", "panic", rec)
			unavailable(w)
		}
	}()
	if err := r.receive(w, req); err != nil {
		level := slog.LevelWarn
		if !isClientFault(err) {
			level = slog.LevelError
		}
		r.log.Log(req.Context(), level, "webhook delivery rejected", "error", err, "clientIp", req.RemoteAddr)
		if errors.Is(err, errSignatureInvalid) {
			modkit.AuditInternalCaller(req.Context(),
				webhookCaller("invalid-signature", req.Header.Get(r.cfg.SignatureHeader) != ""))
		}
		if refused := refusal(err); refused != nil {
			writeJSONStatus(w, http.StatusConflict, refused)
			return
		}
		if !isClientFault(err) {
			unavailable(w)
			return
		}
		reject(w)
	}
}

// Codes of a signed delivery refused for what it asks (409), which a retry can't change.
const (
	codePlanDeprecated     = "SUBSCRIPTION_PLAN_DEPRECATED"
	codePlanOriginConflict = "SUBSCRIPTION_PLAN_ORIGIN_CONFLICT"
)

// refusal answers a signed delivery that asks for what the plans here don't allow: subscribing to a deprecated
// plan, or creating a plan with the handle of one made elsewhere. The sender is authenticated by then, so it is
// told why, and a 409 is not retried. Nil for any other error.
func refusal(err error) *errorResponse {
	switch {
	case errors.Is(err, errPlanDeprecated):
		return &errorResponse{
			Status: "error", Code: codePlanDeprecated,
			Message: "The subscription plan is deprecated: it takes no new subscriptions and can't be created again.",
		}
	case errors.Is(err, errPlanOriginConflict):
		return &errorResponse{
			Status: "error", Code: codePlanOriginConflict,
			Message: "A subscription plan with this handle was made elsewhere; create the plan with another handle.",
		}
	default:
		return nil
	}
}

func (r *webhookReceiver) receive(w http.ResponseWriter, req *http.Request) error {
	if !r.cfg.Enabled {
		return errWebhookDisabled
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, r.cfg.MaxBodyBytes))
	if err != nil {
		return fmt.Errorf("%w: body too large or unreadable: %w", errInvalidEnvelope, err)
	}
	// 1. The signature, over the raw body, with the secret the envelope names.
	signer, err := r.authenticate(req.Context(), req.Header.Get(r.cfg.SignatureHeader), body)
	if err != nil {
		return err
	}
	modkit.AuditInternalCaller(req.Context(), webhookCaller("", true))
	// 2. The envelope.
	env, err := decodeEnvelope(body)
	if err == nil {
		err = env.validate()
	}
	if err != nil {
		return err
	}
	log := r.log.With("eventId", env.EventID, "eventType", env.EventType, "orgRef", env.OrgID)
	// 3. The organization: the one the secret is for, which the envelope must name.
	orgID, err := r.orgOf(req.Context(), env.OrgID, signer)
	if err != nil {
		return err
	}
	// 4. The event. Handlers are idempotent by the plan's handle, so a repeated delivery is safe. Sealed fields
	// are opened with the secret that signed the delivery.
	if err := r.dispatch(req.Context(), orgID, signer.Secret, env); err != nil {
		return fmt.Errorf("event %s %s: %w", env.EventType, env.EventID, err)
	}
	log.Info("webhook event processed", "orgId", orgID)
	writeJSONStatus(w, http.StatusOK, map[string]string{"status": "processed"})
	return nil
}

// authenticate verifies the signature and returns the secret that made it. A delivery naming a secret_hash is
// checked against exactly the organization's webhook secret with that hash, and refused when no such secret is
// held. One with no secret_hash (legacy, when allowed) is checked against the webhook secrets of the
// organization it names, at most maxLegacyCandidates. The envelope
// is read before anything is verified, so its fields only select the secret and are never trusted. An empty
// secret never verifies: anyone can sign with it.
func (r *webhookReceiver) authenticate(ctx context.Context, header string, body []byte) (webhookSigner, error) {
	// An unsigned delivery is refused before any secret is looked up: it needs no read of the secret store.
	if strings.TrimSpace(header) == "" {
		return webhookSigner{}, errSignatureMissing
	}
	env, err := decodeEnvelope(body)
	if err != nil {
		env = &envelope{}
	}
	if env.SecretHash != "" {
		signer, err := r.signerByHash(ctx, env.SecretHash)
		if err != nil {
			return webhookSigner{}, err
		}
		return signer, verifySignature(signer.Secret, header, body, r.cfg.SignatureTolerance, r.now())
	}
	if !r.cfg.LegacySharedSecret {
		return webhookSigner{}, fmt.Errorf("%w: the delivery names no secret_hash", errSignatureInvalid)
	}
	candidates, err := r.legacyCandidates(ctx, strings.TrimSpace(env.OrgID))
	if err != nil {
		return webhookSigner{}, err
	}
	if len(candidates) == 0 {
		return webhookSigner{}, fmt.Errorf("%w: no secret for a delivery without secret_hash", errSignatureInvalid)
	}
	var lastErr error
	for _, c := range candidates {
		if lastErr = verifySignature(c.Secret, header, body, r.cfg.SignatureTolerance, r.now()); lastErr == nil {
			return c, nil
		}
		if !errors.Is(lastErr, errSignatureInvalid) {
			// A missing header or a stale timestamp fails alike for every secret.
			return webhookSigner{}, lastErr
		}
	}
	return webhookSigner{}, lastErr
}

// signerByHash finds the organization's webhook secret a secret_hash names.
func (r *webhookReceiver) signerByHash(ctx context.Context, hash string) (webhookSigner, error) {
	if r.secrets != nil {
		signer, found, err := r.secrets.signerByHash(ctx, hash)
		if err != nil {
			return webhookSigner{}, err
		}
		if found && signer.Secret != "" {
			return signer, nil
		}
	}
	return webhookSigner{}, fmt.Errorf("%w: unknown secret_hash", errSignatureInvalid)
}

// legacyCandidates are the secrets a delivery with no secret_hash may have been signed with: the webhook secrets
// of the organization it names.
func (r *webhookReceiver) legacyCandidates(ctx context.Context, ref string) ([]webhookSigner, error) {
	if r.secrets == nil || ref == "" {
		return nil, nil
	}
	signers, err := r.secrets.signersForRef(ctx, ref, maxLegacyCandidates)
	if err != nil {
		return nil, err
	}
	var candidates []webhookSigner
	for _, s := range signers {
		if s.Secret != "" {
			candidates = append(candidates, s)
		}
	}
	return candidates, nil
}

// orgOf returns the organization a delivery is for: the organization of the secret that signed it, which
// org.ref_id must name (its id, or the reference the secret was given).
func (r *webhookReceiver) orgOf(ctx context.Context, ref string, signer webhookSigner) (string, error) {
	if signer.OrgID == "" || (ref != signer.OrgID && (signer.OrgRef == "" || ref != signer.OrgRef)) {
		return "", fmt.Errorf("%w: %q is not the organization the secret is for", errOrganizationNotFound, ref)
	}
	id := signer.OrgID
	if !validID(id) {
		return "", fmt.Errorf("%w: %q is not an organization id", errOrganizationNotFound, id)
	}
	org, err := r.core.GetOrg(ctx, id)
	if errors.Is(err, modkit.ErrNotFound) {
		return "", fmt.Errorf("%w: %s", errOrganizationNotFound, id)
	}
	if err != nil {
		return "", fmt.Errorf("look up organization %s: %w", id, err)
	}
	return org.ID, nil
}

func (r *webhookReceiver) dispatch(ctx context.Context, orgID, secret string, env *envelope) error {
	switch env.EventType {
	case EventSubscriptionCreated, EventSubscriptionUpdated, EventSubscriptionPlanChanged,
		EventSubscriptionTokenRegenerated, EventSubscriptionDeleted:
		ch, err := r.subscriptionChange(env, secret)
		if err != nil {
			return err
		}
		return r.subscriptions.applyFromWebhook(ctx, orgID, ch)
	case EventSubscriptionBillingUpdated:
		// Plans here are free: billing doesn't change a subscription.
		return nil
	case EventSubscriptionPlanCreated, EventSubscriptionPlanUpdated:
		d, err := planData(env)
		if err != nil {
			return err
		}
		name := strings.TrimSpace(d.DisplayName)
		if name == "" {
			return fmt.Errorf("%w: data.display_name is required", errInvalidEnvelope)
		}
		paid := d.Pricing != nil && string(*d.Pricing) != "null"
		return r.plans.upsertFromWebhook(ctx, orgID, r.cfg.SourceName, d.Handle, name, d.Description, d.Conditions,
			requestWindowsFrom(d.Limits), paid, env.EventType == EventSubscriptionPlanCreated, env.occurredAt())
	case EventSubscriptionPlanDeleted:
		d, err := planData(env)
		if err != nil {
			return err
		}
		return r.plans.deleteFromWebhook(ctx, orgID, d.Handle, env.occurredAt())
	default:
		return fmt.Errorf("%w: %s", errUnsupportedEvent, env.EventType)
	}
}

// subscriptionEventData is the data of subscription.* events.
type subscriptionEventData struct {
	SubscriptionID string `json:"subscription_id"`
	SubscriberID   string `json:"subscriber_id"`
	Status         string `json:"status"`
	Plan           struct {
		RefID string `json:"ref_id"`
	} `json:"subscription_plan"`
	API struct {
		RefID string `json:"ref_id"`
		Type  string `json:"type"`
	} `json:"api"`
	Token json.RawMessage `json:"token"`
}

// subscriptionChange reads a subscription event: its artifact must be an MCP server (api.type Mcp, api.ref_id
// its handle here), its plan a plan handle (subscription_plan.ref_id), and a token, when present, sealed with
// secret, the secret that signed the delivery.
func (r *webhookReceiver) subscriptionChange(env *envelope, secret string) (subscriptionChange, error) {
	if len(env.Data) == 0 {
		return subscriptionChange{}, fmt.Errorf("%w: data is required for event %s", errInvalidEnvelope, env.EventType)
	}
	var d subscriptionEventData
	if err := json.Unmarshal(env.Data, &d); err != nil {
		return subscriptionChange{}, fmt.Errorf("%w: invalid data for event %s: %w", errInvalidEnvelope, env.EventType, err)
	}
	ch := subscriptionChange{
		Event:          strings.TrimPrefix(env.EventType, "subscription."),
		At:             env.occurredAt(),
		SourceID:       strings.TrimSpace(d.SubscriptionID),
		SubscriberID:   strings.TrimSpace(d.SubscriberID),
		ArtifactKind:   strings.TrimSpace(d.API.Type),
		ArtifactHandle: strings.TrimSpace(d.API.RefID),
		PlanHandle:     strings.TrimSpace(d.Plan.RefID),
		Status:         strings.TrimSpace(d.Status),
	}
	switch {
	case ch.SourceID == "":
		return ch, fmt.Errorf("%w: data.subscription_id is required", errInvalidEnvelope)
	case ch.Event == "deleted":
		return ch, nil
	case ch.ArtifactKind != subplanv1.ArtifactKindMCP:
		return ch, fmt.Errorf("%w: only MCP servers take subscriptions here, not %q", errUnsupportedEvent, ch.ArtifactKind)
	case ch.ArtifactHandle == "":
		return ch, fmt.Errorf("%w: data.api.ref_id is required", errInvalidEnvelope)
	case ch.PlanHandle == "" && (ch.Event == "created" || ch.Event == "plan_changed"):
		return ch, fmt.Errorf("%w: data.subscription_plan.ref_id is required", errInvalidEnvelope)
	}
	if len(d.Token) > 0 && string(d.Token) != "null" {
		token, err := decryptField(secret, d.Token)
		if err != nil {
			return ch, err
		}
		ch.Token = &token
	}
	return ch, nil
}

func planData(env *envelope) (*planEventData, error) {
	if len(env.Data) == 0 {
		return nil, fmt.Errorf("%w: data is required for event %s", errInvalidEnvelope, env.EventType)
	}
	var d planEventData
	if err := json.Unmarshal(env.Data, &d); err != nil {
		return nil, fmt.Errorf("%w: invalid data for event %s: %w", errInvalidEnvelope, env.EventType, err)
	}
	return &d, d.requireHandle()
}

// isClientFault reports whether a rejection was the sender's doing (401, logged at WARN) rather than ours
// (503, logged at ERROR).
func isClientFault(err error) bool {
	var v *validationError
	return errors.Is(err, errSignatureMissing) || errors.Is(err, errSignatureInvalid) ||
		errors.Is(err, errTimestampOutOfTolerance) || errors.Is(err, errInvalidEnvelope) ||
		errors.Is(err, errUnsupportedEvent) || errors.Is(err, errOrganizationNotFound) ||
		errors.Is(err, errWebhookDisabled) || errors.Is(err, errSubscriptionPlanUnknown) || errors.As(err, &v) ||
		errors.Is(err, errPlanDeprecated) || errors.Is(err, errPlanOriginConflict)
}

// reject answers a refused delivery: always 401, with nothing about why.
func reject(w http.ResponseWriter) {
	writeJSONStatus(w, http.StatusUnauthorized, errorResponse{
		Status: "error", Code: codeUnauthorized,
		Message: "Invalid or expired credentials.",
	})
}

// unavailable answers a delivery that failed on this side: 503, with nothing about why.
func unavailable(w http.ResponseWriter) {
	writeJSONStatus(w, http.StatusServiceUnavailable, errorResponse{
		Status: "error", Code: codeUnavailable,
		Message: "The delivery could not be processed. Retry later.",
	})
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
