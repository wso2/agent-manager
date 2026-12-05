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

package gwsvc

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gatewaytoken"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// DefaultGatewaySeeder registers the gateway named in configuration, with the registration token the
// gateway is configured with and, when configured, its controller's workload credential, so a bundled
// gateway connects without a manual registration step. It is safe to run on every start: an existing
// gateway is kept, and the token and credential are added only when missing.
type DefaultGatewaySeeder struct {
	cfg      gwconfig.DefaultGateway
	gateways *PlatformGatewayService
	repo     gwrepo.GatewayRepository
	platform modkit.CoreAPI
	logger   *slog.Logger
}

// NewDefaultGatewaySeeder builds the seeder.
func NewDefaultGatewaySeeder(
	cfg gwconfig.DefaultGateway, gateways *PlatformGatewayService, repo gwrepo.GatewayRepository,
	platform modkit.CoreAPI, logger *slog.Logger,
) *DefaultGatewaySeeder {
	return &DefaultGatewaySeeder{cfg: cfg, gateways: gateways, repo: repo, platform: platform, logger: logger}
}

// Seed registers the default gateway and its token. It does nothing when no default gateway is configured.
func (s *DefaultGatewaySeeder) Seed(ctx context.Context) error {
	if s.cfg.Name == "" {
		return nil
	}
	token, err := s.token()
	if err != nil {
		return err
	}
	prefix, err := gatewaytoken.Prefix(token)
	if err != nil {
		return fmt.Errorf("default gateway token: %w", err)
	}

	ouID := s.cfg.OrgOUID
	// The core's default organization exists before modules activate; another
	// organization is created, with its default environment, on first use.
	env, err := LookupEnvironment(ctx, s.platform, ouID, gwmodels.DefaultEnvironmentName)
	if err != nil {
		return fmt.Errorf("default gateway: resolve the default environment: %w", err)
	}

	gateway, err := s.repo.GetByNameAndOrgID(s.cfg.Name, ouID)
	switch {
	case errors.Is(err, gwerr.ErrGatewayNotFound) || (err == nil && gateway == nil):
		created, regErr := s.gateways.RegisterGateway(ouID, s.cfg.Name, s.cfg.DisplayName, "", s.cfg.Vhost, "",
			false, s.cfg.FunctionalityType, nil, []string{env.ID}, gwmodels.GatewayHostingManaged)
		if regErr != nil {
			return fmt.Errorf("default gateway: register %q: %w", s.cfg.Name, regErr)
		}
		s.logger.Info("Registered the default gateway", "name", s.cfg.Name, "gatewayID", created.ID, "ouID", ouID)
		if gateway, err = s.repo.GetByNameAndOrgID(s.cfg.Name, ouID); err != nil {
			return fmt.Errorf("default gateway: read back %q: %w", s.cfg.Name, err)
		}
	case err != nil:
		return fmt.Errorf("default gateway: look up %q: %w", s.cfg.Name, err)
	case gateway.Vhost != s.cfg.Vhost:
		s.logger.Warn("The default gateway is registered with another vhost; keeping the registered one",
			"name", s.cfg.Name, "registered", gateway.Vhost, "configured", s.cfg.Vhost)
	}

	tokenID, err := s.ensureToken(ctx, gateway, token, prefix)
	if err != nil {
		return err
	}
	if err := s.ensureCredential(ctx, gateway, tokenID); err != nil {
		return err
	}
	return s.ensureThunderKeyManager(gateway)
}

// token is the configured token, or the content of the configured token file.
func (s *DefaultGatewaySeeder) token() (string, error) {
	if s.cfg.Token != "" {
		return s.cfg.Token, nil
	}
	raw, err := os.ReadFile(s.cfg.TokenFile)
	if err != nil {
		return "", fmt.Errorf("default gateway token: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}

// ensureToken stores the token's hash for the gateway unless it is already an active token of it, and
// returns the token's id.
func (s *DefaultGatewaySeeder) ensureToken(ctx context.Context, gateway *gwmodels.Gateway, token, prefix string) (uuid.UUID, error) {
	existing, err := s.repo.GetActiveTokenByPrefix(ctx, prefix)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, fmt.Errorf("default gateway: look up its token: %w", err)
	}
	if err == nil && existing != nil {
		if existing.GatewayUUID != gateway.UUID || !verifyToken(token, existing.TokenHash, existing.Salt) {
			return uuid.Nil, errors.New("default gateway: its token's prefix belongs to another token; configure a new token")
		}
		return existing.UUID, nil
	}
	salt, err := generateSalt()
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	if err := s.repo.CreateToken(&gwmodels.GatewayToken{
		UUID: id, GatewayUUID: gateway.UUID, TokenPrefix: prefix, TokenHash: hashToken(token, salt),
		Salt: hex.EncodeToString(salt), Status: "active",
	}); err != nil {
		return uuid.Nil, fmt.Errorf("default gateway: store its token: %w", err)
	}
	s.gateways.InvalidateGatewayTokensCache(gateway.UUID)
	s.logger.Info("Stored the default gateway's registration token", "name", s.cfg.Name, "gatewayID", gateway.UUID)
	return id, nil
}

// maxCredentialHashFile bounds the credential hash file: an id and a hash.
const maxCredentialHashFile = 1 << 10

// ensureCredential registers the workload credential "amp init ai-gateway" gave the gateway's controller,
// from its id and secret hash, as the gateway's gateway-controller credential with its token. Without a
// configured file it does nothing.
func (s *DefaultGatewaySeeder) ensureCredential(ctx context.Context, gateway *gwmodels.Gateway, tokenID uuid.UUID) error {
	if s.cfg.CredentialHashFile == "" {
		return nil
	}
	if s.gateways.credentials == nil {
		return errors.New("default gateway: workload credentials are not available")
	}
	f, err := os.Open(s.cfg.CredentialHashFile)
	if err != nil {
		return fmt.Errorf("default gateway credential: %w", err)
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxCredentialHashFile))
	if err != nil {
		return fmt.Errorf("default gateway credential: %w", err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) != 2 {
		return fmt.Errorf("default gateway credential: %s holds a credential id and a secret hash", s.cfg.CredentialHashFile)
	}
	if err := s.gateways.credentials.Register(ctx, gateway, tokenID, fields[0], fields[1]); err != nil {
		return fmt.Errorf("default gateway: %w", err)
	}
	s.logger.Info("Registered the default gateway's workload credential", "name", s.cfg.Name, "gatewayID", gateway.UUID,
		"credentialID", fields[0])
	return nil
}

// ensureThunderKeyManager records the platform identity provider that "amp init ai-gateway"
// writes into the gateway's config.toml, so agent OAuth, which accepts only recorded issuers,
// accepts the one the gateway trusts. A managed gateway refuses identity providers through the
// API, so nothing else would record it. Without a configured issuer it does nothing, and a
// record that already matches is left as it is.
func (s *DefaultGatewaySeeder) ensureThunderKeyManager(gateway *gwmodels.Gateway) error {
	if s.cfg.ThunderIssuer == "" {
		return nil
	}
	name := gwmodels.ThunderKeyManagerIdentityProviderName
	existing, err := s.repo.ListIdentityProvidersByGateway(gateway.UUID.String())
	if err != nil {
		return fmt.Errorf("default gateway: list its identity providers: %w", err)
	}
	for _, p := range existing {
		if p.Name == name && p.Type == gwmodels.IdentityProviderTypeSystem &&
			p.Issuer == s.cfg.ThunderIssuer && p.JWKSUri == s.cfg.ThunderJWKSURL {
			return nil
		}
	}
	now := time.Now()
	if err := s.repo.UpsertIdentityProvider(&gwmodels.GatewayIdentityProvider{
		UUID:        uuid.New(),
		GatewayUUID: gateway.UUID,
		Name:        name,
		Issuer:      s.cfg.ThunderIssuer,
		JWKSUri:     s.cfg.ThunderJWKSURL,
		Description: "The platform identity provider, from the gateway's configuration",
		Type:        gwmodels.IdentityProviderTypeSystem,
		CreatedAt:   now,
		UpdatedAt:   now,
	}); err != nil {
		return fmt.Errorf("default gateway: record its %s identity provider: %w", name, err)
	}
	s.logger.Info("Recorded the default gateway's platform identity provider",
		"name", s.cfg.Name, "gatewayID", gateway.UUID, "issuer", s.cfg.ThunderIssuer)
	return nil
}
