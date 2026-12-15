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

package aihub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// ConnectionService checks that an API portal answers and accepts this
// control plane's credential.
type ConnectionService interface {
	// CheckPortal calls the portal once with its credential and says whether it
	// answered and accepted the credential. It only reads. The portal's
	// events are set up by the portal's admin, with a webhook secret from
	// /webhook-secrets: this control plane never writes the portal's webhooks.
	CheckPortal(ctx context.Context, orgID, portalHandle string) (*ConnectionCheck, error)
}

type connectionService struct {
	portals     PortalRepository
	credentials Credentials
	client      portalclient.Client
	logger      *slog.Logger
}

// NewConnectionService creates the ConnectionService.
func NewConnectionService(
	portals PortalRepository, credentials Credentials, client portalclient.Client, logger *slog.Logger,
) ConnectionService {
	return &connectionService{portals: portals, credentials: credentials, client: client, logger: logger}
}

// ConnectionCheck is what calling a portal once showed.
type ConnectionCheck struct {
	OK bool
	// Failure is a portalclient.Failure when OK is false.
	Failure string
	// Message says what to fix, for people.
	Message string
}

// connectionCheckMessages say what to fix for each kind of failed call.
var connectionCheckMessages = map[portalclient.Failure]string{
	portalclient.FailureUnreachable:      "The portal could not be reached at its URL. Check the URL and that the portal is running.",
	portalclient.FailureTLS:              "The portal's TLS certificate is not trusted, or a proxy in front of it ended the TLS connection.",
	portalclient.FailureUnauthorized:     "The portal refused the key. Edit it and enter a valid Portal Access Key.",
	portalclient.FailureRejected:         "The portal refused the request.",
	portalclient.FailureUnexpectedStatus: "The portal did not answer as expected.",
}

// targetReadAttempts bounds how often portalTarget reads again while the portal keeps changing.
const targetReadAttempts = 3

// portalTarget reads the portal and its key as one revision. An edit writes the URL and
// the key in one transaction, but they are read separately here, so the row is read again
// after the key: if it changed in between, both are read again. The key never goes to a
// URL it wasn't stored with.
func (s *connectionService) portalTarget(ctx context.Context, orgID, portalHandle string) (*Portal, portalclient.Target, error) {
	if err := checkText(portalHandle); err != nil {
		return nil, portalclient.Target{}, err
	}
	handle := strings.TrimSpace(portalHandle)
	for range targetReadAttempts {
		portal, err := s.getPortal(ctx, orgID, handle)
		if err != nil {
			return nil, portalclient.Target{}, err
		}
		target, err := s.credentials.Target(ctx, portal)
		if err != nil {
			return nil, portalclient.Target{}, err
		}
		again, err := s.getPortal(ctx, orgID, handle)
		if err != nil {
			return nil, portalclient.Target{}, err
		}
		if again.ID == portal.ID && again.UpdatedAt.Equal(portal.UpdatedAt) {
			return portal, target, nil
		}
	}
	return nil, portalclient.Target{}, fmt.Errorf("%w: the API portal is being changed; try again", httpx.ErrConflict)
}

func (s *connectionService) getPortal(ctx context.Context, orgID, handle string) (*Portal, error) {
	portal, err := s.portals.GetByHandle(ctx, orgID, handle)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPortalNotFound
		}
		return nil, fmt.Errorf("failed to get API portal: %w", err)
	}
	return portal, nil
}

func (s *connectionService) CheckPortal(ctx context.Context, orgID, portalHandle string) (*ConnectionCheck, error) {
	portal, target, err := s.portalTarget(ctx, orgID, portalHandle)
	if err != nil {
		return nil, err
	}
	// The portal's own connection check: 204 when the key is valid (a Portal Access Key or
	// the portal's instance key).
	err = s.client.CheckConnection(ctx, target)
	if err == nil {
		return &ConnectionCheck{OK: true, Message: "The portal answered and accepted this control plane's credential."}, nil
	}
	var portalErr *portalclient.Error
	if !errors.As(err, &portalErr) {
		return nil, fmt.Errorf("failed to call the API portal: %w", err)
	}
	s.logger.InfoContext(ctx, "API portal connection check failed", "orgID", orgID, "portal", portal.Handle,
		"failure", portalErr.Failure, "status", portalErr.StatusCode, "error", err)
	msg := connectionCheckMessages[portalErr.Failure]
	if msg == "" {
		msg = connectionCheckMessages[portalclient.FailureUnexpectedStatus]
	}
	return &ConnectionCheck{OK: false, Failure: string(portalErr.Failure), Message: msg}, nil
}
