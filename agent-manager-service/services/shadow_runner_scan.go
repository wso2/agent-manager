// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/requests"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const (
	// shadowScanTokenRequestTimeout bounds the identity provider call,
	// including its retries, as for the build token.
	shadowScanTokenRequestTimeout = 10 * time.Second
	// shadowCancelCorrelateTimeout bounds recomputing possible duplicates
	// after a scan is cancelled, which goes on when the request ends.
	shadowCancelCorrelateTimeout = 30 * time.Second
	// shadowScanTokenMinValidity is the least lifetime a scan token may have
	// left when it is issued. The identity provider issues one-hour tokens, so
	// asking for the full hour would refuse every token.
	shadowScanTokenMinValidity = 50 * time.Minute
	// shadowScanTokenLife is how long a scan token lives. A scan created
	// longer ago cannot be published with a scan token any more: its own
	// token has expired, and its results file is uploaded from the console.
	shadowScanTokenLife = time.Hour
)

// ShadowRunnerScan is a pending source code scan and the parts of the scan
// command that runs it. The token is handed out once and never stored (only
// its SHA-256, which binds it to the scan); it is
// empty, with a zero ExpiresAt, when the scan was created without direct
// upload.
type ShadowRunnerScan struct {
	ScanID    uuid.UUID
	Token     string
	ExpiresAt time.Time
	AMPURL    string
	Image     string
}

// ShadowScanTokenIssuer obtains the token a source code scan command
// publishes its results with: an access token for the organization carrying
// the amp:shadow-agent:publish scope and nothing else.
type ShadowScanTokenIssuer interface {
	IssueScanToken(ctx context.Context, ouID string) (token string, expiresAt time.Time, err error)
}

// ShadowScanRunner is what this deployment gives a source code scan command.
// A zero value is turned off: it refuses every scan command as not set up and
// every publish as turned off.
type ShadowScanRunner struct {
	// Enabled is AMP_SHADOW_RUNNER_ENABLED: scan commands may be created and
	// their results published.
	Enabled bool
	// Issuer is nil when source code scans are turned off or not set up: the
	// scan client (IDP_TOKEN_URL, AMP_SHADOW_RUNNER_CLIENT_ID,
	// AMP_SHADOW_RUNNER_CLIENT_SECRET) is missing or may not be used, or
	// SERVER_PUBLIC_URL or the image is missing.
	Issuer ShadowScanTokenIssuer
	// ClientID is the client the scan tokens are issued to
	// (AMP_SHADOW_RUNNER_CLIENT_ID), for the audit trail.
	ClientID string
	// AMPURL is SERVER_PUBLIC_URL without a trailing slash; empty when unset.
	AMPURL string
	// Image is the scan command's container image; empty when
	// AMP_SHADOW_RUNNER_IMAGE is unset and this build has no published runner.
	Image string
	// unavailable says why scan commands are refused: turned off, or Issuer,
	// AMPURL or Image missing. Empty on a zero value, which is refused as not
	// set up.
	unavailable string
}

// NewShadowScanRunner builds the scan command settings from the config. While
// AMP_SHADOW_RUNNER_ENABLED is off, creating a scan command is refused as
// turned off and no identity provider client is built. A missing
// SERVER_PUBLIC_URL, scan client or image (AMP_SHADOW_RUNNER_IMAGE, which has
// no default on a build whose runner was never published, such as a source
// build), or a scan client that may not be used (see
// config.Config.ShadowRunnerClientConflicts), does not stop the service:
// creating a scan command is then refused with a message saying why. The scan
// token is never obtained with IDP_CLIENT_ID.
func NewShadowScanRunner(cfg config.Config, logger *slog.Logger) ShadowScanRunner {
	runner := ShadowScanRunner{
		Enabled:     cfg.ShadowRunner.Enabled,
		Issuer:      nil,
		ClientID:    strings.TrimSpace(cfg.ShadowRunner.ClientID),
		AMPURL:      shadowRunnerAMPURL(cfg),
		Image:       cfg.ShadowRunner.Image,
		unavailable: "",
	}
	// While Shadow Agent Discovery itself is off (SHADOW_AGENTS_ENABLED) its
	// routes are not served, so the runner's state is not logged.
	logState := cfg.ShadowAgentsEnabled
	if !runner.Enabled {
		runner.unavailable = "they are not turned on (AMP_SHADOW_RUNNER_ENABLED)"
		if logState {
			logger.Info("Source code scans disabled; scan commands and their results are refused")
		}
		return runner
	}
	missing := []string{}
	if _, err := config.OrganizationTokenURL(cfg.IDP.TokenURL, "ou"); err != nil {
		missing = append(missing, "a usable IDP_TOKEN_URL")
	}
	if runner.ClientID == "" {
		missing = append(missing, "AMP_SHADOW_RUNNER_CLIENT_ID")
	}
	if cfg.ShadowRunner.ClientSecret == "" {
		missing = append(missing, "AMP_SHADOW_RUNNER_CLIENT_SECRET")
	}
	if runner.AMPURL == "" {
		missing = append(missing, "SERVER_PUBLIC_URL")
	}
	if runner.Image == "" {
		missing = append(missing, "AMP_SHADOW_RUNNER_IMAGE")
	}
	reasons := []string{}
	if len(missing) > 0 {
		reasons = append(reasons, "they need "+joinWithAnd(missing)+" to be set")
	}
	reasons = append(reasons, cfg.ShadowRunnerClientConflicts()...)
	if len(reasons) > 0 {
		runner.unavailable = strings.Join(reasons, "; ")
		if logState {
			logger.Info("Source code scan commands are off", "reason", runner.unavailable)
		}
		return runner
	}
	runner.Issuer = &shadowScanTokenIssuer{
		minter: newOrgClientTokenMinter(cfg.IDP.TokenURL, runner.ClientID, cfg.ShadowRunner.ClientSecret,
			cfg.ShadowRunner.Resource, cfg.ShadowRunner.OrgTokenEndpointEnabled,
			requests.NewRetryableHTTPClient(&http.Client{})),
	}
	return runner
}

// joinWithAnd joins items as "a", "a and b" or "a, b and c".
func joinWithAnd(items []string) string {
	if len(items) <= 1 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// shadowRunnerAMPURL is the address the scan command publishes to:
// AMP_SHADOW_RUNNER_AMP_URL when set, else SERVER_PUBLIC_URL.
func shadowRunnerAMPURL(cfg config.Config) string {
	u := strings.TrimSpace(cfg.ShadowRunner.AMPURL)
	if u == "" {
		u = strings.TrimSpace(cfg.ServerPublicURL)
	}
	return strings.TrimRight(u, "/")
}

type shadowScanTokenIssuer struct {
	minter *orgClientTokenMinter
}

func (i *shadowScanTokenIssuer) IssueScanToken(ctx context.Context, ouID string) (string, time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, shadowScanTokenRequestTimeout)
	defer cancel()
	return i.minter.mint(ctx, ouID, rbac.ShadowAgentPublish.Scope(), shadowScanTokenMinValidity)
}

// NewShadowAgentServiceWithScanRunner creates a ShadowAgentService that
// creates source code scan commands and accepts their results when runner is
// enabled and set up. NewShadowAgentService creates one that refuses both.
func NewShadowAgentServiceWithScanRunner(
	repo repositories.ShadowAgentRepository, connectors ShadowConnectors, agents ShadowAgentLookup,
	encryptionKey []byte, logger *slog.Logger, runner ShadowScanRunner,
) ShadowAgentService {
	return &shadowAgentService{
		repo: repo, connectors: connectors, agents: agents, encryptionKey: encryptionKey, logger: logger, now: time.Now,
		runner: runner, inventoryUploads: newShadowUploadCount(), resultUploads: newShadowUploadCount(),
		scans: newShadowScanCount(), testSlots: shadowSourceTestSlots(),
	}
}

func (s *shadowAgentService) CreateRunnerScan(
	ctx context.Context, ouID string, id uuid.UUID, opts models.ShadowScanOptions,
) (*ShadowRunnerScan, error) {
	c, err := s.loadConnection(ctx, ouID, id)
	if err != nil {
		return nil, err
	}
	if spec, ok := sa.Provider(c.Provider); !ok || !spec.SourceHost {
		return nil, fmt.Errorf("%w: only source code repository connections (GitHub) have a scan command",
			utils.ErrInvalidInput)
	}
	if sa.SelfHostedGitHub(c.Config) {
		// Saved with a self-hosted server's URL before they were removed: the
		// command would scan another account on github.com, so none is issued.
		return nil, fmt.Errorf("%w: self-hosted GitHub servers (GitHub Enterprise Server and GHE.com) are no longer "+
			"supported. Edit and save the source to scan the organization on github.com, or delete it",
			utils.ErrInvalidInput)
	}
	if !s.runner.Enabled || s.runner.Issuer == nil || s.runner.AMPURL == "" || s.runner.Image == "" {
		err := utils.ErrShadowScanCommandUnavailable
		if s.runner.unavailable != "" {
			err = fmt.Errorf("%w: %s", utils.ErrShadowScanCommandUnavailable, s.runner.unavailable)
		}
		s.logger.Warn("Refused a source code scan command", "ouID", ouID, "reason", err.Error())
		return nil, err
	}
	// Limit how often scan commands are generated, before any token is issued.
	if err := s.commands.take(ouID, c.ID, s.now()); err != nil {
		return nil, err
	}

	scanID := uuid.New()
	if !opts.DirectUpload {
		// No token: the results file is uploaded from the console by a
		// signed-in user, so there is no credential to account for. Record
		// the scan it created, so the trail does not say a token was issued.
		out, err := s.createPendingRunnerScan(ctx, ouID, c.ID, scanID, opts, "", time.Time{})
		if err != nil {
			return nil, err
		}
		audit.Record(ctx, audit.ActionShadowScanCreate,
			audit.Org(ouID),
			audit.ResourceNamed(audit.ResourceShadowConnection, c.ID.String(), c.Name))
		return out, nil
	}
	// Handing out a live token for the organization: record the intent first
	// and refuse to proceed if the trail is unavailable.
	attempt, err := audit.Begin(ctx, audit.ActionShadowScanTokenIssue,
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceShadowConnection, c.ID.String(), c.Name),
		audit.Detail("provider", c.Provider),
		audit.Detail("scanId", scanID.String()),
		audit.Detail("clientId", s.runner.ClientID),
		audit.Detail("aiReview", opts.AIReview),
	)
	if err != nil {
		return nil, err
	}
	out, err := s.startRunnerScan(ctx, ouID, c.ID, scanID, opts)
	attempt.Complete(ctx, err)
	return out, err
}

// startRunnerScan obtains the token, then creates the pending scan. A token
// that could not be issued leaves no scan behind, and a token whose scan could
// not be created is dropped unseen, so a token is never handed out without a
// scan to publish to.
func (s *shadowAgentService) startRunnerScan(
	ctx context.Context, ouID string, connectionID, scanID uuid.UUID, opts models.ShadowScanOptions,
) (*ShadowRunnerScan, error) {
	token, expiresAt, err := s.runner.Issuer.IssueScanToken(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to issue the scan token: %w", err)
	}
	return s.createPendingRunnerScan(ctx, ouID, connectionID, scanID, opts, token, expiresAt)
}

// createPendingRunnerScan creates the pending scan and returns the parts of
// its scan command, with token when the scan has one.
func (s *shadowAgentService) createPendingRunnerScan(
	ctx context.Context, ouID string, connectionID, scanID uuid.UUID, opts models.ShadowScanOptions,
	token string, expiresAt time.Time,
) (*ShadowRunnerScan, error) {
	scan := &models.ShadowScan{
		ID:            scanID,
		OUID:          ouID,
		Status:        models.ShadowScanPending,
		ConnectionIDs: []string{connectionID.String()},
		Options:       opts,
		Results:       []models.ShadowScanConnectionResult{},
		RequestedBy:   audit.BuildEvent(ctx, audit.ActionShadowScanTokenIssue).ActorID,
	}
	if token != "" {
		// Only its hash is kept, so a publish can be bound to this scan.
		sum := sha256.Sum256([]byte(token))
		scan.ScanTokenSHA256 = sum[:]
	}
	if err := s.repo.CreatePendingScan(ctx, scan); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// The platform was deleted after it was read.
			return nil, utils.ErrShadowConnectionNotFound
		}
		return nil, fmt.Errorf("failed to create the scan: %w", err)
	}
	return &ShadowRunnerScan{
		ScanID:    scanID,
		Token:     token,
		ExpiresAt: expiresAt,
		AMPURL:    s.runner.AMPURL,
		Image:     s.runner.Image,
	}, nil
}

// CancelRunnerScan cancels a scan of the org. A pending source code scan
// fails with no results: its results file will not be uploaded, and results
// published or uploaded for it later are refused. A queued or running cloud
// scan fails at once (see repositories.ShadowAgentRepository.CancelActiveScan);
// the workers scanning its connections stop within a few seconds. A scan that has finished is refused
// with utils.ErrShadowScanFinished, or utils.ErrShadowScanNotPending when it
// was a pending scan that was cancelled or expired.
func (s *shadowAgentService) CancelRunnerScan(ctx context.Context, ouID string, scanID uuid.UUID) (*models.ShadowScan, error) {
	scan, err := s.GetScan(ctx, ouID, scanID)
	if err != nil {
		return nil, err
	}
	switch scan.Status {
	case models.ShadowScanPending:
		return s.cancelPendingScan(ctx, ouID, scanID)
	case models.ShadowScanQueued, models.ShadowScanRunning:
		return s.cancelActiveScan(ctx, ouID, scanID)
	default:
		return nil, shadowScanFinishedError(scan)
	}
}

func (s *shadowAgentService) cancelPendingScan(ctx context.Context, ouID string, scanID uuid.UUID) (*models.ShadowScan, error) {
	cancelled, err := s.repo.CancelPendingScan(ctx, ouID, scanID, s.now().UTC())
	if err != nil {
		return nil, fmt.Errorf("failed to cancel the scan: %w", err)
	}
	scan, err := s.GetScan(ctx, ouID, scanID)
	if err != nil {
		return nil, err
	}
	if !cancelled {
		// Its results arrived in the meantime.
		if err := repositories.ShadowScanNotPendingError(scan); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("failed to cancel the scan %s: it is still pending", scanID)
	}
	s.pruneScansLater(ctx, ouID, scan.ConnectionIDs)
	return scan, nil
}

func (s *shadowAgentService) cancelActiveScan(ctx context.Context, ouID string, scanID uuid.UUID) (*models.ShadowScan, error) {
	cancelled, err := s.repo.CancelActiveScan(ctx, ouID, scanID, s.now().UTC())
	if err != nil {
		return nil, fmt.Errorf("failed to cancel the scan: %w", err)
	}
	scan, err := s.GetScan(ctx, ouID, scanID)
	if err != nil {
		return nil, err
	}
	if !cancelled {
		if scan.Status == models.ShadowScanQueued || scan.Status == models.ShadowScanRunning {
			// Every connection has finished: a replica from before scans
			// were split into tasks, running the scan whole, is recording
			// it (only during a rolling upgrade).
			return nil, fmt.Errorf("%w: every platform has been scanned", utils.ErrShadowScanFinished)
		}
		// It finished in the meantime.
		return nil, shadowScanFinishedError(scan)
	}
	if scan.StartedAt != nil {
		// The connections that finished kept their agents: possible
		// duplicates across connections are recomputed as at the end of a
		// scan, and a failure there is only logged.
		correlateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shadowCancelCorrelateTimeout)
		err := correlateShadowOrg(correlateCtx, s.repo, ouID, s.now().UTC())
		cancel()
		if err != nil {
			s.logger.Error("Failed to correlate agents across connections", "ouID", ouID, "scanId", scanID, "error", err)
		}
	}
	s.pruneScansLater(ctx, ouID, scan.ConnectionIDs)
	return scan, nil
}

// shadowScanFinishedError is the error for cancelling a scan that has
// finished. A pending scan that ended with no results (cancelled, expired,
// superseded, or its platform deleted) says so, as a publish to it does.
func shadowScanFinishedError(scan *models.ShadowScan) error {
	for _, r := range scan.Results {
		if models.ShadowScanEndedWithoutResults(r.Message) {
			return repositories.ShadowScanNotPendingError(scan)
		}
	}
	return fmt.Errorf("%w: %s", utils.ErrShadowScanFinished, scan.Status)
}
