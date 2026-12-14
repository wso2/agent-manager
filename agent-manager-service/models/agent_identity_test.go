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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func idOf(issuer string, kv ...string) AgentIdentity {
	out := AgentIdentity{Source: AgentIdentitySourceTrustedIdP, Issuer: issuer}
	for i := 0; i+1 < len(kv); i += 2 {
		out.Claims = append(out.Claims, AgentIdentityClaim{Claim: kv[i], Value: kv[i+1]})
	}
	return out
}

func TestAgentIdentityConflictsWith(t *testing.T) {
	const iss = "https://idp.example.com/"
	cases := []struct {
		name string
		a, b AgentIdentity
		want bool
	}{
		{"equal", idOf(iss, "sub", "1", "tid", "t"), idOf(iss, "tid", "t", "sub", "1"), true},
		{"shared key agrees", idOf(iss, "sub", "1", "tid", "t"), idOf(iss, "sub", "1", "azp", "app"), true},
		{"shared key disagrees", idOf(iss, "sub", "1", "tid", "t"), idOf(iss, "sub", "2", "tid", "t"), false},
		{"disjoint keys", idOf(iss, "sub", "1"), idOf(iss, "azp", "app"), true},
		{"subset", idOf(iss, "sub", "1"), idOf(iss, "sub", "1", "tid", "t"), true},
		{"superset", idOf(iss, "sub", "1", "tid", "t"), idOf(iss, "sub", "1"), true},
		{"other issuer", idOf(iss, "sub", "1"), idOf("https://other.example.com", "sub", "1"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.a.ConflictsWith(tc.b))
			assert.Equal(t, tc.want, tc.b.ConflictsWith(tc.a), "the rule is symmetric")
		})
	}
}

func TestAgentIdentityRejectsRepeatedClaimNames(t *testing.T) {
	const issuer = "https://idp.example.com/"
	valid := idOf(issuer, "sub", "1")
	for _, repeated := range []AgentIdentity{
		idOf(issuer, "sub", "1", "sub", "1"),
		idOf(issuer, "sub", "2", "sub", "1"),
	} {
		assert.False(t, valid.Equal(repeated))
		assert.False(t, repeated.Equal(valid))
		assert.True(t, valid.ConflictsWith(repeated), "invalid claims fail closed for the same issuer")
		assert.True(t, repeated.ConflictsWith(valid), "conflict checks stay symmetric")
		assert.False(t, repeated.ConflictsWith(idOf("https://other.example.com/", "sub", "1")))
		row := AgentIdentityRow{Claims: repeated.ClaimsJSON()}
		_, err := row.Identity()
		require.ErrorContains(t, err, "duplicate claim name")
	}
}

func TestAgentIdentityCanonicalAndHash(t *testing.T) {
	a := idOf("https://idp.example.com/", "tid", "t", "sub", "1", "azp", "b")
	b := idOf("https://idp.example.com/", "azp", "b", "sub", "1", "tid", "t")
	assert.Equal(t, a.ClaimsJSON(), b.ClaimsJSON(), "claim order does not matter")
	assert.Equal(t, a.Hash(), b.Hash())
	assert.Len(t, a.Hash(), 64, "hex SHA-256")
	assert.True(t, a.Equal(b))
	assert.Equal(t, []string{"azp", "sub", "tid"}, a.ClaimKeys())
	assert.Equal(t, `[{"claim":"azp","value":"b"},{"claim":"sub","value":"1"},{"claim":"tid","value":"t"}]`, a.ClaimsJSON())
	assert.Equal(t, "tid", a.Claims[0].Claim, "Canonical does not reorder the receiver")

	otherIssuer := b
	otherIssuer.Issuer = "https://idp.example.com"
	assert.NotEqual(t, a.Hash(), otherIssuer.Hash(), "the issuer is part of the hash, exactly as given")
	assert.False(t, a.Equal(otherIssuer))
	changed := idOf("https://idp.example.com/", "tid", "t", "sub", "2", "azp", "b")
	assert.NotEqual(t, a.Hash(), changed.Hash())

	row := AgentIdentityRow{Source: a.Source, Issuer: a.Issuer, Claims: a.ClaimsJSON()}
	decoded, err := row.Identity()
	require.NoError(t, err)
	assert.True(t, decoded.Equal(a))
	_, err = (&AgentIdentityRow{Claims: "{"}).Identity()
	require.ErrorContains(t, err, "decode agent identity claims")
}

func TestAgentIdentitySourceExcludesThunder(t *testing.T) {
	for _, tc := range []struct {
		source AgentIdentitySource
		want   bool
	}{
		{AgentIdentitySourceTrustedIdP, true},
		{AgentIdentitySourceIdentityOnly, false},
		{AgentIdentitySourceACPManaged, false},
		{"", false},
		{"unknown", false},
	} {
		t.Run(string(tc.source), func(t *testing.T) {
			assert.Equal(t, tc.want, AgentIdentitySource(tc.source).ExcludesThunder())
			assert.Equal(t, tc.want, AgentIdentity{Source: tc.source}.ExcludesThunder())
		})
	}
}
