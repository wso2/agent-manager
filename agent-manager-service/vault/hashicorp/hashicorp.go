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

// Package hashicorp stores AMP credentials in a HashiCorp Vault KV v2 mount,
// on a self-managed server or HCP Vault Dedicated. Importing it registers the
// "hcvault" vault provider and its HCVAULT_* settings; the client itself is
// shared with OpenBao in vault/kvv2.
package hashicorp

import (
	"github.com/wso2/agent-manager/agent-manager-service/vault/kvv2"
)

// Provider is the name recorded in secrets.provider for values HashiCorp Vault keeps.
const Provider = "hcvault"

// Auth methods HCVAULT_AUTH_METHOD accepts.
const (
	AuthToken   = kvv2.AuthToken
	AuthAppRole = kvv2.AuthAppRole
)

// MaxValueBytes is the largest value the vault stores.
const MaxValueBytes = kvv2.MaxValueBytes

type (
	// Vault is a HashiCorp Vault KV v2 vault.
	Vault = kvv2.Vault
	// Auth supplies the token sent with each request.
	Auth = kvv2.Auth
	// AppRoleConfig configures login through an HashiCorp Vault AppRole auth mount.
	AppRoleConfig = kvv2.AppRoleConfig
	// Option adjusts how New validates its configuration.
	Option = kvv2.Option
)

func init() { kvv2.Register(kvv2.HashiCorpVault) }

// New returns a vault for the HashiCorp Vault server at address. Pass
// Namespace for Vault Enterprise or HCP Vault Dedicated.
func New(address string, auth Auth, mount string, opts ...Option) (*Vault, error) {
	return kvv2.New(kvv2.HashiCorpVault, address, auth, mount, opts...)
}

// StaticToken authenticates every request with a fixed HashiCorp Vault token.
func StaticToken(token string) (Auth, error) { return kvv2.StaticToken(kvv2.HashiCorpVault, token) }

// AppRole logs in to HashiCorp Vault with a role ID and secret ID and keeps the token fresh.
func AppRole(cfg AppRoleConfig) (Auth, error) { return kvv2.AppRole(kvv2.HashiCorpVault, cfg) }

// AllowInsecureHTTP lets New accept plain http:// on a non-loopback host, for
// disposable development and test servers only.
func AllowInsecureHTTP() Option { return kvv2.AllowInsecureHTTP() }

// Namespace sends every request, logins included, to the Vault namespace ns.
func Namespace(ns string) Option { return kvv2.Namespace(ns) }
