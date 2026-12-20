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
	"fmt"
)

// The kinds of key request.
const (
	// KeyKindAgent is a request for one agent's span key.
	KeyKindAgent = "agent"
	// KeyKindGateway is a request for a gateway key of one gateway, with a key pair of its own whose ID is the request's.
	KeyKindGateway = "gateway"
)

// KeySign is the body of a key.sign message, whose ID is the request's: sign the key it describes.
type KeySign struct {
	Kind            string `json:"kind"`
	OrgID           string `json:"orgId"`
	ProjectID       string `json:"projectId,omitempty"`
	AgentID         string `json:"agentId,omitempty"`
	EnvironmentID   string `json:"environmentId,omitempty"`
	GatewayID       string `json:"gatewayId,omitempty"`
	Organization    string `json:"organization,omitempty"`
	Project         string `json:"project,omitempty"`
	Agent           string `json:"agent,omitempty"`
	LifetimeSeconds int64  `json:"lifetimeSeconds,omitempty"`
	// SealKey is the public half of the waiting call's one-time pair.
	SealKey string `json:"sealKey"`
}

// KeyCancel is the body of a key.cancel message: cancel the gateway's key KeyID, or all of the gateway's keys when KeyID is empty, or all of the organization's gateway keys when GatewayID is empty too.
type KeyCancel struct {
	OrgID     string `json:"orgId"`
	GatewayID string `json:"gatewayId,omitempty"`
	KeyID     string `json:"keyId,omitempty"`
}

// KeySigned is the body of a key.signed message: the key of request ID, sealed to its SealKey.
type KeySigned struct {
	ID        string `json:"id"`
	SealedKey string `json:"sealedKey"`
}

// The suite a signed key is sealed with: HPKE with X25519, HKDF-SHA256 and
// ChaCha20-Poly1305 (RFC 9180).
var (
	sealKEM  = hpke.DHKEM(ecdh.X25519())
	sealKDF  = hpke.HKDFSHA256()
	sealAEAD = hpke.ChaCha20Poly1305()
)

// sealInfo binds a sealed key to its request.
func sealInfo(id string) []byte { return []byte("acp-observability key request " + id) }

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
		return nil, fmt.Errorf("the sealed key is not base64url: %w", err)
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
		return "", fmt.Errorf("the seal key is not base64url: %w", err)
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
