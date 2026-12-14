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

package obsproto

import (
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/base64"
	"errors"
	"time"
)

// The kinds of key request.
const (
	// KeyKindAgent is a request for one agent's span key.
	KeyKindAgent = "agent"
	// KeyKindGateway is a request for a gateway key of one gateway, with a
	// key pair of its own whose ID is the request's.
	KeyKindGateway = "gateway"
	// KeyKindGatewayCancel cancels the gateway's key KeyID, or all of the
	// gateway's keys when KeyID is empty: their public halves are dropped.
	KeyKindGatewayCancel = "gateway-cancel"
)

// MaxKeyLease is the most key requests one lease returns.
const MaxKeyLease = 10

// KeyTask is a leased key request: sign the key it describes, seal it to
// SealKey, and return it under LeaseID before LeaseExpires; or, for a cancel,
// drop the keys it names and confirm it the same way, with no key.
type KeyTask struct {
	ID              string    `json:"id"`
	LeaseID         string    `json:"leaseId"`
	Kind            string    `json:"kind"`
	OrgID           string    `json:"orgId"`
	ProjectID       string    `json:"projectId,omitempty"`
	AgentID         string    `json:"agentId,omitempty"`
	EnvironmentID   string    `json:"environmentId,omitempty"`
	GatewayID       string    `json:"gatewayId,omitempty"`
	KeyID           string    `json:"keyId,omitempty"`
	Organization    string    `json:"organization,omitempty"`
	Project         string    `json:"project,omitempty"`
	Agent           string    `json:"agent,omitempty"`
	LifetimeSeconds int64     `json:"lifetimeSeconds,omitempty"`
	SealKey         string    `json:"sealKey,omitempty"`
	LeaseExpires    time.Time `json:"leaseExpires"`
}

// KeyLeaseResponse is the key requests leased, possibly none.
type KeyLeaseResponse struct {
	Tasks []KeyTask `json:"tasks"`
}

// KeyDoneRequest returns a signed key, sealed, under the lease it was given
// with; with no key it confirms a cancel.
type KeyDoneRequest struct {
	ID        string `json:"id"`
	LeaseID   string `json:"leaseId"`
	SealedKey string `json:"sealedKey,omitempty"`
}

// The suite a signed key is sealed with: HPKE with X25519, HKDF-SHA256 and
// ChaCha20-Poly1305 (RFC 9180).
var (
	sealKEM  = hpke.DHKEM(ecdh.X25519())
	sealKDF  = hpke.HKDFSHA256()
	sealAEAD = hpke.ChaCha20Poly1305()
)

// sealInfo binds a sealed key to its request.
func sealInfo(id string) []byte { return []byte("amp-observability key request " + id) }

// SealPair is a one-time key pair a waiting call opens its signed key with.
type SealPair struct{ priv hpke.PrivateKey }

// NewSealPair makes a one-time key pair.
func NewSealPair() (SealPair, error) {
	k, err := sealKEM.GenerateKey()
	if err != nil {
		return SealPair{}, err
	}
	return SealPair{priv: k}, nil
}

// Public is the pair's public half, base64url, for the request row.
func (p SealPair) Public() string {
	return base64.RawURLEncoding.EncodeToString(p.priv.PublicKey().Bytes())
}

// Open opens the key sealed for request id.
func (p SealPair) Open(id, sealed string) ([]byte, error) {
	ct, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil {
		return nil, errors.New("the sealed key is not base64url")
	}
	key, err := hpke.Open(p.priv, sealKDF, sealAEAD, sealInfo(id), ct)
	if err != nil {
		return nil, errors.New("the sealed key does not open")
	}
	return key, nil
}

// Seal seals key for request id to sealKey, a pair's public half.
func Seal(sealKey, id string, key []byte) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(sealKey)
	if err != nil {
		return "", errors.New("the seal key is not base64url")
	}
	pub, err := sealKEM.NewPublicKey(raw)
	if err != nil {
		return "", errors.New("the seal key is not an X25519 public key")
	}
	ct, err := hpke.Seal(pub, sealKDF, sealAEAD, sealInfo(id), key)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(ct), nil
}
