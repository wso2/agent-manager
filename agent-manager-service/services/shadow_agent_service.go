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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Shadow Agent Discovery limits.
const (
	maxShadowConnectionsPerOrg  = 50
	maxShadowNameLength         = 100
	shadowConnectionTestTimeout = 2 * time.Minute
	// maxShadowSourceTestsInFlight is how many source tests one server
	// process runs at once. A test reads each platform reply whole, up to
	// 32 MiB, and decodes it.
	maxShadowSourceTestsInFlight = 4
)

// shadowSourceTestSlots are the source test slots of this server process:
// every service shares them, and both test routes take one.
var shadowSourceTestSlots = sync.OnceValue(func() chan struct{} {
	return make(chan struct{}, maxShadowSourceTestsInFlight)
})

// ShadowConnectors are the connectors by platform.
type ShadowConnectors map[string]sa.Connector

// ShadowConnectionInput creates or updates a connection.
type ShadowConnectionInput struct {
	Name      string
	Provider  string
	Endpoints map[string]string
	// Settings are field values by the provider's field keys.
	Settings map[string]any
	// RemoveSecrets, on update, names optional secret fields whose stored
	// value is removed (for example the AWS session token).
	RemoveSecrets []string
}

// ShadowConnectionView is a connection as the API shows it: no secret.
type ShadowConnectionView struct {
	Connection       models.ShadowConnection
	Settings         map[string]any
	EndpointWarnings []string
}

// ShadowFindingView is an agent with its evidence and possible duplicates.
type ShadowFindingView struct {
	Row     repositories.ShadowFindingRow
	Signals []models.ShadowFindingSignal
	Related []ShadowRelationView
}

// ShadowRelationView is a relation with the related finding's name.
type ShadowRelationView struct {
	models.ShadowFindingRelation
	DisplayName string
	Provider    string
}

// ShadowAgentService is Shadow Agent Discovery: platform connections, scans
// of the platforms' agent listings, and the agents they found. Every
// credential change is recorded fail-closed in the audit trail before it
// applies.
type ShadowAgentService interface {
	ListConnections(ctx context.Context, ouID string) ([]ShadowConnectionView, error)
	GetConnection(ctx context.Context, ouID string, id uuid.UUID) (*ShadowConnectionView, error)
	CreateConnection(ctx context.Context, ouID string, in ShadowConnectionInput) (*ShadowConnectionView, error)
	UpdateConnection(ctx context.Context, ouID string, id uuid.UUID, in ShadowConnectionInput) (*ShadowConnectionView, error)
	DeleteConnection(ctx context.Context, ouID string, id uuid.UUID) error
	TestConnection(ctx context.Context, ouID string, id uuid.UUID) (*models.ShadowConnectionTestInfo, error)
	// TestConnectionDraft tests a connection form before it is saved: a new
	// connection (id nil), or the unsaved changes to a saved one, whose stored
	// secrets fill the empty secret fields as an update would. Nothing is
	// stored, not even the test result.
	TestConnectionDraft(ctx context.Context, ouID string, id *uuid.UUID, in ShadowConnectionInput) (*models.ShadowConnectionTestInfo, error)
	// CreateRunnerScan creates a pending scan of a GitHub connection and,
	// with opts.DirectUpload, the scan token its scan command publishes with.
	CreateRunnerScan(ctx context.Context, ouID string, id uuid.UUID, opts models.ShadowScanOptions) (*ShadowRunnerScan, error)
	// PublishRunnerScan saves the code agents a source code scan command
	// confirmed, and the repositories it scanned and could not scan, and
	// finishes its pending scan. bodySHA256 is the SHA-256 of the request
	// body: a repeat of the publish that finished the scan gets its outcome.
	// Results split into parts come one part a publish; the scan finishes
	// when every part is in.
	PublishRunnerScan(ctx context.Context, ouID string, scanID uuid.UUID,
		req *models.PublishShadowScanRequest, bodySHA256 []byte) (*models.PublishShadowScanResponse, error)
	// CheckRunnerScanToken fails with utils.ErrShadowScanNotFound when the
	// organization has no scan scanID, and with
	// utils.ErrShadowScanTokenNotForScan unless the request's scan token is
	// the one issued for that scan. A publish calls it before it takes an
	// upload slot; PublishRunnerScan checks the token again.
	CheckRunnerScanToken(ctx context.Context, ouID string, scanID uuid.UUID) error
	// UploadRunnerScanResults saves a source code scan's results file,
	// uploaded by a signed-in user, as PublishRunnerScan saves a publish.
	UploadRunnerScanResults(ctx context.Context, ouID string, scanID uuid.UUID,
		req *models.PublishShadowScanRequest) (*models.PublishShadowScanResponse, error)
	// UploadInventory saves the agents of a Bring your own inventory file
	// (JSON, CSV or Excel) for the connection, as a finished scan of it. The
	// file adds to the inventory: agents with a stored id are updated, new ids
	// are added, and the connection's agents not in it are kept.
	UploadInventory(ctx context.Context, ouID string, id uuid.UUID, fileName string, data []byte) (*ShadowInventoryUpload, error)
	// CountInventoryUpload counts one inventory upload of the organization,
	// once it has an upload slot and before its file is read. It fails with utils.ErrShadowInventoryUploadLimit
	// when the organization has made SHADOW_AGENTS_INVENTORY_UPLOADS_PER_HOUR
	// this hour.
	CountInventoryUpload(ouID string) error
	// CountResultUpload counts one scan results upload or publish of the
	// organization, once it has an upload slot and before its body is read: a
	// console upload, a publish and
	// a part share the count. It fails with utils.ErrShadowResultUploadLimit
	// when the organization has made SHADOW_AGENTS_RESULT_UPLOADS_PER_HOUR
	// this hour.
	CountResultUpload(ouID string) error
	// CancelRunnerScan cancels a pending source code scan that will get no
	// results, or a queued or running cloud scan.
	CancelRunnerScan(ctx context.Context, ouID string, scanID uuid.UUID) (*models.ShadowScan, error)

	// CreateScan queues a scan of the given connections, or of every
	// connection when none is given. It fails with utils.ErrShadowScanLimit
	// when the organization has started SHADOW_AGENTS_SCANS_PER_HOUR scans
	// this hour.
	CreateScan(ctx context.Context, ouID string, connectionIDs []uuid.UUID) (*models.ShadowScan, error)
	// ListScans returns a page of the org's scans, newest first, and the
	// count of all its scans.
	ListScans(ctx context.Context, ouID string, limit, offset int) ([]models.ShadowScan, int, error)
	GetScan(ctx context.Context, ouID string, id uuid.UUID) (*models.ShadowScan, error)
	// ClearScans deletes the org's finished scans; a queued or running scan is
	// kept. Agents still found are kept; agents no longer found or deleted,
	// not onboarded, that no scan left lists are removed.
	ClearScans(ctx context.Context, ouID string) (int, error)
	// DeleteScan deletes one finished scan like ClearScans does. A pending,
	// queued or running scan fails with utils.ErrShadowScanActive.
	DeleteScan(ctx context.Context, ouID string, id uuid.UUID) error
	Summary(ctx context.Context, ouID string) (repositories.ShadowSummary, *models.ShadowScan, error)

	ListFindings(ctx context.Context, ouID string, f repositories.ShadowFindingFilter) ([]repositories.ShadowFindingRow, int, error)
	GetFinding(ctx context.Context, ouID string, id uuid.UUID) (*ShadowFindingView, error)
	// Onboard links the agent to the externally-hosted agent registered for
	// it (projectName/agentName, which must exist in the org).
	Onboard(ctx context.Context, ouID string, id uuid.UUID, projectName, agentName string) (*ShadowFindingView, error)
	// DeleteFinding deletes an agent, on every connection that found it. The
	// scans that found it keep only its name and source; a later scan or
	// inventory file that lists it again adds it as a new agent.
	DeleteFinding(ctx context.Context, ouID string, id uuid.UUID) error
	// DeleteFindings deletes every agent of the org and returns how many.
	DeleteFindings(ctx context.Context, ouID string) (int, error)
}

// ShadowAgentLookup finds an agent, so onboarding links only to an agent
// that exists in the project named.
type ShadowAgentLookup interface {
	GetAgent(ctx context.Context, ouID string, projectName string, agentName string) (*models.AgentResponse, error)
}

type shadowAgentService struct {
	repo          repositories.ShadowAgentRepository
	connectors    ShadowConnectors
	agents        ShadowAgentLookup
	encryptionKey []byte
	logger        *slog.Logger
	now           func() time.Time
	runner        ShadowScanRunner
	commands      scanCommandCount
	tests         sourceTestCount
	// testSlots holds a slot for each source test running.
	testSlots chan struct{}
	// inventoryUploads and resultUploads limit the uploads of each
	// organization in an hour.
	inventoryUploads *shadowUploadCount
	resultUploads    *shadowUploadCount
	// scans limits the platform scans each organization starts in an hour.
	scans *shadowScanCount
	// prunes counts the deletes of old scans still running in the
	// background (see pruneScansLater).
	prunes sync.WaitGroup
}

// NewShadowAgentService creates a ShadowAgentService. It refuses source code
// scan commands as not set up and their results as turned off;
// NewShadowAgentServiceWithScanRunner creates one that can accept both.
func NewShadowAgentService(
	repo repositories.ShadowAgentRepository, connectors ShadowConnectors, agents ShadowAgentLookup,
	encryptionKey []byte, logger *slog.Logger,
) ShadowAgentService {
	return NewShadowAgentServiceWithScanRunner(repo, connectors, agents, encryptionKey, logger, ShadowScanRunner{})
}

// ---- connections ----

func (s *shadowAgentService) ListConnections(ctx context.Context, ouID string) ([]ShadowConnectionView, error) {
	list, err := s.repo.ListConnections(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list connections: %w", err)
	}
	out := make([]ShadowConnectionView, 0, len(list))
	for i := range list {
		out = append(out, viewOfConnection(&list[i]))
	}
	return out, nil
}

func (s *shadowAgentService) GetConnection(ctx context.Context, ouID string, id uuid.UUID) (*ShadowConnectionView, error) {
	c, err := s.loadConnection(ctx, ouID, id)
	if err != nil {
		return nil, err
	}
	v := viewOfConnection(c)
	return &v, nil
}

func (s *shadowAgentService) loadConnection(ctx context.Context, ouID string, id uuid.UUID) (*models.ShadowConnection, error) {
	c, err := s.repo.GetConnection(ctx, ouID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrShadowConnectionNotFound
		}
		return nil, fmt.Errorf("failed to get connection: %w", err)
	}
	return c, nil
}

func (s *shadowAgentService) CreateConnection(ctx context.Context, ouID string, in ShadowConnectionInput) (*ShadowConnectionView, error) {
	spec, err := validateConnectionBasics(in)
	if err != nil {
		return nil, err
	}
	endpoints, err := resolveEndpoints(spec, nil, in.Endpoints)
	if err != nil {
		return nil, err
	}
	if len(in.RemoveSecrets) > 0 {
		return nil, fmt.Errorf("%w: removeSecrets applies only when updating a connection", utils.ErrInvalidInput)
	}
	cfg := models.ShadowConnectionConfig{Endpoints: endpoints}
	var secret models.ShadowConnectionSecret
	if err := applyShadowSettings(spec, in.Settings, &cfg, &secret, true); err != nil {
		return nil, err
	}
	if err := validateSourceHostSettings(spec, &cfg); err != nil {
		return nil, err
	}
	pruneValueEndpoints(spec, &cfg)
	if err := checkEndpointSchemes(spec, cfg.Endpoints); err != nil {
		return nil, err
	}
	if err := checkCredentialChoice(spec, secret, cfg); err != nil {
		return nil, err
	}
	existing, err := s.repo.ListConnections(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list connections: %w", err)
	}
	if len(existing) >= maxShadowConnectionsPerOrg {
		return nil, fmt.Errorf("%w: an organization can have at most %d connections", utils.ErrInvalidInput, maxShadowConnectionsPerOrg)
	}
	encrypted, err := s.sealSecret(spec, secret)
	if err != nil {
		return nil, err
	}
	c := &models.ShadowConnection{
		ID:              uuid.New(),
		OUID:            ouID,
		Name:            strings.TrimSpace(in.Name),
		Provider:        in.Provider,
		Config:          cfg,
		SecretEncrypted: encrypted,
		SecretHints:     secretHints(secret),
		CreatedBy:       audit.BuildEvent(ctx, audit.ActionShadowConnectionCreate).ActorID,
	}
	// A source host or an uploaded inventory stores no secret, so creating
	// one changes none.
	attempt, err := audit.Begin(ctx, audit.ActionShadowConnectionCreate,
		connectionAuditOpts(ouID, c, spec.HoldsCredential())...)
	if err != nil {
		return nil, err
	}
	if err := s.repo.CreateConnection(ctx, c); err != nil {
		if !errors.Is(err, utils.ErrShadowConnectionNameTaken) {
			err = fmt.Errorf("failed to create connection: %w", err)
		}
		attempt.Complete(ctx, err)
		return nil, err
	}
	attempt.Complete(ctx, nil)
	v := viewOfConnection(c)
	return &v, nil
}

func (s *shadowAgentService) UpdateConnection(
	ctx context.Context, ouID string, id uuid.UUID, in ShadowConnectionInput,
) (*ShadowConnectionView, error) {
	// The update applies to the connection as the repository reads it in
	// its transaction, so it never writes back a credential or endpoint that
	// another update has changed since.
	var attempt *audit.Attempt
	var refused error
	c, err := s.repo.UpdateConnection(ctx, ouID, id, func(c *models.ShadowConnection) (bool, error) {
		var credentialChanged bool
		credentialChanged, attempt, refused = s.applyConnectionChange(ctx, ouID, c, in)
		return credentialChanged, refused
	})
	switch {
	case err == nil:
	case refused != nil:
		// Refused before the change was recorded.
		return nil, refused
	case errors.Is(err, gorm.ErrRecordNotFound):
		err = utils.ErrShadowConnectionNotFound
	case errors.Is(err, utils.ErrShadowConnectionNameTaken),
		errors.Is(err, utils.ErrShadowConnectionCredentialScanActive):
	default:
		err = fmt.Errorf("failed to update connection: %w", err)
	}
	attempt.Complete(ctx, err)
	if err != nil {
		return nil, err
	}
	v := viewOfConnection(c)
	return &v, nil
}

// applyConnectionChange applies in to c, the connection as stored, and
// begins its audit record. It reports whether the update changes the
// credential or an endpoint.
func (s *shadowAgentService) applyConnectionChange(
	ctx context.Context, ouID string, c *models.ShadowConnection, in ShadowConnectionInput,
) (bool, *audit.Attempt, error) {
	if in.Provider == "" {
		in.Provider = c.Provider
	}
	if in.Provider != c.Provider {
		return false, nil, fmt.Errorf("%w: the platform of a connection cannot be changed", utils.ErrInvalidInput)
	}
	spec, err := validateConnectionBasics(in)
	if err != nil {
		return false, nil, err
	}
	endpoints, err := resolveEndpoints(spec, c.Config.Endpoints, in.Endpoints)
	if err != nil {
		return false, nil, err
	}
	stored, err := s.decryptSecret(c.SecretEncrypted)
	if err != nil {
		return false, nil, err
	}
	before, err := json.Marshal(stored)
	if err != nil {
		return false, nil, fmt.Errorf("encoding the stored secret: %w", err)
	}
	// The stored credential is sent to the endpoints, so it is kept only while
	// every endpoint stays on its origin: after a host change the credential
	// must be entered again, as when the platform was added. Otherwise one
	// admin could point another admin's connection at their own server and
	// receive its key.
	endpointsChanged := spec.HoldsCredential() && sa.EndpointOriginsChanged(spec, c.Config.Endpoints, endpoints)
	start := stored
	if endpointsChanged {
		start = models.ShadowConnectionSecret{}
	}
	cfg, secret, err := applyConnectionUpdate(spec, in, endpoints, start, endpointsChanged)
	if err != nil {
		if endpointsChanged {
			// Name the cause when only the discarded credential is missing.
			if _, _, kept := applyConnectionUpdate(spec, in, endpoints, stored, false); kept == nil {
				return false, nil, fmt.Errorf("%w: the endpoint host changed, so enter the credential again",
					utils.ErrInvalidInput)
			}
		}
		return false, nil, err
	}
	after, err := json.Marshal(secret)
	if err != nil {
		return false, nil, fmt.Errorf("encoding the secret: %w", err)
	}
	encrypted, err := s.sealSecret(spec, secret)
	if err != nil {
		return false, nil, err
	}
	secretChanged := string(before) != string(after)
	// A queued or running scan may hold the stored credential and endpoints,
	// so the repository refuses to change them under it.
	credentialChanged := secretChanged || shadowCredentialConfigChanged(c.Config, cfg)
	c.Name = strings.TrimSpace(in.Name)
	c.Config = cfg
	c.SecretEncrypted = encrypted
	c.SecretHints = secretHints(secret)
	attempt, err := audit.Begin(ctx, audit.ActionShadowConnectionUpdate,
		append(connectionAuditOpts(ouID, c, secretChanged),
			audit.Detail("endpointsChanged", endpointsChanged))...)
	if err != nil {
		return false, nil, err
	}
	return credentialChanged, attempt, nil
}

// shadowCredentialConfigChanged reports whether an update changes any
// endpoint (any change of a URL, not only of its origin) or a setting that
// names the identity the secret belongs to: the Entra tenant and app, the AWS
// access key ID and role.
func shadowCredentialConfigChanged(before, after models.ShadowConnectionConfig) bool {
	return !maps.Equal(before.Endpoints, after.Endpoints) ||
		before.TenantID != after.TenantID || before.ClientID != after.ClientID ||
		before.AccessKeyID != after.AccessKeyID || before.RoleARN != after.RoleARN
}

// applyConnectionUpdate applies an update's settings over a connection's
// secret: removals, field values (with create semantics, every required
// credential must be given), then the checks a stored connection must pass,
// the endpoint schemes among them once unused per-region URLs are pruned.
func applyConnectionUpdate(
	spec sa.ProviderSpec, in ShadowConnectionInput, endpoints map[string]string,
	secret models.ShadowConnectionSecret, create bool,
) (models.ShadowConnectionConfig, models.ShadowConnectionSecret, error) {
	cfg := models.ShadowConnectionConfig{Endpoints: maps.Clone(endpoints)}
	if err := removeShadowSecrets(spec, in.RemoveSecrets, in.Settings, &secret); err != nil {
		return cfg, secret, err
	}
	if err := applyShadowSettings(spec, in.Settings, &cfg, &secret, create); err != nil {
		return cfg, secret, err
	}
	pruneShadowSecret(spec, &secret)
	if err := validateSourceHostSettings(spec, &cfg); err != nil {
		return cfg, secret, err
	}
	pruneValueEndpoints(spec, &cfg)
	if err := checkEndpointSchemes(spec, cfg.Endpoints); err != nil {
		return cfg, secret, err
	}
	if err := checkCredentialChoice(spec, secret, cfg); err != nil {
		return cfg, secret, err
	}
	return cfg, secret, nil
}

// checkEndpointSchemes refuses http:// endpoints on a platform that holds a
// credential, since the credential would travel in cleartext, unless the
// install allows private endpoints (SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS),
// such as a plain-http gateway on its own network. A source host or an
// uploaded inventory holds no credential, so it is not checked.
func checkEndpointSchemes(spec sa.ProviderSpec, endpoints map[string]string) error {
	if !spec.HoldsCredential() || shadowPrivateEndpointsAllowed() {
		return nil
	}
	keys := make([]string, 0, len(endpoints))
	for k := range endpoints {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !sa.IsPlainHTTP(endpoints[k]) {
			continue
		}
		label := k
		base, value, perValue := sa.SplitValueKey(k)
		if !perValue {
			base = k
		}
		for _, e := range spec.Endpoints {
			if e.Key == base {
				label = e.Label
				if perValue {
					label += " (" + value + ")"
				}
			}
		}
		return fmt.Errorf("%w: %s: the URL must start with https://, since the credential is sent to it",
			utils.ErrInvalidInput, label)
	}
	return nil
}

func shadowPrivateEndpointsAllowed() bool {
	cfg := config.GetConfig()
	return cfg != nil && cfg.ShadowAgentsAllowPrivateEndpoints
}

func (s *shadowAgentService) DeleteConnection(ctx context.Context, ouID string, id uuid.UUID) error {
	c, err := s.loadConnection(ctx, ouID, id)
	if err != nil {
		return err
	}
	attempt, err := audit.Begin(ctx, audit.ActionShadowConnectionDelete, connectionAuditOpts(ouID, c, true)...)
	if err != nil {
		return err
	}
	deleted, err := s.repo.DeleteConnection(ctx, ouID, id)
	switch {
	case errors.Is(err, utils.ErrShadowConnectionScanActive):
	case err != nil:
		err = fmt.Errorf("failed to delete connection: %w", err)
	case !deleted:
		err = utils.ErrShadowConnectionNotFound
	}
	attempt.Complete(ctx, err)
	return err
}

func (s *shadowAgentService) TestConnection(ctx context.Context, ouID string, id uuid.UUID) (*models.ShadowConnectionTestInfo, error) {
	c, err := s.loadConnection(ctx, ouID, id)
	if err != nil {
		return nil, err
	}
	if spec, ok := sa.Provider(c.Provider); ok {
		if err := noCredentialToTest(spec); err != nil {
			return nil, err
		}
	}
	conn, err := s.runtimeConnection(c)
	if err != nil {
		return nil, err
	}
	connector, err := s.testConnector(conn.Provider)
	if err != nil {
		return nil, err
	}
	release, err := s.takeSourceTestSlot()
	if err != nil {
		return nil, err
	}
	defer release()
	// Limit how often tests are run, before the platform is called.
	if err := s.tests.take(ouID, c.ID, s.now()); err != nil {
		return nil, err
	}
	result := runConnectionTest(ctx, connector, conn)
	if err := s.repo.SaveConnectionTest(ctx, ouID, id, s.now().UTC(), result); err != nil {
		return nil, fmt.Errorf("failed to save the test result: %w", err)
	}
	return &result, nil
}

// noCredentialToTest refuses a test of a source code repository host or an
// uploaded inventory: neither holds a credential.
func noCredentialToTest(spec sa.ProviderSpec) error {
	if spec.CloudScanned() {
		return nil
	}
	instead := "the scan command checks the token when it runs"
	if spec.FileUpload {
		instead = "its agents come from the inventory files you upload"
	}
	return fmt.Errorf("%w: %s connections have no credential to test; %s",
		utils.ErrInvalidInput, spec.DisplayName, instead)
}

// takeSourceTestSlot takes a source test slot without waiting, before the
// test is counted. It fails with utils.ErrShadowSourceTestBusy when every
// slot is taken. The caller defers the release it returns.
func (s *shadowAgentService) takeSourceTestSlot() (func(), error) {
	select {
	case s.testSlots <- struct{}{}:
		return func() { <-s.testSlots }, nil
	default:
		return nil, utils.ErrShadowSourceTestBusy
	}
}

// testConnector is the platform connector that tests a provider's connections.
func (s *shadowAgentService) testConnector(provider string) (sa.Connector, error) {
	connector, ok := s.connectors[provider]
	if !ok {
		return nil, fmt.Errorf("no connector for provider %q", provider)
	}
	return connector, nil
}

// runConnectionTest runs a connector's test of a connection, with the test
// timeout, and scrubs what the checks say.
func runConnectionTest(ctx context.Context, connector sa.Connector, conn sa.Connection) models.ShadowConnectionTestInfo {
	tctx, cancel := context.WithTimeout(ctx, shadowConnectionTestTimeout)
	defer cancel()
	result := connector.Test(tctx, conn)
	for i := range result.Checks {
		result.Checks[i].Message = sa.ScrubText(result.Checks[i].Message)
	}
	return result
}

func (s *shadowAgentService) TestConnectionDraft(
	ctx context.Context, ouID string, id *uuid.UUID, in ShadowConnectionInput,
) (*models.ShadowConnectionTestInfo, error) {
	var stored *models.ShadowConnection
	if id != nil {
		c, err := s.loadConnection(ctx, ouID, *id)
		if err != nil {
			return nil, err
		}
		if in.Provider == "" {
			in.Provider = c.Provider
		}
		if in.Provider != c.Provider {
			return nil, fmt.Errorf("%w: the platform of a connection cannot be changed", utils.ErrInvalidInput)
		}
		stored = c
		// The audit record names the saved connection the test used.
		audit.Annotate(ctx, audit.ResourceShadowConnection, c.ID.String(), c.Name)
	}
	spec, ok := sa.Provider(in.Provider)
	if !ok {
		return nil, fmt.Errorf("%w: unknown platform %q", utils.ErrInvalidInput, in.Provider)
	}
	if err := noCredentialToTest(spec); err != nil {
		return nil, err
	}
	// The name is optional here, but held to the same limit as saving it.
	name := strings.TrimSpace(in.Name)
	if len([]rune(name)) > maxShadowNameLength {
		return nil, fmt.Errorf("%w: name must be at most %d characters", utils.ErrInvalidInput, maxShadowNameLength)
	}
	conn := sa.Connection{OUID: ouID, Name: name, Provider: spec.Provider}
	if stored == nil {
		// As creating it would: every required credential must be given.
		if len(in.RemoveSecrets) > 0 {
			return nil, fmt.Errorf("%w: removeSecrets applies only when testing a saved connection", utils.ErrInvalidInput)
		}
		endpoints, err := resolveEndpoints(spec, nil, in.Endpoints)
		if err != nil {
			return nil, err
		}
		cfg, secret, err := applyConnectionUpdate(spec, in, endpoints, models.ShadowConnectionSecret{}, true)
		if err != nil {
			return nil, err
		}
		conn.Config, conn.Secret = cfg, secret
	} else {
		// As updating it would, so the stored credential is never sent to an
		// endpoint on another host: after a host change it must be entered again.
		endpoints, err := resolveEndpoints(spec, stored.Config.Endpoints, in.Endpoints)
		if err != nil {
			return nil, err
		}
		storedSecret, err := s.decryptSecret(stored.SecretEncrypted)
		if err != nil {
			return nil, err
		}
		endpointsChanged := sa.EndpointOriginsChanged(spec, stored.Config.Endpoints, endpoints)
		start := storedSecret
		if endpointsChanged {
			start = models.ShadowConnectionSecret{}
		}
		cfg, secret, err := applyConnectionUpdate(spec, in, endpoints, start, endpointsChanged)
		if err != nil {
			if endpointsChanged {
				if _, _, kept := applyConnectionUpdate(spec, in, endpoints, storedSecret, false); kept == nil {
					return nil, fmt.Errorf("%w: the endpoint host changed, so enter the credential again", utils.ErrInvalidInput)
				}
			}
			return nil, err
		}
		conn.ID = stored.ID
		if conn.Name == "" {
			conn.Name = stored.Name
		}
		conn.Config, conn.Secret = cfg, secret
	}
	connector, err := s.testConnector(conn.Provider)
	if err != nil {
		return nil, err
	}
	release, err := s.takeSourceTestSlot()
	if err != nil {
		return nil, err
	}
	defer release()
	// The same limit as testing a saved connection, before the platform is
	// called: a saved connection's test counts for it and the organization, a
	// new connection's for the organization only.
	if stored != nil {
		err = s.tests.take(ouID, stored.ID, s.now())
	} else {
		err = s.tests.takeOrg(ouID, s.now())
	}
	if err != nil {
		return nil, err
	}
	result := runConnectionTest(ctx, connector, conn)
	return &result, nil
}

// runtimeConnection decrypts a connection for a connector.
func (s *shadowAgentService) runtimeConnection(c *models.ShadowConnection) (sa.Connection, error) {
	return shadowRuntimeConnection(c, s.encryptionKey)
}

// shadowRuntimeConnection decrypts a connection's secret, for a connector.
func shadowRuntimeConnection(c *models.ShadowConnection, key []byte) (sa.Connection, error) {
	secret, err := decryptShadowSecret(c.SecretEncrypted, key)
	if err != nil {
		return sa.Connection{}, err
	}
	return sa.Connection{ID: c.ID, OUID: c.OUID, Name: c.Name, Provider: c.Provider, Config: c.Config, Secret: secret}, nil
}

func (s *shadowAgentService) encryptSecret(secret models.ShadowConnectionSecret) ([]byte, error) {
	plain, err := json.Marshal(secret)
	if err != nil {
		return nil, fmt.Errorf("encoding the secret: %w", err)
	}
	out, err := utils.EncryptBytes(plain, s.encryptionKey)
	if err != nil {
		return nil, fmt.Errorf("encrypting the secret: %w", err)
	}
	return out, nil
}

// sealSecret encrypts a connection's secret for storage. A source host
// (GitHub) stores none: its form has no secret field, and the source code
// scan asks for the Git token on the customer's machine. Nor does Bring your
// own inventory, whose agents come from uploaded files.
func (s *shadowAgentService) sealSecret(spec sa.ProviderSpec, secret models.ShadowConnectionSecret) ([]byte, error) {
	if !spec.HoldsCredential() {
		return nil, nil
	}
	return s.encryptSecret(secret)
}

func (s *shadowAgentService) decryptSecret(encrypted []byte) (models.ShadowConnectionSecret, error) {
	return decryptShadowSecret(encrypted, s.encryptionKey)
}

func decryptShadowSecret(encrypted, key []byte) (models.ShadowConnectionSecret, error) {
	var secret models.ShadowConnectionSecret
	if len(encrypted) == 0 {
		// A source host or an uploaded inventory stores no secret.
		return secret, nil
	}
	plain, err := utils.DecryptBytes(encrypted, key)
	if err != nil {
		return secret, fmt.Errorf("decrypting the stored credential: %w", err)
	}
	if err := json.Unmarshal(plain, &secret); err != nil {
		return secret, fmt.Errorf("decoding the stored credential: %w", err)
	}
	return secret, nil
}

func validateConnectionBasics(in ShadowConnectionInput) (sa.ProviderSpec, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return sa.ProviderSpec{}, fmt.Errorf("%w: name is required", utils.ErrInvalidInput)
	}
	if len([]rune(name)) > maxShadowNameLength {
		return sa.ProviderSpec{}, fmt.Errorf("%w: name must be at most %d characters", utils.ErrInvalidInput, maxShadowNameLength)
	}
	spec, ok := sa.Provider(in.Provider)
	if !ok {
		return sa.ProviderSpec{}, fmt.Errorf("%w: unknown platform %q", utils.ErrInvalidInput, in.Provider)
	}
	return spec, nil
}

// withoutGitHubAPI drops a GitHub connection's API URL when it is blank (as if
// not given) or github.com's, which clients sent back as the default before
// self-hosted servers were removed, and refuses any other: only github.com is
// scanned.
func withoutGitHubAPI(spec sa.ProviderSpec, given map[string]string) (map[string]string, error) {
	v, ok := given[sa.EPGitHubAPI]
	if spec.Provider != models.ShadowProviderGitHub || !ok {
		return given, nil
	}
	if strings.TrimSpace(v) != "" && !sa.IsGitHubComAPI(v) {
		return nil, fmt.Errorf("%w: self-hosted GitHub servers (GitHub Enterprise Server and GHE.com) are no longer supported; "+
			"only organizations on github.com can be scanned", utils.ErrInvalidInput)
	}
	out := make(map[string]string, len(given)-1)
	for k, e := range given {
		if k != sa.EPGitHubAPI {
			out[k] = e
		}
	}
	return out, nil
}

// resolveEndpoints merges the given endpoints over the current ones (or the
// official defaults) and validates every one.
func resolveEndpoints(spec sa.ProviderSpec, current, given map[string]string) (map[string]string, error) {
	given, err := withoutGitHubAPI(spec, given)
	if err != nil {
		return nil, err
	}
	known := map[string]sa.EndpointSpec{}
	for _, e := range spec.Endpoints {
		known[e.Key] = e
	}
	for k := range given {
		if base, value, ok := sa.SplitValueKey(k); ok {
			e, found := known[base]
			if !found || !e.PerValue() {
				return nil, fmt.Errorf("%w: unknown endpoint %q for %s", utils.ErrInvalidInput, k, spec.DisplayName)
			}
			if !sa.ValidPlaceValue(value) {
				return nil, fmt.Errorf("%w: %s: %q is not a valid %s", utils.ErrInvalidInput, e.Label, value, e.Placeholders[0])
			}
			continue
		}
		if _, ok := known[k]; !ok {
			return nil, fmt.Errorf("%w: unknown endpoint %q for %s", utils.ErrInvalidInput, k, spec.DisplayName)
		}
	}
	out := make(map[string]string, len(spec.Endpoints))
	for _, e := range spec.Endpoints {
		v := e.Default
		if cur, ok := current[e.Key]; ok && strings.TrimSpace(cur) != "" {
			v = cur
		}
		if g, ok := given[e.Key]; ok && strings.TrimSpace(g) != "" {
			v = strings.TrimSpace(g)
		}
		if err := sa.ValidateEndpoint(e, v); err != nil {
			return nil, fmt.Errorf("%w: %s", utils.ErrInvalidInput, err.Error())
		}
		out[e.Key] = strings.TrimRight(v, "/")
	}
	// One region's URL: kept from the stored connection unless given again;
	// a concrete URL, so no placeholder is allowed.
	regional := map[string]string{}
	for k, v := range current {
		if _, _, ok := sa.SplitValueKey(k); ok {
			regional[k] = v
		}
	}
	for k, v := range given {
		if _, _, ok := sa.SplitValueKey(k); ok {
			regional[k] = strings.TrimSpace(v)
		}
	}
	for k, v := range regional {
		base, value, _ := sa.SplitValueKey(k)
		e, found := known[base]
		if !found || v == "" {
			continue
		}
		concrete := e
		concrete.Placeholders = nil
		concrete.Label = e.Label + " (" + value + ")"
		if err := sa.ValidateEndpoint(concrete, v); err != nil {
			return nil, fmt.Errorf("%w: %s", utils.ErrInvalidInput, err.Error())
		}
		out[k] = strings.TrimRight(v, "/")
	}
	return out, nil
}

// pruneValueEndpoints drops the per-value URLs of values the connection no
// longer uses, and those equal to the template filled in (the official URL
// needs no override).
func pruneValueEndpoints(spec sa.ProviderSpec, cfg *models.ShadowConnectionConfig) {
	lists := shadowSettingsOf(spec.Provider, *cfg)
	for k, v := range cfg.Endpoints {
		base, value, ok := sa.SplitValueKey(k)
		if !ok {
			continue
		}
		var e *sa.EndpointSpec
		for i := range spec.Endpoints {
			if spec.Endpoints[i].Key == base {
				e = &spec.Endpoints[i]
			}
		}
		used := false
		if e != nil && e.PerValue() {
			candidates := e.FillValues
			if e.FillFrom != "" {
				candidates, _ = lists[e.FillFrom].([]string)
			}
			for _, c := range candidates {
				if strings.TrimSpace(c) == value && !slices.Contains(e.FillExclude, value) {
					used = true
				}
			}
		}
		filled := ""
		if e != nil {
			filled, _ = sa.Expand(cfg.Endpoints[base], map[string]string{e.Placeholders[0]: value})
		}
		if !used || filled == strings.TrimRight(v, "/") {
			delete(cfg.Endpoints, k)
		}
	}
}

// endpointWarnings lists endpoints whose host is not an official host of
// the provider. They are allowed; the UI warns.
func endpointWarnings(provider string, endpoints map[string]string) []string {
	spec, ok := sa.Provider(provider)
	if !ok {
		return []string{}
	}
	out := []string{}
	for _, e := range spec.Endpoints {
		if v, ok := endpoints[e.Key]; ok && !sa.IsOfficialHost(e, v) {
			out = append(out, fmt.Sprintf("%s (%s) is not an official %s host", e.Label, sa.Origin(strings.NewReplacer("{", "", "}", "").Replace(v)), spec.DisplayName))
		}
	}
	keys := make([]string, 0, len(endpoints))
	for k := range endpoints {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		base, value, ok := sa.SplitValueKey(k)
		if !ok {
			continue
		}
		for _, e := range spec.Endpoints {
			if e.Key == base && !sa.IsOfficialHost(e, endpoints[k]) {
				out = append(out, fmt.Sprintf("%s for %s (%s) is not an official %s host", e.Label, value, sa.Origin(endpoints[k]), spec.DisplayName))
			}
		}
	}
	return out
}

func connectionAuditOpts(ouID string, c *models.ShadowConnection, secretChanged bool) []audit.Option {
	opts := []audit.Option{
		audit.Org(ouID),
		audit.Detail("provider", c.Provider),
		audit.Detail("secretChanged", secretChanged),
	}
	if spec, ok := sa.Provider(c.Provider); ok && len(spec.Endpoints) > 0 {
		// Scheme and host only.
		ep := strings.NewReplacer("{", "", "}", "").Replace(c.Config.Endpoints[spec.Endpoints[0].Key])
		opts = append(opts, audit.Detail("endpoint", sa.Origin(ep)))
	} else if c.Provider == models.ShadowProviderGitHub {
		// github.com only: recorded as when its API URL was a stored endpoint.
		opts = append(opts, audit.Detail("endpoint", sa.GitHubAPIURL))
	}
	if c.ID != uuid.Nil {
		opts = append(opts, audit.ResourceNamed(audit.ResourceShadowConnection, c.ID.String(), c.Name))
	}
	return opts
}

func viewOfConnection(c *models.ShadowConnection) ShadowConnectionView {
	if c.SecretHints == nil {
		c.SecretHints = map[string]string{}
	}
	return ShadowConnectionView{
		Connection:       *c,
		Settings:         shadowSettingsOf(c.Provider, c.Config),
		EndpointWarnings: endpointWarnings(c.Provider, c.Config.Endpoints),
	}
}

// secretHints returns a redacted hint per stored secret field.
func secretHints(secret models.ShadowConnectionSecret) map[string]string {
	out := map[string]string{}
	add := func(k, v string) {
		if h := sa.SecretHint(v); h != "" {
			out[k] = h
		}
	}
	add("clientSecret", secret.ClientSecret)
	add("secretAccessKey", secret.SecretAccessKey)
	add("sessionToken", secret.SessionToken)
	if strings.TrimSpace(secret.ServiceAccountJSON) != "" {
		out["serviceAccountJson"] = serviceAccountHint(secret.ServiceAccountJSON)
	}
	for id, v := range secret.ScopedKeys {
		add("scopedKeys."+id, v)
	}
	return out
}

// serviceAccountHint names the service account a key file is for, without
// any of its key material.
func serviceAccountHint(raw string) string {
	var f struct {
		ClientEmail  string `json:"client_email"`
		PrivateKeyID string `json:"private_key_id"`
	}
	if json.Unmarshal([]byte(raw), &f) != nil || f.ClientEmail == "" {
		return "••••"
	}
	id := f.PrivateKeyID
	if len(id) > 8 {
		id = id[:8] + "…"
	}
	return sa.Truncate(f.ClientEmail, 128) + " (key " + id + ")"
}

// ---- settings ----

// removeShadowSecrets clears the stored value of each named optional secret
// field. A required secret cannot be removed, and a field cannot be removed
// and given a new value in the same request.
func removeShadowSecrets(
	spec sa.ProviderSpec, keys []string, settings map[string]any, secret *models.ShadowConnectionSecret,
) error {
	for _, k := range keys {
		f, ok := spec.Field(k)
		if !ok || f.Kind != sa.FieldSecret {
			return fmt.Errorf("%w: %q is not a secret field of %s", utils.ErrInvalidInput, k, spec.DisplayName)
		}
		if f.Required {
			return fmt.Errorf("%w: %s is required and cannot be removed", utils.ErrInvalidInput, f.Label)
		}
		if v, given := settings[k].(string); given && strings.TrimSpace(v) != "" {
			return fmt.Errorf("%w: %s cannot be removed and set in the same request", utils.ErrInvalidInput, f.Label)
		}
		setShadowSecret(secret, k, "")
	}
	return nil
}

// checkCredentialChoice enforces a provider's "one of these" rule on the
// connection as it will be stored: a credential, or a ticked service.
func checkCredentialChoice(spec sa.ProviderSpec, secret models.ShadowConnectionSecret, cfg models.ShadowConnectionConfig) error {
	choice, ok := sa.CredentialChoiceOf(spec.Provider)
	if !ok {
		return nil
	}
	for _, k := range choice.Fields {
		if sa.IsServiceOption(k) {
			if sa.ServiceEnabled(cfg, k) {
				return nil
			}
			continue
		}
		if shadowSecretHas(secret, k) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", utils.ErrInvalidInput, choice.Message)
}

// googleProjectRE is a Google Cloud project ID (also domain-scoped, such as
// example.com:my-project) or a project number. A 21-digit service account
// ID or a project name with capitals is refused.
var googleProjectRE = regexp.MustCompile(`^(([a-z0-9.-]+\.[a-z]+:)?[a-z][a-z0-9-]{4,28}[a-z0-9]|[1-9][0-9]{5,15})$`)

// shadowSecretFields are the secret's members, by form field key.
var shadowSecretFields = []string{
	sa.FieldScopedKeys, "clientSecret", "secretAccessKey", "sessionToken", "serviceAccountJson",
}

// pruneShadowSecret clears every secret member the provider's form has no
// field for, so a credential an earlier version of the form collected (e.g.
// the AWS key of the removed Anthropic cloud variants) is not kept.
func pruneShadowSecret(spec sa.ProviderSpec, secret *models.ShadowConnectionSecret) {
	for _, k := range shadowSecretFields {
		if _, ok := spec.Field(k); ok {
			continue
		}
		if k == sa.FieldScopedKeys {
			secret.ScopedKeys = nil
			continue
		}
		setShadowSecret(secret, k, "")
	}
}

// shadowSecretHas reports whether a secret field holds a credential; a key
// map holds one when at least one of its keys is set.
func shadowSecretHas(secret models.ShadowConnectionSecret, key string) bool {
	switch key {
	case sa.FieldScopedKeys:
		for _, v := range secret.ScopedKeys {
			if strings.TrimSpace(v) != "" {
				return true
			}
		}
		return false
	case "clientSecret":
		return strings.TrimSpace(secret.ClientSecret) != ""
	case "secretAccessKey":
		return strings.TrimSpace(secret.SecretAccessKey) != ""
	case "sessionToken":
		return strings.TrimSpace(secret.SessionToken) != ""
	case "serviceAccountJson":
		return strings.TrimSpace(secret.ServiceAccountJSON) != ""
	}
	return false
}

// applyShadowSettings maps a connection form's field values onto the
// connection's config and secret. Secret fields left empty keep the current
// secret unless create is true, in which case required ones are missing.
func applyShadowSettings(
	spec sa.ProviderSpec, settings map[string]any, cfg *models.ShadowConnectionConfig,
	secret *models.ShadowConnectionSecret, create bool,
) error {
	fields := map[string]sa.FieldSpec{}
	for _, f := range spec.Fields {
		fields[f.Key] = f
	}
	for k := range settings {
		if _, ok := fields[k]; !ok {
			return fmt.Errorf("%w: unknown setting %q for %s", utils.ErrInvalidInput, k, spec.DisplayName)
		}
	}
	// Checkboxes first: they decide which other fields apply.
	options := map[string]bool{}
	// switches are checkboxes that choose between two sets of fields (one
	// shown when ticked, the other with "!key" when not).
	switches := map[string]bool{}
	for _, f := range spec.Fields {
		if strings.HasPrefix(f.Option, "!") {
			switches[sa.OptionKey(f.Option)] = true
		}
	}
	for _, f := range spec.Fields {
		if f.Kind != sa.FieldCheckbox {
			continue
		}
		v := f.DefaultBool
		if raw, ok := settings[f.Key]; ok {
			b, ok := raw.(bool)
			if !ok {
				return fmt.Errorf("%w: %s must be true or false", utils.ErrInvalidInput, f.Label)
			}
			v = b
		}
		options[f.Key] = v
		setShadowBool(cfg, f.Key, v)
	}
	for _, f := range spec.Fields {
		if f.Kind == sa.FieldCheckbox {
			continue
		}
		active := sa.OptionActive(f.Option, options)
		// unused: the other side of an either/or switch, not kept.
		unused := !active && switches[sa.OptionKey(f.Option)]
		raw, given := settings[f.Key]
		switch f.Kind {
		case sa.FieldText:
			v, err := settingString(f, raw, given)
			if err != nil {
				return err
			}
			if unused {
				v = ""
			}
			if active && f.Required && v == "" {
				return fmt.Errorf("%w: %s is required", utils.ErrInvalidInput, f.Label)
			}
			setShadowText(cfg, f.Key, v)
		case sa.FieldList:
			v, err := settingList(f, raw, given)
			if err != nil {
				return err
			}
			if active && f.Required && len(v) == 0 {
				return fmt.Errorf("%w: %s needs at least one value", utils.ErrInvalidInput, f.Label)
			}
			if spec.Provider == models.ShadowProviderGoogle && f.Key == "projectIds" {
				for _, p := range v {
					if !googleProjectRE.MatchString(p) {
						return fmt.Errorf("%w: %q is not a Google Cloud project ID: use the project ID (lowercase letters, digits "+
							"and hyphens, 6 to 30 characters, starting with a letter) or the project number, as the Google Cloud "+
							"console's project picker shows them", utils.ErrInvalidInput, sa.Truncate(p, 64))
					}
				}
			}
			setShadowList(cfg, f.Key, v)
		case sa.FieldSecret, sa.FieldTextarea:
			v, err := settingString(f, raw, given)
			if err != nil {
				return err
			}
			switch {
			case unused:
				// The other side of an either/or credential: the connection
				// no longer uses this secret, so it is not kept.
				setShadowSecret(secret, f.Key, "")
			case v != "":
				if f.Key == "serviceAccountJson" && !json.Valid([]byte(v)) {
					return fmt.Errorf("%w: %s must be the JSON key file", utils.ErrInvalidInput, f.Label)
				}
				setShadowSecret(secret, f.Key, v)
			case active && f.Required && (create || !shadowSecretHas(*secret, f.Key)):
				// On update an empty value keeps the stored secret, unless
				// none is stored.
				return fmt.Errorf("%w: %s is required", utils.ErrInvalidInput, f.Label)
			}
		case sa.FieldKeyMap:
			if !given || raw == nil {
				if secret.ScopedKeys != nil {
					cfg.ScopedKeyIDs = sortedKeys(secret.ScopedKeys)
				}
				continue
			}
			m, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: %s must map IDs to keys", utils.ErrInvalidInput, f.Label)
			}
			next := map[string]string{}
			for id, rv := range m {
				id = strings.TrimSpace(id)
				if id == "" {
					return fmt.Errorf("%w: %s has an empty ID", utils.ErrInvalidInput, f.Label)
				}
				val, ok := rv.(string)
				if !ok {
					return fmt.Errorf("%w: %s values must be strings", utils.ErrInvalidInput, f.Label)
				}
				val = strings.TrimSpace(val)
				if val == "" {
					// Keep the stored key for this ID.
					if old, ok := secret.ScopedKeys[id]; ok {
						val = old
					} else {
						return fmt.Errorf("%w: %s: a key is required for %s", utils.ErrInvalidInput, f.Label, id)
					}
				}
				next[id] = val
			}
			secret.ScopedKeys = next
			cfg.ScopedKeyIDs = sortedKeys(next)
			if active && f.Required && len(next) == 0 {
				return fmt.Errorf("%w: %s needs at least one ID and key", utils.ErrInvalidInput, f.Label)
			}
		}
	}
	for _, f := range spec.Fields {
		if f.Kind == sa.FieldKeyMap && f.Required && sa.OptionActive(f.Option, options) && !shadowSecretHas(*secret, f.Key) {
			return fmt.Errorf("%w: %s needs at least one ID and key", utils.ErrInvalidInput, f.Label)
		}
	}
	return nil
}

// GitHub names: an account login is alphanumeric with single hyphens, at
// most 39 characters; a repository name uses letters, digits, ".", "-" and
// "_", at most 100 characters.
var (
	githubOwnerPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9]|-[A-Za-z0-9]){0,38}$`)
	githubRepoPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// validateSourceHostSettings checks the names a connection puts in API
// paths and hosts: Bedrock region codes and GitHub names.
// A GitHub repository may be given as owner/name for the connection's
// owner; it is stored as the name.
func validateSourceHostSettings(spec sa.ProviderSpec, cfg *models.ShadowConnectionConfig) error {
	switch spec.Provider {
	case models.ShadowProviderBedrock:
		for _, r := range cfg.Regions {
			if !sa.ValidRegion(r) {
				return fmt.Errorf("%w: %q is not an AWS region code, such as us-east-1", utils.ErrInvalidInput, r)
			}
		}
	case models.ShadowProviderGitHub:
		if !githubOwnerPattern.MatchString(cfg.Organization) {
			return fmt.Errorf("%w: Organization or user account must be a GitHub account name, such as my-org", utils.ErrInvalidInput)
		}
		for i, r := range cfg.Repositories {
			name := r
			if owner, n, ok := strings.Cut(r, "/"); ok {
				if !strings.EqualFold(owner, cfg.Organization) {
					return fmt.Errorf("%w: repository %q is not in %s", utils.ErrInvalidInput, r, cfg.Organization)
				}
				name = n
			}
			if !githubRepoPattern.MatchString(name) {
				return fmt.Errorf("%w: %q is not a GitHub repository name", utils.ErrInvalidInput, r)
			}
			cfg.Repositories[i] = name
		}
	}
	return nil
}

func settingString(f sa.FieldSpec, raw any, given bool) (string, error) {
	if !given || raw == nil {
		return "", nil
	}
	v, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%w: %s must be text", utils.ErrInvalidInput, f.Label)
	}
	return strings.TrimSpace(v), nil
}

func settingList(f sa.FieldSpec, raw any, given bool) ([]string, error) {
	if !given || raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: %s must be a list", utils.ErrInvalidInput, f.Label)
	}
	out := []string{}
	seen := map[string]bool{}
	for _, it := range items {
		s, ok := it.(string)
		if !ok {
			return nil, fmt.Errorf("%w: %s must be a list of text values", utils.ErrInvalidInput, f.Label)
		}
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

func setShadowBool(cfg *models.ShadowConnectionConfig, key string, v bool) {
	switch key {
	case sa.OptAllSubscriptions:
		cfg.AllSubscriptions = v
	case sa.OptClassicAgents:
		cfg.IncludeClassicAgents = v
	case sa.OptGlobalMulti:
		cfg.IncludeGlobalAndMultiRegion = v
	case sa.OptGoogleAllLocations:
		cfg.AllLocations = v
	case sa.OptAllRepositories:
		cfg.AllRepositories = v
	case sa.OptPrivateRepos:
		cfg.PrivateRepositories = v
	case sa.OptReadCI:
		cfg.ReadCIFiles = v
	default:
		if !sa.IsServiceOption(key) {
			return
		}
		kept := cfg.DisabledServices[:0:0]
		for _, k := range cfg.DisabledServices {
			if k != key {
				kept = append(kept, k)
			}
		}
		if !v {
			kept = append(kept, key)
		}
		cfg.DisabledServices = kept
	}
}

func setShadowText(cfg *models.ShadowConnectionConfig, key, v string) {
	switch key {
	case "tenantId":
		cfg.TenantID = v
	case "clientId":
		cfg.ClientID = v
	case "roleArn":
		cfg.RoleARN = v
	case "accessKeyId":
		cfg.AccessKeyID = v
	case "organization":
		cfg.Organization = v
	}
}

func setShadowList(cfg *models.ShadowConnectionConfig, key string, v []string) {
	switch key {
	case "subscriptionIds":
		cfg.SubscriptionIDs = v
	case "regions":
		cfg.Regions = v
	case "projectIds":
		cfg.ProjectIDs = v
	case "locations":
		cfg.Locations = v
	case "repositories":
		cfg.Repositories = v
	}
}

func setShadowSecret(secret *models.ShadowConnectionSecret, key, v string) {
	switch key {
	case "clientSecret":
		secret.ClientSecret = v
	case "secretAccessKey":
		secret.SecretAccessKey = v
	case "sessionToken":
		secret.SessionToken = v
	case "serviceAccountJson":
		secret.ServiceAccountJSON = v
	}
}

// shadowSettingsOf returns a connection's non-secret field values, keyed as
// the provider's form expects them.
func shadowSettingsOf(provider string, cfg models.ShadowConnectionConfig) map[string]any {
	spec, ok := sa.Provider(provider)
	out := map[string]any{}
	if !ok {
		return out
	}
	text := map[string]string{
		"tenantId": cfg.TenantID, "clientId": cfg.ClientID, "roleArn": cfg.RoleARN,
		"accessKeyId": cfg.AccessKeyID, "organization": cfg.Organization,
	}
	lists := map[string][]string{
		"subscriptionIds": cfg.SubscriptionIDs, "regions": cfg.Regions, "projectIds": cfg.ProjectIDs,
		"locations":    cfg.Locations,
		"repositories": cfg.Repositories,
	}
	bools := map[string]bool{
		sa.OptAllSubscriptions: cfg.AllSubscriptions,
		sa.OptClassicAgents:    cfg.IncludeClassicAgents, sa.OptGlobalMulti: cfg.IncludeGlobalAndMultiRegion,
		sa.OptGoogleAllLocations: cfg.AllLocations,
		sa.OptAllRepositories:    cfg.AllRepositories, sa.OptPrivateRepos: cfg.PrivateRepositories,
		sa.OptReadCI: cfg.ReadCIFiles,
	}
	for _, f := range spec.Fields {
		switch f.Kind {
		case sa.FieldText:
			out[f.Key] = text[f.Key]
		case sa.FieldList:
			if v := lists[f.Key]; v != nil {
				out[f.Key] = v
			} else {
				out[f.Key] = []string{}
			}
		case sa.FieldCheckbox:
			if sa.IsServiceOption(f.Key) {
				out[f.Key] = sa.ServiceEnabled(cfg, f.Key)
			} else {
				out[f.Key] = bools[f.Key]
			}
		case sa.FieldKeyMap:
			ids := cfg.ScopedKeyIDs
			if ids == nil {
				ids = []string{}
			}
			out[f.Key+"Ids"] = ids
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- scans ----

func (s *shadowAgentService) CreateScan(
	ctx context.Context, ouID string, connectionIDs []uuid.UUID,
) (*models.ShadowScan, error) {
	all, err := s.repo.ListConnections(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list connections: %w", err)
	}
	// A source host (GitHub) is never part of a cloud scan: its
	// repositories are scanned by the scan command on the customer's
	// machine. Nor is Bring your own inventory: its agents come from
	// uploaded files.
	scannable := map[uuid.UUID]bool{}
	fileUpload := map[uuid.UUID]bool{}
	for i := range all {
		spec, ok := sa.Provider(all[i].Provider)
		scannable[all[i].ID] = !ok || spec.CloudScanned()
		fileUpload[all[i].ID] = ok && spec.FileUpload
	}
	ids := []string{}
	if len(connectionIDs) == 0 {
		for i := range all {
			if scannable[all[i].ID] {
				ids = append(ids, all[i].ID.String())
			}
		}
	} else {
		seen := map[uuid.UUID]bool{}
		for _, id := range connectionIDs {
			ok, found := scannable[id]
			if !found {
				return nil, fmt.Errorf("%w: connection %s not found", utils.ErrInvalidInput, id)
			}
			if !ok && fileUpload[id] {
				return nil, fmt.Errorf("%w: connection %s lists the agents of uploaded inventory files; upload a file instead",
					utils.ErrInvalidInput, id)
			}
			if !ok {
				return nil, fmt.Errorf("%w: connection %s is a source repository host; run its scan command instead", utils.ErrInvalidInput, id)
			}
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id.String())
			}
		}
	}
	if len(ids) == 0 {
		return nil, utils.ErrShadowNoConnections
	}
	// Only a scan that is created counts: a request refused because a scan
	// is already queued or running, or one that fails, does not. This is the
	// only way a platform scan is created.
	perOrg := max(config.GetConfig().ShadowAgentsScansPerHour, 1)
	if err := s.scans.check(perOrg, ouID, s.now()); err != nil {
		return nil, err
	}
	scan := &models.ShadowScan{
		ID:            uuid.New(),
		OUID:          ouID,
		Status:        models.ShadowScanQueued,
		ConnectionIDs: ids,
		Options:       models.ShadowScanOptions{},
		Results:       []models.ShadowScanConnectionResult{},
		RequestedBy:   audit.BuildEvent(ctx, audit.ActionShadowScanCreate).ActorID,
	}
	if err := s.repo.CreateScan(ctx, scan); err != nil {
		if errors.Is(err, utils.ErrShadowScanInProgress) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to queue the scan: %w", err)
	}
	s.scans.record(ouID, s.now())
	return scan, nil
}

func (s *shadowAgentService) ListScans(
	ctx context.Context, ouID string, limit, offset int,
) ([]models.ShadowScan, int, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	list, total, err := s.repo.ListScans(ctx, ouID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list scans: %w", err)
	}
	return list, int(total), nil
}

func (s *shadowAgentService) ClearScans(ctx context.Context, ouID string) (int, error) {
	n, err := s.repo.DeleteFinishedScans(ctx, ouID)
	if err != nil {
		return 0, fmt.Errorf("failed to clear scans: %w", err)
	}
	return int(n), nil
}

func (s *shadowAgentService) DeleteScan(ctx context.Context, ouID string, id uuid.UUID) error {
	err := s.repo.DeleteScan(ctx, ouID, id)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return utils.ErrShadowScanNotFound
	case errors.Is(err, utils.ErrShadowScanActive):
		return err
	default:
		return fmt.Errorf("failed to delete the scan: %w", err)
	}
}

func (s *shadowAgentService) GetScan(ctx context.Context, ouID string, id uuid.UUID) (*models.ShadowScan, error) {
	scan, err := s.repo.GetScan(ctx, ouID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrShadowScanNotFound
		}
		return nil, fmt.Errorf("failed to get scan: %w", err)
	}
	return scan, nil
}

func (s *shadowAgentService) Summary(ctx context.Context, ouID string) (repositories.ShadowSummary, *models.ShadowScan, error) {
	sum, err := s.repo.Summary(ctx, ouID)
	if err != nil {
		return sum, nil, fmt.Errorf("failed to summarize agents: %w", err)
	}
	latest, err := s.repo.LatestScan(ctx, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return sum, nil, nil
		}
		return sum, nil, fmt.Errorf("failed to get the latest scan: %w", err)
	}
	return sum, latest, nil
}

// ---- findings ----

func (s *shadowAgentService) ListFindings(
	ctx context.Context, ouID string, f repositories.ShadowFindingFilter,
) ([]repositories.ShadowFindingRow, int, error) {
	if f.Provider != "" {
		if _, ok := sa.Provider(f.Provider); !ok {
			return nil, 0, fmt.Errorf("%w: unknown platform %q", utils.ErrInvalidInput, f.Provider)
		}
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	f.SearchProviders = providersNamed(f.Search)
	rows, total, err := s.repo.ListFindings(ctx, ouID, f)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list agents: %w", err)
	}
	return rows, total, nil
}

// providersNamed returns the platforms whose name contains the search term,
// ignoring case, so a search for a platform's name finds its agents.
func providersNamed(search string) []string {
	term := strings.ToLower(strings.TrimSpace(search))
	if term == "" {
		return nil
	}
	var out []string
	for _, p := range sa.Providers() {
		if strings.Contains(strings.ToLower(p.DisplayName), term) {
			out = append(out, p.Provider)
		}
	}
	return out
}

func (s *shadowAgentService) GetFinding(ctx context.Context, ouID string, id uuid.UUID) (*ShadowFindingView, error) {
	row, err := s.repo.GetFinding(ctx, ouID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrShadowFindingNotFound
		}
		return nil, fmt.Errorf("failed to get the agent: %w", err)
	}
	signals, err := s.repo.ListSignals(ctx, ouID, id)
	if err != nil {
		return nil, fmt.Errorf("failed to list the agent's evidence: %w", err)
	}
	related, err := s.relatedViews(ctx, ouID, row.Related)
	if err != nil {
		return nil, err
	}
	return &ShadowFindingView{Row: *row, Signals: signals, Related: related}, nil
}

func (s *shadowAgentService) relatedViews(
	ctx context.Context, ouID string, rels []models.ShadowFindingRelation,
) ([]ShadowRelationView, error) {
	out := make([]ShadowRelationView, 0, len(rels))
	for _, rel := range rels {
		v := ShadowRelationView{ShadowFindingRelation: rel}
		if id, err := uuid.Parse(rel.FindingID); err == nil {
			other, err := s.repo.GetFinding(ctx, ouID, id)
			switch {
			case err == nil:
				v.DisplayName, v.Provider = other.DisplayName, other.Provider
			case errors.Is(err, gorm.ErrRecordNotFound):
				continue // the related finding was deleted with its connection
			default:
				return nil, fmt.Errorf("failed to read a related finding: %w", err)
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *shadowAgentService) DeleteFinding(ctx context.Context, ouID string, id uuid.UUID) error {
	found, err := s.repo.DeleteFinding(ctx, ouID, id)
	if err != nil {
		return fmt.Errorf("failed to delete the agent: %w", err)
	}
	if !found {
		return utils.ErrShadowFindingNotFound
	}
	return nil
}

func (s *shadowAgentService) DeleteFindings(ctx context.Context, ouID string) (int, error) {
	n, err := s.repo.DeleteFindings(ctx, ouID)
	if err != nil {
		return 0, fmt.Errorf("failed to delete the agents: %w", err)
	}
	return int(n), nil
}

// Onboard links the agent, on every connection that found it, to the
// externally-hosted agent registered for it in the project named.
func (s *shadowAgentService) Onboard(
	ctx context.Context, ouID string, id uuid.UUID, projectName, agentName string,
) (*ShadowFindingView, error) {
	projectName, agentName = strings.TrimSpace(projectName), strings.TrimSpace(agentName)
	if projectName == "" || agentName == "" {
		return nil, fmt.Errorf("%w: projectName and agentName are required", utils.ErrInvalidInput)
	}
	if _, err := s.GetFinding(ctx, ouID, id); err != nil {
		return nil, err
	}
	// The agent must exist in the caller's org (the org comes from the
	// token, never from the request) and in the project named.
	agent, lookupErr := s.agents.GetAgent(ctx, ouID, projectName, agentName)
	if lookupErr != nil {
		return nil, lookupErr
	}
	// GetAgent finds the agent by org and name only, so it also returns an
	// agent of another project. Compare the project here so the link never
	// names a project the agent is not in. Project names are lowercase
	// identifiers, so the match is exact.
	if agent == nil || agent.ProjectName != projectName {
		return nil, utils.ErrAgentNotFound
	}
	by := audit.BuildEvent(ctx, audit.ActionShadowFindingOnboard).ActorID
	if err := s.repo.OnboardFinding(ctx, ouID, id, projectName, agentName, by, s.now().UTC()); err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			return nil, utils.ErrShadowFindingNotFound
		case errors.Is(err, utils.ErrShadowAlreadyOnboarded):
			return nil, err
		default:
			return nil, fmt.Errorf("failed to onboard the agent: %w", err)
		}
	}
	return s.GetFinding(ctx, ouID, id)
}
