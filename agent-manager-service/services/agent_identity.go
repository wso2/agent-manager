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
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Limits of an agent identity, as the API spec declares them.
const (
	maxIdentityIssuerLength     = 512
	maxIdentityClaims           = 10
	maxIdentityClaimValueLength = 256
)

// identityClaimPattern is the shape of a claim name.
var identityClaimPattern = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,100}$`)

// forbiddenIdentityClaims are access and time claims: they say what a token
// may do or when it is valid, not who holds it, so they cannot identify an agent.
var forbiddenIdentityClaims = map[string]bool{
	"iss": true, "aud": true, "exp": true, "nbf": true, "iat": true, "jti": true,
	"scope": true, "scp": true, "roles": true, "groups": true, "permissions": true,
}

// identityFieldError is a 400 naming the field; the reason never carries a
// claim value.
type identityFieldError struct {
	field string
	err   error
}

func (e *identityFieldError) Error() string { return e.err.Error() }
func (e *identityFieldError) Unwrap() error { return e.err }

func invalidIdentity(field, message, reason string) error {
	return &identityFieldError{field: field, err: httpx.NewInvalidInputError(message, reason)}
}

// validateAgentIdentity checks an identity from the API and returns it
// canonical: values trimmed, claims sorted.
func validateAgentIdentity(in *apiv1.AgentIdentity) (*models.AgentIdentity, error) {
	source := models.AgentIdentitySource(in.Source)
	switch source {
	case models.AgentIdentitySourceTrustedIdP:
	case models.AgentIdentitySourceIdentityOnly, models.AgentIdentitySourceACPManaged:
		// Declared in the API for later milestones; they are Thunder-backed and need the AgentID module.
		return nil, invalidIdentity("identity.source", "This identity source needs the AgentID module",
			fmt.Sprintf("identity.source %q needs the AgentID module, which this server does not run", in.Source))
	default:
		return nil, invalidIdentity("identity.source", "Choose how the agent gets its identity.",
			fmt.Sprintf("identity.source must be %q", models.AgentIdentitySourceTrustedIdP))
	}
	if err := validateIdentityIssuer(in.Issuer); err != nil {
		return nil, err
	}
	out := &models.AgentIdentity{Source: source, Issuer: in.Issuer}
	if len(in.Claims) == 0 || len(in.Claims) > maxIdentityClaims {
		return nil, invalidIdentity("identity.claims", fmt.Sprintf("Add between 1 and %d identifying claims.", maxIdentityClaims),
			fmt.Sprintf("identity.claims must have 1 to %d items, got %d", maxIdentityClaims, len(in.Claims)))
	}
	seen := make(map[string]bool, len(in.Claims))
	for i, c := range in.Claims {
		field := fmt.Sprintf("identity.claims[%d]", i)
		if !identityClaimPattern.MatchString(c.Claim) {
			return nil, invalidIdentity(field+".claim", "Enter a valid claim name.",
				field+".claim must match "+identityClaimPattern.String())
		}
		if forbiddenIdentityClaims[strings.ToLower(c.Claim)] {
			return nil, invalidIdentity(field+".claim",
				fmt.Sprintf("The %s claim cannot identify an agent; use a claim such as sub.", c.Claim),
				fmt.Sprintf("%s.claim %q is an access or time claim, not an identifier", field, c.Claim))
		}
		if seen[c.Claim] {
			return nil, invalidIdentity(field+".claim", fmt.Sprintf("The %s claim is listed more than once.", c.Claim),
				fmt.Sprintf("%s.claim %q is a duplicate", field, c.Claim))
		}
		seen[c.Claim] = true
		value := strings.TrimSpace(c.Value)
		if value == "" || utf8.RuneCountInString(value) > maxIdentityClaimValueLength || hasControl(value) {
			return nil, invalidIdentity(field+".value", fmt.Sprintf("Enter a value for the %s claim.", c.Claim),
				fmt.Sprintf("%s.value must be 1 to %d characters with no control characters", field, maxIdentityClaimValueLength))
		}
		out.Claims = append(out.Claims, models.AgentIdentityClaim{Claim: c.Claim, Value: value})
	}
	canonical := out.Canonical()
	return &canonical, nil
}

// validateIdentityIssuer accepts an absolute https URL with no user info,
// query or fragment. The issuer is compared with the iss claim exactly, so it is
// kept as given (a trailing slash matters), and characters that would need
// escaping where it is rendered (quotes, backslashes, spaces, control
// characters) are refused rather than escaped.
func validateIdentityIssuer(issuer string) error {
	const message = "Enter the issuer as an https URL, exactly as the iss claim of the agent's tokens."
	if issuer == "" || len(issuer) > maxIdentityIssuerLength {
		return invalidIdentity("identity.issuer", message,
			fmt.Sprintf("identity.issuer must be 1 to %d characters", maxIdentityIssuerLength))
	}
	if strings.ContainsAny(issuer, `'"\`) || strings.IndexFunc(issuer, func(r rune) bool {
		return unicode.IsSpace(r) || isControlOrFormat(r)
	}) >= 0 {
		return invalidIdentity("identity.issuer", message,
			"identity.issuer must not contain quotes, backslashes, whitespace, control or format characters")
	}
	u, err := url.Parse(issuer)
	if err != nil {
		return invalidIdentity("identity.issuer", message, "identity.issuer is not a valid URL")
	}
	switch {
	case u.Scheme != "https":
		return invalidIdentity("identity.issuer", message, "identity.issuer must use https")
	case u.Host == "" || u.Opaque != "":
		return invalidIdentity("identity.issuer", message, "identity.issuer must be an absolute URL with a host")
	case u.User != nil:
		return invalidIdentity("identity.issuer", message, "identity.issuer must not carry user info")
	case u.RawQuery != "" || u.ForceQuery:
		return invalidIdentity("identity.issuer", message, "identity.issuer must not carry a query")
	case u.Fragment != "" || strings.Contains(issuer, "#"):
		return invalidIdentity("identity.issuer", message, "identity.issuer must not carry a fragment")
	}
	return nil
}

// hasControl reports whether s has a control or an invisible format character
// (Unicode Cf, such as U+200B or U+FEFF), which would make two values that
// look alike compare different.
func hasControl(s string) bool {
	return strings.IndexFunc(s, isControlOrFormat) >= 0
}

func isControlOrFormat(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

// identityFieldOf names the field a validation error is about, for logs.
func identityFieldOf(err error) string {
	var fe *identityFieldError
	if errors.As(err, &fe) {
		return fe.field
	}
	return ""
}

// excludesThunder reports whether the agent's identity source rules out
// anything in Thunder for it (models.AgentIdentitySource.ExcludesThunder).
func (s *agentManagerService) excludesThunder(ctx context.Context, ouID, projectName, agentName string) (bool, error) {
	agent, err := s.platform.GetAgent(ctx, ouID, projectName, agentName)
	if err != nil {
		return false, err
	}
	return agent.Identity != nil && agent.Identity.ExcludesThunder(), nil
}

// refuseExternalIdentity returns a bare sentinel: response reasons, logs and
// audit records must never expose the issuer or identifying claim values.
func (s *agentManagerService) refuseExternalIdentity(ctx context.Context, ouID, projectName, agentName string) error {
	excluded, err := s.excludesThunder(ctx, ouID, projectName, agentName)
	if err != nil {
		return err
	}
	if excluded {
		return utils.ErrAgentAccessDecidedByIdP
	}
	return nil
}

// requireAgentIDProvider refuses an identity that does not come from one of the organization's identity
// providers enabled for agent identity, with that identity provider's claims and no others. The issuer and
// the claim names are the identity provider's, read here, never taken from the caller on trust.
func (s *agentManagerService) requireAgentIDProvider(ctx context.Context, ouID string, identity *models.AgentIdentity) error {
	var idps []models.IdentityProvider
	if s.idps != nil {
		var err error
		if idps, _, err = s.idps.List(ctx, ouID, repositories.Page{}); err != nil {
			return fmt.Errorf("failed to read the organization's identity providers: %w", err)
		}
	}
	var wanted [][]string
	for i := range idps {
		claims, enabled := idps[i].Config.AgentIDClaims()
		if enabled && idps[i].Config.Issuer == identity.Issuer {
			wanted = append(wanted, claims)
		}
	}
	if len(wanted) == 0 {
		return invalidIdentity("identity.issuer",
			"Choose an identity provider that is enabled for agent identity. An administrator enables it in the identity provider's settings.",
			"identity.issuer is not an identity provider enabled for agent identity in this organization")
	}
	// Claim names are sorted by Canonical, as the identity provider's are on save.
	if !slices.ContainsFunc(wanted, func(claims []string) bool { return slices.Equal(claims, identity.ClaimKeys()) }) {
		return invalidIdentity("identity.claims",
			fmt.Sprintf("Provide exactly these claims: %s.", strings.Join(wanted[0], ", ")),
			"identity.claims must name exactly the claims the identity provider is enabled with")
	}
	return nil
}
