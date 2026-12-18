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

package models

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
)

// AgentIdentitySource is the source of an agent's identity.
type AgentIdentitySource string

const (
	// AgentIdentitySourceTrustedIdP delegates identity and access to the provider.
	AgentIdentitySourceTrustedIdP AgentIdentitySource = "trusted_idp"
	// AgentIdentitySourceIdentityOnly uses a provider identity with Thunder authorization.
	AgentIdentitySourceIdentityOnly AgentIdentitySource = "identity_only"
	// AgentIdentitySourceACPManaged uses an identity provisioned by the AgentID module.
	AgentIdentitySourceACPManaged AgentIdentitySource = "acp_managed"
)

// ExcludesThunder centralizes the Thunder exclusion for trusted_idp. Module-backed
// sources allow Thunder; AgentID keeps their external-to-Thunder mapping.
func (s AgentIdentitySource) ExcludesThunder() bool {
	return s == AgentIdentitySourceTrustedIdP
}

// AgentIdentityClaim is one claim that names the agent in its issuer's tokens.
type AgentIdentityClaim struct {
	Claim string `json:"claim"`
	Value string `json:"value"`
}

// AgentIdentity holds the issuer and identifying claims, stored in canonical order.
type AgentIdentity struct {
	Source AgentIdentitySource
	Issuer string
	Claims []AgentIdentityClaim
}

// Canonical returns the identity with its claims sorted by claim, then value.
func (i AgentIdentity) Canonical() AgentIdentity {
	claims := append([]AgentIdentityClaim(nil), i.Claims...)
	sort.Slice(claims, func(a, b int) bool {
		if claims[a].Claim != claims[b].Claim {
			return claims[a].Claim < claims[b].Claim
		}
		return claims[a].Value < claims[b].Value
	})
	i.Claims = claims
	return i
}

// ClaimsJSON is the canonical claim set as stored.
func (i AgentIdentity) ClaimsJSON() string {
	// Marshalling a slice of string pairs cannot fail.
	b, _ := json.Marshal(i.Canonical().Claims)
	return string(b)
}

// Hash is the hex SHA-256 of the issuer and the canonical claim set; equal
// identities in an organization have equal hashes.
func (i AgentIdentity) Hash() string {
	sum := sha256.Sum256([]byte(i.Issuer + "\n" + i.ClaimsJSON()))
	return hex.EncodeToString(sum[:])
}

// ClaimKeys are the claim names, sorted, without their values.
func (i AgentIdentity) ClaimKeys() []string {
	keys := make([]string, 0, len(i.Claims))
	for _, c := range i.Canonical().Claims {
		keys = append(keys, c.Claim)
	}
	return keys
}

// ExcludesThunder applies the source policy to this identity.
func (i AgentIdentity) ExcludesThunder() bool {
	return i.Source.ExcludesThunder()
}

// Equal reports whether two identities are the same, claims compared as sets.
func (i AgentIdentity) Equal(o AgentIdentity) bool {
	if !i.hasUniqueClaimNames() || !o.hasUniqueClaimNames() {
		return false
	}
	return i.Source == o.Source && i.Issuer == o.Issuer && i.ClaimsJSON() == o.ClaimsJSON()
}

// ConflictsWith detects identities one token could match: the issuer and every
// shared claim agree. Disjoint claim sets conflict because a token can hold both.
func (i AgentIdentity) ConflictsWith(o AgentIdentity) bool {
	if !i.hasUniqueClaimNames() || !o.hasUniqueClaimNames() {
		// Invalid claim sets cannot safely prove two identities are distinct.
		return i.Issuer == o.Issuer
	}
	if i.Issuer != o.Issuer {
		return false
	}
	values := make(map[string]string, len(o.Claims))
	for _, c := range o.Claims {
		values[c.Claim] = c.Value
	}
	for _, c := range i.Claims {
		if v, shared := values[c.Claim]; shared && v != c.Value {
			return false
		}
	}
	return true
}

func (i AgentIdentity) hasUniqueClaimNames() bool {
	seen := make(map[string]struct{}, len(i.Claims))
	for _, claim := range i.Claims {
		if _, exists := seen[claim.Claim]; exists {
			return false
		}
		seen[claim.Claim] = struct{}{}
	}
	return true
}

// AgentIdentityRow is an agent's identity as stored in agent_external_identities.
type AgentIdentityRow struct {
	ID      uuid.UUID           `gorm:"column:id;primaryKey"`
	OrgID   uuid.UUID           `gorm:"column:org_id"`
	AgentID uuid.UUID           `gorm:"column:agent_id"`
	Source  AgentIdentitySource `gorm:"column:source"`
	Issuer  string              `gorm:"column:issuer"`
	// Claims is JSON text, written and read as a string so every driver scans it alike.
	Claims     string    `gorm:"column:claims"`
	ClaimsHash string    `gorm:"column:claims_hash"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`
}

func (AgentIdentityRow) TableName() string { return "agent_external_identities" }

// AgentIdentityIssuerRow is the row a write locks before it checks and
// changes an issuer's identities in an organization.
type AgentIdentityIssuerRow struct {
	OrgID     uuid.UUID `gorm:"column:org_id;primaryKey"`
	Issuer    string    `gorm:"column:issuer;primaryKey"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

func (AgentIdentityIssuerRow) TableName() string { return "agent_external_identity_issuers" }

// Identity decodes the stored row.
func (r *AgentIdentityRow) Identity() (AgentIdentity, error) {
	var claims []AgentIdentityClaim
	if err := json.Unmarshal([]byte(r.Claims), &claims); err != nil {
		return AgentIdentity{}, fmt.Errorf("decode agent identity claims: %w", err)
	}
	identity := AgentIdentity{Source: r.Source, Issuer: r.Issuer, Claims: claims}
	if !identity.hasUniqueClaimNames() {
		return AgentIdentity{}, fmt.Errorf("decode agent identity claims: duplicate claim name")
	}
	return identity, nil
}
