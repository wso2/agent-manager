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

// Package gwinit writes the AI Gateway's registration token at "amp init ai-gateway". The
// gateway's own configuration, keys, certificate and admin password are the deployment's
// (deployments/compose/gateway/render.sh in the Compose stack).
package gwinit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gatewaytoken"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspankey"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/initfiles"
)

// RegistrationTokenFile, relative to the output directory, holds the token the gateway connects
// with; Agent Manager reads it to register the default gateway.
const RegistrationTokenFile = "registration-token"

// KeysDir is the folder amp-api writes the gateways' public keys file in, which the collector
// reads; SpanKeyDir is the one for the bundled gateway's key, which gateway-runtime reads.
const (
	KeysDir    = "gateway-keys"
	SpanKeyDir = "gateway-span-key"
)

// KeysFile is the gateways' public keys file in KeysDir.
const KeysFile = "jwks.json"

// WriteGateway writes the gateway's registration token into dir: the configured one, or one
// generated on the first run and kept afterwards. A configured token replaces a kept one. It gives
// the gateway key folders to amp-api, and writes a keys file no gateway key matches when there is
// none.
func WriteGateway(cfg *GatewayConfig, dir string) error {
	owner, err := initfiles.ParseOwner(cfg.CoreOwner)
	if err != nil {
		return fmt.Errorf("AMP_FILE_OWNER: %w", err)
	}
	for _, sub := range []string{".", KeysDir, SpanKeyDir} {
		if err := initfiles.ChownDir(filepath.Join(dir, sub), owner); err != nil {
			return err
		}
	}
	// gateway-runtime reaches the bundled gateway's key through amp-api's group; others cannot list it.
	if err := os.Chmod(filepath.Join(dir, SpanKeyDir), 0o750); err != nil {
		return fmt.Errorf("gateway key folder: %w", err)
	}
	// The collector needs the file to start, also before amp-api writes it or with the module off.
	if _, err := initfiles.WriteOnce(filepath.Join(dir, KeysDir, KeysFile), 0o644, owner, gwspankey.PlaceholderKeySet); err != nil {
		return fmt.Errorf("gateway public keys: %w", err)
	}
	tokenPath := filepath.Join(dir, RegistrationTokenFile)
	if cfg.RegistrationToken != "" {
		err = initfiles.WriteFile(tokenPath, []byte(cfg.RegistrationToken), 0o600, owner)
	} else {
		var token []byte
		token, err = initfiles.WriteOnce(tokenPath, 0o600, owner, func() ([]byte, error) {
			t, err := gatewaytoken.New()
			return []byte(t), err
		})
		cfg.RegistrationToken = strings.TrimSpace(string(token))
	}
	if err != nil {
		return fmt.Errorf("gateway registration token: %w", err)
	}
	if _, err := gatewaytoken.Prefix(cfg.RegistrationToken); err != nil {
		return fmt.Errorf("%s: %w", tokenPath, err)
	}
	return nil
}

// GatewayConfig is what the registration token depends on.
type GatewayConfig struct {
	// RegistrationToken is the gateway's control-plane token; generated and kept when empty.
	RegistrationToken string
	// CoreOwner is the "uid:gid" the token is given, which the core reads.
	CoreOwner string
}

// keyPrefix is how the module's settings are named in the environment.
const keyPrefix = "MODULE_AI_GATEWAY_"

// LoadGatewayConfig reads the registration token from the module's settings.
func LoadGatewayConfig(get func(key string) string) (*GatewayConfig, error) {
	cfg := &GatewayConfig{RegistrationToken: strings.TrimSpace(get("DEFAULT_GATEWAY_TOKEN"))}
	if cfg.RegistrationToken != "" {
		if _, err := gatewaytoken.Prefix(cfg.RegistrationToken); err != nil {
			return nil, fmt.Errorf("%sDEFAULT_GATEWAY_TOKEN: %w", keyPrefix, err)
		}
	}
	return cfg, nil
}
