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

package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// secretClaimValue is a claim value no log line, audit detail or error may carry.
const secretClaimValue = "6db0c0de-tenant-user"

// agentWithoutExternalIdentity is a platform whose agents have no identity from a trusted IdP.
func agentWithoutExternalIdentity() *repomocks.PlatformRepositoryMock {
	return agentWithIdentity(nil)
}

func agentWithIdentity(identity *models.AgentIdentity) *repomocks.PlatformRepositoryMock {
	return &repomocks.PlatformRepositoryMock{
		GetAgentFunc: func(_ context.Context, _, project, name string) (*models.AgentResponse, error) {
			return &models.AgentResponse{
				Name: name, ProjectName: project, Identity: identity,
				Provisioning: models.Provisioning{Type: string(utils.ExternalAgent)},
			}, nil
		},
	}
}

func validIdentity() *apiv1.AgentIdentity {
	return &apiv1.AgentIdentity{
		Source: string(models.AgentIdentitySourceTrustedIdP),
		Issuer: "https://login.example.com/tenant/v2.0",
		Claims: []apiv1.AgentIdentityClaim{{Claim: "tid", Value: " 72f "}, {Claim: "sub", Value: secretClaimValue}},
	}
}

// agentIDProviders serves the organization's identity providers, as the agent identity check reads them.
func agentIDProviders(idps ...models.IdentityProvider) *repomocks.IdentityProviderRepositoryMock {
	return &repomocks.IdentityProviderRepositoryMock{
		ListFunc: func(context.Context, string, repositories.Page) ([]models.IdentityProvider, int64, error) {
			return idps, int64(len(idps)), nil
		},
	}
}

// agentIDProvider is an identity provider enabled for agent identity with the given claim names.
func agentIDProvider(issuer string, claims ...string) models.IdentityProvider {
	return models.IdentityProvider{
		Handle: "entra", Config: models.IdentityProviderConfig{
			Issuer: issuer, AgentID: &models.IdentityProviderAgentID{Enabled: true, Claims: claims},
		},
	}
}

// validIdentityProviders enables the issuer and claims validIdentity uses.
func validIdentityProviders() *repomocks.IdentityProviderRepositoryMock {
	return agentIDProviders(agentIDProvider("https://login.example.com/tenant/v2.0", "sub", "tid"))
}

func storedIdentity() *models.AgentIdentity {
	return &models.AgentIdentity{
		Source: models.AgentIdentitySourceTrustedIdP, Issuer: "https://idp.example.com/",
		Claims: []models.AgentIdentityClaim{{Claim: "sub", Value: secretClaimValue}},
	}
}

func TestValidateAgentIdentity(t *testing.T) {
	got, err := validateAgentIdentity(validIdentity())
	require.NoError(t, err)
	assert.Equal(t, []models.AgentIdentityClaim{{Claim: "sub", Value: secretClaimValue}, {Claim: "tid", Value: "72f"}},
		got.Claims, "values trimmed, claims sorted")
	assert.Equal(t, "https://login.example.com/tenant/v2.0", got.Issuer)

	trailing := validIdentity()
	trailing.Issuer = "https://tenant.auth0.com/"
	got, err = validateAgentIdentity(trailing)
	require.NoError(t, err)
	assert.Equal(t, "https://tenant.auth0.com/", got.Issuer, "a trailing slash is kept: iss is compared exactly")

	tooMany := make([]apiv1.AgentIdentityClaim, 0, 11)
	for _, k := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"} {
		tooMany = append(tooMany, apiv1.AgentIdentityClaim{Claim: k, Value: "v"})
	}
	cases := []struct {
		name   string
		mutate func(*apiv1.AgentIdentity)
		field  string
	}{
		{"unknown source", func(i *apiv1.AgentIdentity) { i.Source = "acp_managed" }, "identity.source"},
		{"empty issuer", func(i *apiv1.AgentIdentity) { i.Issuer = "" }, "identity.issuer"},
		{"http issuer", func(i *apiv1.AgentIdentity) { i.Issuer = "http://idp.example.com" }, "identity.issuer"},
		{"relative issuer", func(i *apiv1.AgentIdentity) { i.Issuer = "idp.example.com" }, "identity.issuer"},
		{"no host", func(i *apiv1.AgentIdentity) { i.Issuer = "https:///path" }, "identity.issuer"},
		{"user info", func(i *apiv1.AgentIdentity) { i.Issuer = "https://u:p@idp.example.com" }, "identity.issuer"},
		{"query", func(i *apiv1.AgentIdentity) { i.Issuer = "https://idp.example.com/?a=b" }, "identity.issuer"},
		{"empty query", func(i *apiv1.AgentIdentity) { i.Issuer = "https://idp.example.com/?" }, "identity.issuer"},
		{"fragment", func(i *apiv1.AgentIdentity) { i.Issuer = "https://idp.example.com/#x" }, "identity.issuer"},
		{"quote", func(i *apiv1.AgentIdentity) { i.Issuer = "https://idp.example.com/'x" }, "identity.issuer"},
		{"double quote", func(i *apiv1.AgentIdentity) { i.Issuer = `https://idp.example.com/"x` }, "identity.issuer"},
		{"backslash", func(i *apiv1.AgentIdentity) { i.Issuer = `https://idp.example.com/\x` }, "identity.issuer"},
		{"space", func(i *apiv1.AgentIdentity) { i.Issuer = "https://idp.example.com/a b" }, "identity.issuer"},
		{"surrounding space", func(i *apiv1.AgentIdentity) { i.Issuer = " https://idp.example.com" }, "identity.issuer"},
		{"control", func(i *apiv1.AgentIdentity) { i.Issuer = "https://idp.example.com/\x01" }, "identity.issuer"},
		{"zero width space", func(i *apiv1.AgentIdentity) { i.Issuer = "https://idp.example.com/\u200b" }, "identity.issuer"},
		{"byte order mark", func(i *apiv1.AgentIdentity) { i.Issuer = "\ufeffhttps://idp.example.com/" }, "identity.issuer"},
		{"too long issuer", func(i *apiv1.AgentIdentity) { i.Issuer = "https://idp.example.com/" + strings.Repeat("a", 500) }, "identity.issuer"},
		{"no claims", func(i *apiv1.AgentIdentity) { i.Claims = nil }, "identity.claims"},
		{"eleven claims", func(i *apiv1.AgentIdentity) { i.Claims = tooMany }, "identity.claims"},
		{"bad claim name", func(i *apiv1.AgentIdentity) { i.Claims[0].Claim = "has space" }, "identity.claims[0].claim"},
		{"long claim name", func(i *apiv1.AgentIdentity) { i.Claims[0].Claim = strings.Repeat("a", 101) }, "identity.claims[0].claim"},
		{"duplicate claim", func(i *apiv1.AgentIdentity) { i.Claims[1].Claim = "tid" }, "identity.claims[1].claim"},
		{"blank value", func(i *apiv1.AgentIdentity) { i.Claims[0].Value = "   " }, "identity.claims[0].value"},
		{"control in value", func(i *apiv1.AgentIdentity) { i.Claims[0].Value = "a\nb" }, "identity.claims[0].value"},
		{"zero width space in value", func(i *apiv1.AgentIdentity) { i.Claims[0].Value = "a\u200bb" }, "identity.claims[0].value"},
		{"byte order mark in value", func(i *apiv1.AgentIdentity) { i.Claims[0].Value = "\ufeffab" }, "identity.claims[0].value"},
		{"long value", func(i *apiv1.AgentIdentity) { i.Claims[0].Value = strings.Repeat("v", 257) }, "identity.claims[0].value"},
	}
	for _, forbidden := range []string{"iss", "aud", "exp", "nbf", "iat", "jti", "scope", "scp", "roles", "groups", "permissions", "Scope"} {
		cases = append(cases, struct {
			name   string
			mutate func(*apiv1.AgentIdentity)
			field  string
		}{"forbidden " + forbidden, func(i *apiv1.AgentIdentity) { i.Claims[0].Claim = forbidden }, "identity.claims[0].claim"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := validIdentity()
			tc.mutate(in)
			_, err := validateAgentIdentity(in)
			require.Error(t, err)
			assert.ErrorIs(t, err, httpx.ErrInvalidInput)
			ve := httpx.IsValidationError(err)
			require.NotNil(t, ve)
			assert.NotEmpty(t, ve.Message)
			assert.NotContains(t, ve.Reason, secretClaimValue, "a reason never carries a claim value")
			assert.Equal(t, tc.field, identityFieldOf(err))
		})
	}
}

// The sources declared for later milestones are Thunder-backed and need the AgentID module.
func TestValidateAgentIdentity_LaterSourcesNeedTheAgentIDModule(t *testing.T) {
	for _, source := range []models.AgentIdentitySource{models.AgentIdentitySourceIdentityOnly, models.AgentIdentitySourceACPManaged} {
		t.Run(string(source), func(t *testing.T) {
			in := validIdentity()
			in.Source = string(source)
			_, err := validateAgentIdentity(in)
			require.ErrorIs(t, err, httpx.ErrInvalidInput)
			ve := httpx.IsValidationError(err)
			require.NotNil(t, ve)
			assert.Equal(t, "This identity source needs the AgentID module", ve.Message)
			assert.Equal(t, "identity.source", identityFieldOf(err))
		})
	}
}

// Only trusted_idp rules out Thunder: an agent with a Thunder-backed source
// (stored by the AgentID module in a later milestone) keeps the credential routes.
func TestAMPCredentialRoutesWithThunderBackedSource(t *testing.T) {
	stored := storedIdentity()
	stored.Source = models.AgentIdentitySourceIdentityOnly
	prov := &stubAgentThunderProvisioning{
		RegenerateFunc: func(context.Context, string, string, string, string) (models.AgentProvisioningType, string, string, error) {
			return models.AgentProvisioningTypeExternal, "client", "secret", nil
		},
		RevokeFunc: func(context.Context, string, string, string, string) (string, error) { return "client", nil },
	}
	svc := &agentManagerService{platform: agentWithIdentity(stored), agentThunderProvisioning: prov, logger: discardLogger()}
	resp, err := svc.RegenerateAgentIdentitySecret(context.Background(), "ou", "p", "a", "default")
	require.NoError(t, err)
	assert.Equal(t, "client", resp.ClientID)
	revoked, err := svc.RevokeAgentIdentitySecret(context.Background(), "ou", "p", "a", "default")
	require.NoError(t, err)
	assert.Equal(t, "client", revoked.ClientID)
}

func TestTrustedIdPRolesAndGroupsWithoutThunderModule(t *testing.T) {
	svc := &agentManagerService{platform: agentWithIdentity(storedIdentity()), logger: discardLogger()}
	roles, err := svc.GetAgentRoles(context.Background(), "ou", "p", "a", models.DefaultEnvironmentName)
	require.NoError(t, err)
	assert.Empty(t, roles)
	groups, err := svc.GetAgentGroups(context.Background(), "ou", "p", "a", models.DefaultEnvironmentName)
	require.NoError(t, err)
	assert.Empty(t, groups)

	svc.platform = agentWithoutExternalIdentity()
	_, err = svc.GetAgentRoles(context.Background(), "ou", "p", "a", models.DefaultEnvironmentName)
	require.ErrorIs(t, err, utils.ErrAgentIdentityNotProvisioned)
	_, err = svc.GetAgentGroups(context.Background(), "ou", "p", "a", models.DefaultEnvironmentName)
	require.ErrorIs(t, err, utils.ErrAgentIdentityNotProvisioned)
}

// captureLogger is a logger whose output the test reads.
func captureLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

func TestCreateAgent_WithIdentitySkipsThunderProvisioning(t *testing.T) {
	var stored repositories.CreateAgentInput
	platform := &repomocks.PlatformRepositoryMock{
		CreateAgentFunc: func(_ context.Context, _, _ string, in repositories.CreateAgentInput) (*models.AgentResponse, error) {
			stored = in
			return &models.AgentResponse{Name: in.Name}, nil
		},
		// ListEnvironmentsFunc nil: provisioning must not start.
	}
	// provisionForAgent nil: calling it panics.
	prov := &lifecycleProvisioning{stubAgentThunderProvisioning: &stubAgentThunderProvisioning{}}
	log, buf := captureLogger()
	svc := &agentManagerService{platform: platform, agentThunderProvisioning: prov, idps: validIdentityProviders(), logger: log}
	rec := &recordingAuditor{}

	req := externalAgentRequest("bot")
	req.Identity.Set(validIdentity())
	require.NoError(t, svc.CreateAgent(audit.WithRecorder(context.Background(), rec), "ou-1", "p", req))

	require.NotNil(t, stored.Identity)
	assert.Equal(t, models.AgentIdentitySourceTrustedIdP, stored.Identity.Source)
	assert.Len(t, stored.Identity.Claims, 2)
	assert.Contains(t, buf.String(), "Thunder provisioning skipped")
	assert.Contains(t, buf.String(), "claimCount=2")
	assert.NotContains(t, buf.String(), secretClaimValue, "claim values are never logged")
	assert.NotContains(t, buf.String(), "72f")

	require.Equal(t, []audit.Action{audit.ActionAgentExternalIdentityUpdate}, rec.actions())
	details := rec.events[0].Details
	assert.Equal(t, "trusted_idp", details["source"])
	assert.Equal(t, []string{"sub", "tid"}, details["claimKeys"])
	assert.Equal(t, true, details["identityChanged"])
	for k, v := range details {
		assert.NotContains(t, fmt.Sprint(v), secretClaimValue, "audit detail %s carries claim names only", k)
	}
}

func TestCreateAgent_InvalidIdentityStoresNothing(t *testing.T) {
	// CreateAgentFunc nil: the agent must not be stored.
	log, buf := captureLogger()
	svc := &agentManagerService{platform: &repomocks.PlatformRepositoryMock{}, logger: log}
	req := externalAgentRequest("bot")
	req.Identity.Set(validIdentity())
	req.Identity.Get().Claims[0].Claim = "scope"
	err := svc.CreateAgent(context.Background(), "ou-1", "p", req)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, buf.String(), "field=identity.claims[0].claim")
	assert.NotContains(t, buf.String(), secretClaimValue)
}

func TestUpdateAgent_Identity(t *testing.T) {
	t.Run("passes the identity and records a change", func(t *testing.T) {
		var got repositories.UpdateAgentInput
		platform := agentWithIdentity(storedIdentity())
		platform.UpdateAgentBasicInfoFunc = func(_ context.Context, _, _, _ string, in repositories.UpdateAgentInput) (bool, error) {
			got = in
			return true, nil
		}
		rec := &recordingAuditor{}
		log, buf := captureLogger()
		svc := &agentManagerService{platform: platform, idps: validIdentityProviders(), logger: log}
		_, err := svc.UpdateAgentBasicInfo(audit.WithRecorder(context.Background(), rec), "ou-1", "p", "bot",
			&apiv1.UpdateAgentBasicInfoRequest{DisplayName: "Bot"}, AgentIdentityUpdate{Set: true, Identity: validIdentity()})
		require.NoError(t, err)
		require.NotNil(t, got.Identity)
		assert.Equal(t, "72f", got.Identity.Claims[1].Value)
		assert.Equal(t, []audit.Action{audit.ActionAgentExternalIdentityUpdate}, rec.actions())
		assert.NotContains(t, buf.String(), secretClaimValue)
	})

	t.Run("nil identity is refused before changing the agent", func(t *testing.T) {
		platform := agentWithoutExternalIdentity()
		platform.UpdateAgentBasicInfoFunc = func(_ context.Context, _, _, _ string, in repositories.UpdateAgentInput) (bool, error) {
			t.Fatal("identity removal must not reach storage")
			return false, nil
		}
		rec := &recordingAuditor{}
		svc := &agentManagerService{platform: platform, logger: discardLogger()}
		_, err := svc.UpdateAgentBasicInfo(audit.WithRecorder(context.Background(), rec), "ou-1", "p", "bot",
			&apiv1.UpdateAgentBasicInfoRequest{DisplayName: "Bot"}, AgentIdentityUpdate{Set: true})
		require.ErrorIs(t, err, utils.ErrImmutableFieldChange)
		assert.Empty(t, rec.events)
	})

	t.Run("the zero update keeps the stored identity untouched", func(t *testing.T) {
		var got repositories.UpdateAgentInput
		platform := agentWithIdentity(storedIdentity())
		platform.UpdateAgentBasicInfoFunc = func(_ context.Context, _, _, _ string, in repositories.UpdateAgentInput) (bool, error) {
			got = in
			return false, nil
		}
		rec := &recordingAuditor{}
		svc := &agentManagerService{platform: platform, logger: discardLogger()}
		_, err := svc.UpdateAgentBasicInfo(audit.WithRecorder(context.Background(), rec), "ou-1", "p", "bot",
			&apiv1.UpdateAgentBasicInfoRequest{DisplayName: "Bot"}, AgentIdentityUpdate{})
		require.NoError(t, err)
		assert.False(t, got.SetIdentity, "the store is told to leave the row alone")
		assert.Nil(t, got.Identity)
		assert.Empty(t, rec.events)
	})

	t.Run("an unchanged identity records nothing", func(t *testing.T) {
		platform := agentWithIdentity(storedIdentity())
		platform.UpdateAgentBasicInfoFunc = func(context.Context, string, string, string, repositories.UpdateAgentInput) (bool, error) {
			return false, nil
		}
		rec := &recordingAuditor{}
		svc := &agentManagerService{platform: platform, idps: validIdentityProviders(), logger: discardLogger()}
		_, err := svc.UpdateAgentBasicInfo(audit.WithRecorder(context.Background(), rec), "ou-1", "p", "bot",
			&apiv1.UpdateAgentBasicInfoRequest{DisplayName: "Bot"}, AgentIdentityUpdate{Set: true, Identity: validIdentity()})
		require.NoError(t, err)
		assert.Empty(t, rec.events)
	})

	t.Run("invalid identity never reaches the store", func(t *testing.T) {
		svc := &agentManagerService{platform: &repomocks.PlatformRepositoryMock{}, logger: discardLogger()}
		in := validIdentity()
		in.Source = "identity_only"
		_, err := svc.UpdateAgentBasicInfo(context.Background(), "ou-1", "p", "bot",
			&apiv1.UpdateAgentBasicInfoRequest{DisplayName: "Bot"}, AgentIdentityUpdate{Set: true, Identity: in})
		require.ErrorIs(t, err, httpx.ErrInvalidInput)
	})

	t.Run("store refusals pass through", func(t *testing.T) {
		for _, refusal := range []error{utils.ErrAgentIdentityConflict, utils.ErrAgentHasAMPCredentials, utils.ErrImmutableFieldChange} {
			platform := &repomocks.PlatformRepositoryMock{
				UpdateAgentBasicInfoFunc: func(context.Context, string, string, string, repositories.UpdateAgentInput) (bool, error) {
					return false, refusal
				},
			}
			svc := &agentManagerService{platform: platform, idps: validIdentityProviders(), logger: discardLogger()}
			_, err := svc.UpdateAgentBasicInfo(context.Background(), "ou-1", "p", "bot",
				&apiv1.UpdateAgentBasicInfoRequest{DisplayName: "Bot"}, AgentIdentityUpdate{Set: true, Identity: validIdentity()})
			require.ErrorIs(t, err, refusal)
		}
	})
}

// An agent whose identity comes from a trusted IdP gets no control plane credentials: the
// credential routes refuse, and the reads answer empty, without reaching Thunder.
func TestAMPCredentialRoutesWithExternalIdentity(t *testing.T) {
	ctx := context.Background()
	// Every stub func is nil: reaching the provisioning layer panics.
	prov := &lifecycleProvisioning{stubAgentThunderProvisioning: &stubAgentThunderProvisioning{}}
	svc := &agentManagerService{platform: agentWithIdentity(storedIdentity()), agentThunderProvisioning: prov, logger: discardLogger()}

	_, err := svc.RegenerateAgentIdentitySecret(ctx, "ou", "p", "a", "default")
	require.ErrorIs(t, err, utils.ErrAgentAccessDecidedByIdP)
	assert.NotContains(t, err.Error(), "idp.example.com", "the error reaches reasons, logs and audit: no issuer")
	assert.NotContains(t, err.Error(), secretClaimValue)
	_, err = svc.RevokeAgentIdentitySecret(ctx, "ou", "p", "a", "default")
	require.ErrorIs(t, err, utils.ErrAgentAccessDecidedByIdP)
	_, _, err = svc.ProvisionAgentIdentity(ctx, "ou", "p", "a", "default")
	require.ErrorIs(t, err, utils.ErrAgentAccessDecidedByIdP)
	_, err = svc.RetryAgentIdentityProvisioning(ctx, "ou", "p", "a", "default")
	require.ErrorIs(t, err, utils.ErrAgentAccessDecidedByIdP)

	views, err := svc.GetAgentIdentity(ctx, "ou", "p", "a")
	require.NoError(t, err)
	assert.Empty(t, views)
	roles, err := svc.GetAgentRoles(ctx, "ou", "p", "a", models.DefaultEnvironmentName)
	require.NoError(t, err)
	assert.Empty(t, roles)
	groups, err := svc.GetAgentGroups(ctx, "ou", "p", "a", models.DefaultEnvironmentName)
	require.NoError(t, err)
	assert.Empty(t, groups)

	// The agent lookup failing is an error, not an empty answer.
	errDB := errors.New("db down")
	broken := &agentManagerService{platform: &repomocks.PlatformRepositoryMock{
		GetAgentFunc: func(context.Context, string, string, string) (*models.AgentResponse, error) { return nil, errDB },
	}, agentThunderProvisioning: prov, logger: discardLogger()}
	_, err = broken.GetAgentIdentity(ctx, "ou", "p", "a")
	require.ErrorIs(t, err, errDB)
	_, err = broken.RetryAgentIdentityProvisioning(ctx, "ou", "p", "a", "default")
	require.ErrorIs(t, err, errDB)
}

// An identity must come from an identity provider the organization enabled for agent identity, with that
// provider's claim names, whatever the caller sends.
func TestRequireAgentIDProvider(t *testing.T) {
	const issuer = "https://login.example.com/tenant/v2.0"
	identity := func(claims ...string) *models.AgentIdentity {
		out := &models.AgentIdentity{Source: models.AgentIdentitySourceTrustedIdP, Issuer: issuer}
		for _, c := range claims {
			out.Claims = append(out.Claims, models.AgentIdentityClaim{Claim: c, Value: secretClaimValue})
		}
		return out
	}
	disabled := agentIDProvider(issuer, "oid", "tid")
	disabled.Config.AgentID.Enabled = false
	noBlock := models.IdentityProvider{Config: models.IdentityProviderConfig{Issuer: issuer}}

	cases := []struct {
		name  string
		idps  *repomocks.IdentityProviderRepositoryMock
		given *models.AgentIdentity
		field string // the field a refusal names; empty accepts
	}{
		{"exact claims", agentIDProviders(agentIDProvider(issuer, "oid", "tid")), identity("tid", "oid"), ""},
		{"another provider with the same issuer matches", agentIDProviders(
			agentIDProvider(issuer, "sub"), agentIDProvider(issuer, "oid", "tid")), identity("oid", "tid"), ""},
		{"no identity providers", agentIDProviders(), identity("oid", "tid"), "identity.issuer"},
		{"no repository wired", nil, identity("oid", "tid"), "identity.issuer"},
		{"provider not enabled", agentIDProviders(disabled), identity("oid", "tid"), "identity.issuer"},
		{"provider without the block", agentIDProviders(noBlock), identity("oid", "tid"), "identity.issuer"},
		{
			"another issuer", agentIDProviders(agentIDProvider("https://other.example.com", "oid", "tid")),
			identity("oid", "tid"), "identity.issuer",
		},
		{"a claim missing", agentIDProviders(agentIDProvider(issuer, "oid", "tid")), identity("oid"), "identity.claims"},
		{"an extra claim", agentIDProviders(agentIDProvider(issuer, "oid", "tid")), identity("oid", "tid", "sub"), "identity.claims"},
		{"another claim", agentIDProviders(agentIDProvider(issuer, "oid", "tid")), identity("sub", "tid"), "identity.claims"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &agentManagerService{logger: discardLogger()}
			if tc.idps != nil {
				svc.idps = tc.idps
			}
			err := svc.requireAgentIDProvider(context.Background(), "ou-1", tc.given)
			if tc.field == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, httpx.ErrInvalidInput)
			assert.Equal(t, tc.field, identityFieldOf(err))
			assert.NotContains(t, err.Error(), secretClaimValue, "a claim value is never in the message")
		})
	}

	t.Run("reads the caller's organization", func(t *testing.T) {
		idps := agentIDProviders(agentIDProvider(issuer, "oid"))
		svc := &agentManagerService{idps: idps, logger: discardLogger()}
		require.NoError(t, svc.requireAgentIDProvider(context.Background(), "ou-7", identity("oid")))
		require.Len(t, idps.ListCalls(), 1)
		assert.Equal(t, "ou-7", idps.ListCalls()[0].OuID)
	})

	t.Run("the claims message names the expected claims", func(t *testing.T) {
		svc := &agentManagerService{idps: agentIDProviders(agentIDProvider(issuer, "oid", "tid")), logger: discardLogger()}
		err := svc.requireAgentIDProvider(context.Background(), "ou-1", identity("sub"))
		require.NotNil(t, httpx.IsValidationError(err))
		assert.Contains(t, httpx.IsValidationError(err).Message, "oid, tid")
	})

	t.Run("a failed read is not a refusal", func(t *testing.T) {
		boom := errors.New("db down")
		svc := &agentManagerService{logger: discardLogger(), idps: &repomocks.IdentityProviderRepositoryMock{
			ListFunc: func(context.Context, string, repositories.Page) ([]models.IdentityProvider, int64, error) {
				return nil, 0, boom
			},
		}}
		err := svc.requireAgentIDProvider(context.Background(), "ou-1", identity("oid"))
		require.ErrorIs(t, err, boom)
		assert.NotErrorIs(t, err, httpx.ErrInvalidInput)
	})
}

func TestCreateAgent_IdentityFromAnUnenabledProviderStoresNothing(t *testing.T) {
	// CreateAgentFunc nil: the agent must not be stored.
	svc := &agentManagerService{platform: &repomocks.PlatformRepositoryMock{}, idps: agentIDProviders(), logger: discardLogger()}
	req := externalAgentRequest("bot")
	req.Identity.Set(validIdentity())
	err := svc.CreateAgent(context.Background(), "ou-1", "p", req)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
}
