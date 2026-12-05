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
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// GatewayControllerWorkload is the workload a gateway's controller runs as: its credential names the gateway's id as
// subject, in the gateway's organization.
const GatewayControllerWorkload = "gateway-controller"

// GatewayCredentials gives each registration token a gateway-controller workload credential.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwsvc -out gateway_credentials_mock_test.go . GatewayCredentials:GatewayCredentialsMock
type GatewayCredentials interface {
	// Issue issues a credential with a gateway's token and returns what its controller presents.
	Issue(ctx context.Context, gateway *gwmodels.Gateway, tokenID uuid.UUID) (string, error)
	// Register records a credential the gateway's controller was given outside Agent Manager, with its token, by
	// the credential's id and the hex SHA-256 of its secret.
	Register(ctx context.Context, gateway *gwmodels.Gateway, tokenID uuid.UUID, id, secretHash string) error
	// RevokeToken revokes the credentials issued with a token.
	RevokeToken(ctx context.Context, tokenID uuid.UUID) error
	// RevokeGateway revokes every credential of a gateway.
	RevokeGateway(ctx context.Context, gatewayID uuid.UUID) error
}

// CredentialIssuer is the part of modkit.Runtime that makes and revokes workload credentials.
type CredentialIssuer interface {
	IssueCredential(ctx context.Context, req modkit.CredentialRequest) (modkit.Credential, error)
	RegisterCredential(ctx context.Context, req modkit.CredentialRequest, id, secretHash string) error
	RevokeCredential(ctx context.Context, id string) error
}

var errNoCredentialIssuer = errors.New("ai-gateway: workload credentials are not available before the module is activated")

// ControllerCredentials keeps gateways' gateway-controller credentials in the core, through the module runtime that
// Activate gives it, and records which token and gateway each belongs to.
type ControllerCredentials struct {
	db     *gorm.DB
	issuer atomic.Pointer[CredentialIssuer]
}

// NewControllerCredentials returns credentials that issue nothing until Use.
func NewControllerCredentials(db *gorm.DB) *ControllerCredentials {
	return &ControllerCredentials{db: db}
}

// Use sets the runtime that issues and revokes the credentials.
func (c *ControllerCredentials) Use(issuer CredentialIssuer) { c.issuer.Store(&issuer) }

func (c *ControllerCredentials) runtime() (CredentialIssuer, error) {
	if p := c.issuer.Load(); p != nil {
		return *p, nil
	}
	return nil, errNoCredentialIssuer
}

// controllerCredentialRequest is the credential request for a gateway's controller.
func controllerCredentialRequest(gateway *gwmodels.Gateway) modkit.CredentialRequest {
	return modkit.CredentialRequest{Workload: GatewayControllerWorkload, Subject: gateway.UUID.String(), OrgID: gateway.OUID}
}

// Issue issues a credential with a gateway's token and returns what its controller presents.
func (c *ControllerCredentials) Issue(ctx context.Context, gateway *gwmodels.Gateway, tokenID uuid.UUID) (string, error) {
	rt, err := c.runtime()
	if err != nil {
		return "", err
	}
	cred, err := rt.IssueCredential(ctx, controllerCredentialRequest(gateway))
	if err != nil {
		return "", fmt.Errorf("issuing the gateway's workload credential: %w", err)
	}
	if err := c.record(ctx, gateway, tokenID, cred.ID); err != nil {
		if revokeErr := rt.RevokeCredential(ctx, cred.ID); revokeErr != nil {
			slog.Error("failed to revoke an unrecorded gateway workload credential", "credentialID", cred.ID, "error", revokeErr)
		}
		return "", err
	}
	return cred.Secret, nil
}

// Register records a credential the gateway's controller was given outside Agent Manager, with its token.
func (c *ControllerCredentials) Register(ctx context.Context, gateway *gwmodels.Gateway, tokenID uuid.UUID, id, secretHash string) error {
	rt, err := c.runtime()
	if err != nil {
		return err
	}
	if err := rt.RegisterCredential(ctx, controllerCredentialRequest(gateway), id, secretHash); err != nil {
		return fmt.Errorf("registering the gateway's workload credential: %w", err)
	}
	return c.record(ctx, gateway, tokenID, id)
}

// record ties a credential to its gateway and token, once.
func (c *ControllerCredentials) record(ctx context.Context, gateway *gwmodels.Gateway, tokenID uuid.UUID, id string) error {
	credID, err := uuid.Parse(id)
	if err != nil {
		return fmt.Errorf("workload credential id %q: %w", id, err)
	}
	orgID, err := uuid.Parse(gateway.OUID)
	if err != nil {
		return fmt.Errorf("gateway organization %q: %w", gateway.OUID, err)
	}
	if _, err := dbx.InsertIfAbsent(c.db.WithContext(ctx), &gwmodels.GatewayWorkloadCredential{
		ID: credID, OrgID: orgID, GatewayID: gateway.UUID, TokenID: tokenID, CreatedAt: dbx.Now(),
	}); err != nil {
		return fmt.Errorf("recording the gateway's workload credential: %w", err)
	}
	return nil
}

// RevokeToken revokes the credentials issued with a token.
func (c *ControllerCredentials) RevokeToken(ctx context.Context, tokenID uuid.UUID) error {
	return c.revoke(ctx, "token_id = ?", tokenID)
}

// RevokeGateway revokes every credential of a gateway.
func (c *ControllerCredentials) RevokeGateway(ctx context.Context, gatewayID uuid.UUID) error {
	return c.revoke(ctx, "gateway_id = ?", gatewayID)
}

// revoke revokes the credentials the condition selects and forgets them. One already revoked is forgotten too.
func (c *ControllerCredentials) revoke(ctx context.Context, where string, arg uuid.UUID) error {
	var rows []gwmodels.GatewayWorkloadCredential
	if err := c.db.WithContext(ctx).Where(where, arg).Find(&rows).Error; err != nil {
		return fmt.Errorf("reading the gateway's workload credentials: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	rt, err := c.runtime()
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := rt.RevokeCredential(ctx, row.ID.String()); err != nil && !errors.Is(err, modkit.ErrNotFound) {
			return fmt.Errorf("revoking the gateway's workload credential: %w", err)
		}
		if err := c.db.WithContext(ctx).Delete(&gwmodels.GatewayWorkloadCredential{}, "id = ?", row.ID).Error; err != nil {
			return fmt.Errorf("forgetting the gateway's revoked workload credential: %w", err)
		}
	}
	return nil
}
