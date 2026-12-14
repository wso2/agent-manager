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

// Package gatewaykeyv1 is the "gateway.keys/v1" capability: the public keys
// that check the gateway keys AI gateways send their spans with.
package gatewaykeyv1

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// ID is the capability of the module that makes gateway keys.
var ID = modkit.Cap[Keys]("gateway.keys/v1")

// JWK is a gateway key's public key, as a JSON Web Key.
type JWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// Keys lists the public keys of gateway keys.
type Keys interface {
	// PublicKeys returns the public key of every gateway key not cancelled, in every organization.
	PublicKeys(ctx context.Context) ([]JWK, error)
}
