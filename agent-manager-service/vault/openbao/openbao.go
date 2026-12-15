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

// Package openbao stores AMP credentials in a standalone OpenBao KV v2 mount.
// Importing it registers the "openbao" vault provider and its OPENBAO_*
// settings; the client itself is shared with HashiCorp Vault in vault/kvv2.
package openbao

import (
	"github.com/wso2/agent-manager/agent-manager-service/vault/kvv2"
)

// Provider is the name recorded in secrets.provider for values OpenBao keeps.
const Provider = "openbao"

// Auth methods OPENBAO_AUTH_METHOD accepts.
const (
	AuthToken   = kvv2.AuthToken
	AuthAppRole = kvv2.AuthAppRole
)

// MaxValueBytes is the largest value the vault stores.
const MaxValueBytes = kvv2.MaxValueBytes

type (
	// Vault is an OpenBao KV v2 vault.
	Vault = kvv2.Vault
	// Auth supplies the token sent with each request.
	Auth = kvv2.Auth
	// AppRoleConfig configures login through an OpenBao AppRole auth mount.
	AppRoleConfig = kvv2.AppRoleConfig
	// Option adjusts how New validates its configuration.
	Option = kvv2.Option
)

func init() { kvv2.Register(kvv2.OpenBao) }

// New returns a vault for the OpenBao server at address.
func New(address string, auth Auth, mount string, opts ...Option) (*Vault, error) {
	return kvv2.New(kvv2.OpenBao, address, auth, mount, opts...)
}

// StaticToken authenticates every request with a fixed OpenBao token.
func StaticToken(token string) (Auth, error) { return kvv2.StaticToken(kvv2.OpenBao, token) }

// AppRole logs in to OpenBao with a role ID and secret ID and keeps the token fresh.
func AppRole(cfg AppRoleConfig) (Auth, error) { return kvv2.AppRole(kvv2.OpenBao, cfg) }

// AllowInsecureHTTP lets New accept plain http:// on a non-loopback host, for
// disposable development and test servers only.
func AllowInsecureHTTP() Option { return kvv2.AllowInsecureHTTP() }
