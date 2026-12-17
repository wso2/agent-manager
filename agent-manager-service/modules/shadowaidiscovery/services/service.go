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

// Package services is Shadow AI Discovery's service layer: platform connections, scans and the agents they found.
// It is main's services/shadow_agent_service.go, ported to the module: a connection's credential is kept in the
// module's secrets (rt.Secrets()), the caller comes from modkit, and the routes record the audit trail.
package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories"
	sa "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents"
)

// Shadow AI Discovery limits.
const (
	maxShadowConnectionsPerOrg  = 50
	maxShadowNameLength         = 100
	shadowConnectionTestTimeout = 2 * time.Minute
)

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
	// LinkedProject and LinkedAgent name the agent it was onboarded as, so the
	// console can link to it. Both are empty when it is not onboarded.
	LinkedProject string
	LinkedAgent   string
}

// ShadowRelationView is a relation with the related finding's name.
type ShadowRelationView struct {
	models.ShadowFindingRelation
	DisplayName string
	Provider    string
}

// ShadowAgentService is Shadow AI Discovery: platform connections, scans
// of the platforms' agent listings, and the agents they found. The routes
// that change a connection, and so its credential, are audited fail-closed.
type ShadowAgentService interface {
	ListConnections(ctx context.Context, orgID string) ([]ShadowConnectionView, error)
	GetConnection(ctx context.Context, orgID string, id uuid.UUID) (*ShadowConnectionView, error)
	CreateConnection(ctx context.Context, orgID string, in ShadowConnectionInput) (*ShadowConnectionView, error)
	UpdateConnection(ctx context.Context, orgID string, id uuid.UUID, in ShadowConnectionInput) (*ShadowConnectionView, error)
	DeleteConnection(ctx context.Context, orgID string, id uuid.UUID) error
	TestConnection(ctx context.Context, orgID string, id uuid.UUID) (*models.ShadowConnectionTestInfo, error)
	// CancelScan cancels a pending source code scan that will get no
	// results, or a queued or running cloud scan.
	CancelScan(ctx context.Context, orgID string, scanID uuid.UUID) (*models.ShadowScan, error)

	// CreateScan queues a scan of the given connections, or of every
	// connection when none is given.
	CreateScan(ctx context.Context, orgID string, connectionIDs []uuid.UUID) (*models.ShadowScan, error)
	// ListScans returns a page of the org's scans, newest first, and the
	// count of all its scans.
	ListScans(ctx context.Context, orgID string, limit, offset int) ([]models.ShadowScan, int, error)
	GetScan(ctx context.Context, orgID string, id uuid.UUID) (*models.ShadowScan, error)
	// ClearScans deletes the org's finished scans; a queued or running scan is
	// kept. Agents are not changed.
	ClearScans(ctx context.Context, orgID string) (int, error)
	// DeleteScan deletes one finished scan like ClearScans does. A pending,
	// queued or running scan fails with models.ErrShadowScanActive.
	DeleteScan(ctx context.Context, orgID string, id uuid.UUID) error
	Summary(ctx context.Context, orgID string) (repositories.ShadowSummary, *models.ShadowScan, error)

	ListFindings(ctx context.Context, orgID string, f repositories.ShadowFindingFilter) ([]repositories.ShadowFindingRow, int, error)
	GetFinding(ctx context.Context, orgID string, id uuid.UUID) (*ShadowFindingView, error)
	// DeleteFinding deletes an agent, on every connection that found it. A
	// later scan lists it again if a platform still has it.
	DeleteFinding(ctx context.Context, orgID string, id uuid.UUID) error
	// DeleteFindings deletes every agent of the org and returns how many.
	DeleteFindings(ctx context.Context, orgID string) (int, error)
	// Onboard links the agent, on every connection that found it, to the
	// Agent Manager agent agentName of project projectName.
	Onboard(ctx context.Context, orgID string, id uuid.UUID, projectName, agentName string) (*ShadowFindingView, error)
	// UploadInventory saves a Bring your own inventory file as a finished
	// scan of the connection.
	UploadInventory(ctx context.Context, orgID string, id uuid.UUID, fileName string, data []byte) (*ShadowInventoryUpload, error)
	// CreateRunnerScan creates a pending scan of a source code connection
	// and returns the parts of the scan command that runs it.
	CreateRunnerScan(ctx context.Context, orgID string, id uuid.UUID, opts models.ShadowScanOptions) (*ShadowRunnerScan, error)
	// UploadScanResults saves the uploaded results file of a pending source
	// code scan and finishes the scan.
	UploadScanResults(
		ctx context.Context, orgID string, scanID uuid.UUID, req *models.ShadowScanResultsRequest,
	) (*models.ShadowScanResultsResponse, error)
}

// SettingScannerImage is the module setting that names the source code scan
// command's container image. There is no default: the scanner image is not
// released with amp-2.x, so a deployment that offers source code scans sets
// it, such as to an image built from shadow-agent-runner.
const SettingScannerImage = "scanner_image"

// AgentDirectory is the part of the core's read API the service uses to find
// the agent an unmanaged agent is onboarded as, and to name it on the
// agent's page. rt.Core() implements it.
type AgentDirectory interface {
	GetAgent(ctx context.Context, orgID, agentID string) (modkit.Agent, error)
	GetAgentByName(ctx context.Context, orgID, projectName, name string) (modkit.Agent, error)
	LockAgent(ctx context.Context, tx *gorm.DB, orgID, agentID string) (modkit.Agent, error)
}

type shadowAgentService struct {
	repo       repositories.ShadowAgentRepository
	connectors ShadowConnectors
	agents     AgentDirectory
	// secrets keeps each connection's credential, at shadowSecretPath.
	secrets modkit.Secrets
	// allowPrivateEndpoints lets a connection's endpoints use plain http://
	// (the module setting allow_private_endpoints).
	allowPrivateEndpoints bool
	// scannerImage is the module setting scanner_image; empty refuses source
	// code scan commands.
	scannerImage string
	logger       *slog.Logger
	now          func() time.Time
}

// NewShadowAgentService creates a ShadowAgentService. allowPrivateEndpoints
// is the module setting allow_private_endpoints: the connectors' HTTP client
// then also reaches private addresses, so plain http:// endpoints are
// allowed too. scannerImage is the module setting scanner_image.
func NewShadowAgentService(
	repo repositories.ShadowAgentRepository, connectors ShadowConnectors, agents AgentDirectory,
	secrets modkit.Secrets, allowPrivateEndpoints bool, scannerImage string, logger *slog.Logger,
) ShadowAgentService {
	return &shadowAgentService{
		repo: repo, connectors: connectors, agents: agents, secrets: secrets, allowPrivateEndpoints: allowPrivateEndpoints,
		scannerImage: scannerImage, logger: logger, now: time.Now,
	}
}

// shadowSecretPath is where a connection's credential is kept in the
// module's secrets: the JSON of its models.ShadowConnectionSecret.
func shadowSecretPath(id uuid.UUID) string { return "connections/" + id.String() + "/secret" }

// ---- connections ----

func (s *shadowAgentService) ListConnections(ctx context.Context, orgID string) ([]ShadowConnectionView, error) {
	list, err := s.repo.ListConnections(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to list connections: %w", err)
	}
	out := make([]ShadowConnectionView, 0, len(list))
	for i := range list {
		out = append(out, viewOfConnection(&list[i]))
	}
	return out, nil
}

func (s *shadowAgentService) GetConnection(ctx context.Context, orgID string, id uuid.UUID) (*ShadowConnectionView, error) {
	c, err := s.loadConnection(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	v := viewOfConnection(c)
	return &v, nil
}

func (s *shadowAgentService) loadConnection(ctx context.Context, orgID string, id uuid.UUID) (*models.ShadowConnection, error) {
	c, err := s.repo.GetConnection(ctx, orgID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, models.ErrShadowConnectionNotFound
		}
		return nil, fmt.Errorf("failed to get connection: %w", err)
	}
	return c, nil
}

func (s *shadowAgentService) CreateConnection(ctx context.Context, orgID string, in ShadowConnectionInput) (*ShadowConnectionView, error) {
	spec, err := validateConnectionBasics(in)
	if err != nil {
		return nil, err
	}
	endpoints, err := resolveEndpoints(spec, nil, in.Endpoints)
	if err != nil {
		return nil, err
	}
	if len(in.RemoveSecrets) > 0 {
		return nil, fmt.Errorf("%w: removeSecrets applies only when updating a connection", models.ErrInvalidInput)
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
	if err := checkEndpointSchemes(spec, cfg.Endpoints, s.allowPrivateEndpoints); err != nil {
		return nil, err
	}
	if err := checkCredentialChoice(spec, secret, cfg); err != nil {
		return nil, err
	}
	existing, err := s.repo.ListConnections(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to list connections: %w", err)
	}
	if len(existing) >= maxShadowConnectionsPerOrg {
		return nil, fmt.Errorf("%w: an organization can have at most %d connections", models.ErrInvalidInput, maxShadowConnectionsPerOrg)
	}
	c := &models.ShadowConnection{
		ID:          uuid.New(),
		OrgID:       orgID,
		Name:        strings.TrimSpace(in.Name),
		Provider:    in.Provider,
		Config:      cfg,
		SecretHints: secretHints(secret),
		CreatedBy:   caller(ctx),
	}
	// A source host or an uploaded inventory stores no secret, so creating
	// one changes none.
	auditConnection(ctx, c, spec.HoldsCredential())
	// The row and its credential are written in one transaction.
	ctx, storeSecret, err := s.secretWrite(ctx, spec, orgID, c.ID, secret)
	if err != nil {
		return nil, err
	}
	if err := s.repo.CreateConnection(ctx, c, storeSecret); err != nil {
		if errors.Is(err, models.ErrShadowConnectionNameTaken) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to create connection: %w", err)
	}
	v := viewOfConnection(c)
	return &v, nil
}

func (s *shadowAgentService) UpdateConnection(
	ctx context.Context, orgID string, id uuid.UUID, in ShadowConnectionInput,
) (*ShadowConnectionView, error) {
	c, err := s.loadConnection(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if in.Provider == "" {
		in.Provider = c.Provider
	}
	if in.Provider != c.Provider {
		return nil, fmt.Errorf("%w: the platform of a connection cannot be changed", models.ErrInvalidInput)
	}
	spec, err := validateConnectionBasics(in)
	if err != nil {
		return nil, err
	}
	endpoints, err := resolveEndpoints(spec, c.Config.Endpoints, in.Endpoints)
	if err != nil {
		return nil, err
	}
	stored, err := s.readSecret(ctx, c)
	if err != nil {
		return nil, err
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
	cfg, secret, err := applyConnectionUpdate(spec, in, endpoints, start, endpointsChanged, s.allowPrivateEndpoints)
	if err != nil {
		if endpointsChanged {
			// Name the cause when only the discarded credential is missing.
			if _, _, kept := applyConnectionUpdate(spec, in, endpoints, stored, false, s.allowPrivateEndpoints); kept == nil {
				return nil, fmt.Errorf("%w: the endpoint host changed, so enter the credential again", models.ErrInvalidInput)
			}
		}
		return nil, err
	}
	c.Name = strings.TrimSpace(in.Name)
	c.Config = cfg
	c.SecretHints = secretHints(secret)
	auditConnection(ctx, c, !reflect.DeepEqual(stored, secret))
	modkit.AuditDetail(ctx, AuditDetailEndpointsChanged, endpointsChanged)
	// The row and its credential are written in one transaction.
	ctx, storeSecret, err := s.secretWrite(ctx, spec, orgID, c.ID, secret)
	if err != nil {
		return nil, err
	}
	if err := s.repo.UpdateConnection(ctx, c, storeSecret); err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			return nil, models.ErrShadowConnectionNotFound
		case errors.Is(err, models.ErrShadowConnectionNameTaken):
			return nil, err
		default:
			return nil, fmt.Errorf("failed to update connection: %w", err)
		}
	}
	v := viewOfConnection(c)
	return &v, nil
}

// applyConnectionUpdate applies an update's settings over a connection's
// secret: removals, field values (with create semantics, every required
// credential must be given), then the checks a stored connection must pass,
// the endpoint schemes among them once unused per-region URLs are pruned.
func applyConnectionUpdate(
	spec sa.ProviderSpec, in ShadowConnectionInput, endpoints map[string]string,
	secret models.ShadowConnectionSecret, create, allowPrivateEndpoints bool,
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
	if err := checkEndpointSchemes(spec, cfg.Endpoints, allowPrivateEndpoints); err != nil {
		return cfg, secret, err
	}
	if err := checkCredentialChoice(spec, secret, cfg); err != nil {
		return cfg, secret, err
	}
	return cfg, secret, nil
}

// checkEndpointSchemes refuses http:// endpoints on a platform that holds a
// credential, since the credential would travel in cleartext, unless the
// install allows private endpoints (the module setting
// allow_private_endpoints), such as a plain-http gateway on its own network.
// A source host holds no credential, so its self-hosted server may use
// http://.
func checkEndpointSchemes(spec sa.ProviderSpec, endpoints map[string]string, allowPrivateEndpoints bool) error {
	if !spec.HoldsCredential() || allowPrivateEndpoints {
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
			models.ErrInvalidInput, label)
	}
	return nil
}

func (s *shadowAgentService) DeleteConnection(ctx context.Context, orgID string, id uuid.UUID) error {
	c, err := s.loadConnection(ctx, orgID, id)
	if err != nil {
		return err
	}
	auditConnection(ctx, c, true)
	// The row and its credential are deleted in one transaction. A source
	// host or an uploaded inventory stored none; deleting it is no error.
	deleteSecret := func(tx *gorm.DB) error {
		if err := s.secrets.In(tx).Delete(ctx, orgID, shadowSecretPath(c.ID)); err != nil {
			return fmt.Errorf("deleting the stored credential: %w", err)
		}
		return nil
	}
	deleted, err := s.repo.DeleteConnection(ctx, orgID, id, deleteSecret)
	switch {
	case err != nil:
		return fmt.Errorf("failed to delete connection: %w", err)
	case !deleted:
		return models.ErrShadowConnectionNotFound
	}
	return nil
}

func (s *shadowAgentService) TestConnection(ctx context.Context, orgID string, id uuid.UUID) (*models.ShadowConnectionTestInfo, error) {
	c, err := s.loadConnection(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if spec, ok := sa.Provider(c.Provider); ok && !spec.CloudScanned() {
		instead := "the scan command checks the token when it runs"
		if spec.FileUpload {
			instead = "its agents come from the inventory files you upload"
		}
		return nil, fmt.Errorf("%w: %s connections have no credential to test; %s",
			models.ErrInvalidInput, spec.DisplayName, instead)
	}
	conn, err := s.runtimeConnection(ctx, c)
	if err != nil {
		return nil, err
	}
	connector, ok := s.connectors[c.Provider]
	if !ok {
		return nil, fmt.Errorf("no connector for provider %q", c.Provider)
	}
	tctx, cancel := context.WithTimeout(ctx, shadowConnectionTestTimeout)
	defer cancel()
	result := connector.Test(tctx, conn)
	for i := range result.Checks {
		result.Checks[i].Message = sa.ScrubText(result.Checks[i].Message)
	}
	if err := s.repo.SaveConnectionTest(ctx, orgID, id, s.now().UTC(), result); err != nil {
		return nil, fmt.Errorf("failed to save the test result: %w", err)
	}
	return &result, nil
}

// runtimeConnection reads a connection's credential, for a connector.
func (s *shadowAgentService) runtimeConnection(ctx context.Context, c *models.ShadowConnection) (sa.Connection, error) {
	return runtimeConnection(ctx, s.secrets, c)
}

// runtimeConnection is c with its stored credential, as a connector reads it.
// The service's test and the scan worker use it.
func runtimeConnection(ctx context.Context, secrets modkit.Secrets, c *models.ShadowConnection) (sa.Connection, error) {
	secret, err := readSecret(ctx, secrets, c)
	if err != nil {
		return sa.Connection{}, err
	}
	return sa.Connection{ID: c.ID, OUID: c.OrgID, Name: c.Name, Provider: c.Provider, Config: c.Config, Secret: secret}, nil
}

// readSecret reads a connection's credential from the module's secrets. A
// source host (GitHub) or Bring your own inventory stores none: the source
// code scan asks for the Git token on the customer's machine, and an
// inventory's agents come from uploaded files.
func (s *shadowAgentService) readSecret(ctx context.Context, c *models.ShadowConnection) (models.ShadowConnectionSecret, error) {
	return readSecret(ctx, s.secrets, c)
}

func readSecret(ctx context.Context, secrets modkit.Secrets, c *models.ShadowConnection) (models.ShadowConnectionSecret, error) {
	var secret models.ShadowConnectionSecret
	value, err := secrets.Get(ctx, c.OrgID, shadowSecretPath(c.ID))
	if errors.Is(err, modkit.ErrNotFound) {
		return secret, nil
	}
	if err != nil {
		return secret, fmt.Errorf("reading the stored credential: %w", err)
	}
	if err := json.Unmarshal([]byte(value), &secret); err != nil {
		return secret, fmt.Errorf("decoding the stored credential: %w", err)
	}
	return secret, nil
}

// secretWrite prepares the write of a connection's credential: it returns
// the step the repository runs in the transaction that writes the row, and
// the context to call it with (the secrets store may stage the value in a
// vault first). A platform that holds no credential (a source host, Bring
// your own inventory) gets a step that deletes any stored one.
func (s *shadowAgentService) secretWrite(
	ctx context.Context, spec sa.ProviderSpec, orgID string, id uuid.UUID, secret models.ShadowConnectionSecret,
) (context.Context, repositories.TxStep, error) {
	path := shadowSecretPath(id)
	if !spec.HoldsCredential() {
		return ctx, func(tx *gorm.DB) error {
			if err := s.secrets.In(tx).Delete(ctx, orgID, path); err != nil {
				return fmt.Errorf("deleting the stored credential: %w", err)
			}
			return nil
		}, nil
	}
	plain, err := json.Marshal(secret)
	if err != nil {
		return ctx, nil, fmt.Errorf("encoding the credential: %w", err)
	}
	value := string(plain)
	ctx, err = s.secrets.Prepare(ctx, orgID, path, value)
	if err != nil {
		return ctx, nil, fmt.Errorf("staging the credential: %w", err)
	}
	return ctx, func(tx *gorm.DB) error {
		if err := s.secrets.In(tx).Put(ctx, orgID, path, value); err != nil {
			return fmt.Errorf("storing the credential: %w", err)
		}
		return nil
	}, nil
}

// The audit record detail keys. Each action that sets one declares it in the
// manifest.
const (
	AuditResourceConnection        = "connection"
	AuditResourceFinding           = "finding"
	AuditDetailProvider            = "provider"
	AuditDetailEndpoint            = "endpoint"
	AuditDetailSecretChanged       = "secretChanged"
	AuditDetailEndpointsChanged    = "endpointsChanged"
	AuditDetailScanID              = "scanId"
	AuditDetailFormat              = "format"
	AuditDetailAgentsRead          = "agentsRead"
	AuditDetailAgents              = "agents"
	AuditDetailLeftOut             = "leftOut"
	AuditDetailIgnoredColumns      = "ignoredColumns"
	AuditDetailAgentID             = "agentId"
	AuditDetailScannedRepositories = "scannedRepositories"
	AuditDetailFailedRepositories  = "failedRepositories"
	AuditDetailComplete            = "complete"
)

// auditConnection names the connection on the request's audit record, with
// its platform and the scheme and host of its main endpoint. The credential
// never reaches the record.
func auditConnection(ctx context.Context, c *models.ShadowConnection, secretChanged bool) {
	modkit.AuditResource(ctx, AuditResourceConnection, c.ID.String(), c.Name)
	modkit.AuditDetail(ctx, AuditDetailProvider, c.Provider)
	modkit.AuditDetail(ctx, AuditDetailSecretChanged, secretChanged)
	if spec, ok := sa.Provider(c.Provider); ok && len(spec.Endpoints) > 0 {
		ep := strings.NewReplacer("{", "", "}", "").Replace(c.Config.Endpoints[spec.Endpoints[0].Key])
		modkit.AuditDetail(ctx, AuditDetailEndpoint, sa.Origin(ep))
	}
}

// caller is the signed-in user of the request, or nil when it names none.
func caller(ctx context.Context) *string {
	if u := modkit.PrincipalFrom(ctx).User; u != "" {
		return &u
	}
	return nil
}

func validateConnectionBasics(in ShadowConnectionInput) (sa.ProviderSpec, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return sa.ProviderSpec{}, fmt.Errorf("%w: name is required", models.ErrInvalidInput)
	}
	if len([]rune(name)) > maxShadowNameLength {
		return sa.ProviderSpec{}, fmt.Errorf("%w: name must be at most %d characters", models.ErrInvalidInput, maxShadowNameLength)
	}
	spec, ok := sa.Provider(in.Provider)
	if !ok {
		return sa.ProviderSpec{}, fmt.Errorf("%w: unknown platform %q", models.ErrInvalidInput, in.Provider)
	}
	return spec, nil
}

// resolveEndpoints merges the given endpoints over the current ones (or the
// official defaults) and validates every one.
func resolveEndpoints(spec sa.ProviderSpec, current, given map[string]string) (map[string]string, error) {
	known := map[string]sa.EndpointSpec{}
	for _, e := range spec.Endpoints {
		known[e.Key] = e
	}
	for k := range given {
		if base, value, ok := sa.SplitValueKey(k); ok {
			e, found := known[base]
			if !found || !e.PerValue() {
				return nil, fmt.Errorf("%w: unknown endpoint %q for %s", models.ErrInvalidInput, k, spec.DisplayName)
			}
			if !sa.ValidPlaceValue(value) {
				return nil, fmt.Errorf("%w: %s: %q is not a valid %s", models.ErrInvalidInput, e.Label, value, e.Placeholders[0])
			}
			continue
		}
		if _, ok := known[k]; !ok {
			return nil, fmt.Errorf("%w: unknown endpoint %q for %s", models.ErrInvalidInput, k, spec.DisplayName)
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
			return nil, fmt.Errorf("%w: %s", models.ErrInvalidInput, err.Error())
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
			return nil, fmt.Errorf("%w: %s", models.ErrInvalidInput, err.Error())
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
			return fmt.Errorf("%w: %q is not a secret field of %s", models.ErrInvalidInput, k, spec.DisplayName)
		}
		if f.Required {
			return fmt.Errorf("%w: %s is required and cannot be removed", models.ErrInvalidInput, f.Label)
		}
		if v, given := settings[k].(string); given && strings.TrimSpace(v) != "" {
			return fmt.Errorf("%w: %s cannot be removed and set in the same request", models.ErrInvalidInput, f.Label)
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
	return fmt.Errorf("%w: %s", models.ErrInvalidInput, choice.Message)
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
			return fmt.Errorf("%w: unknown setting %q for %s", models.ErrInvalidInput, k, spec.DisplayName)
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
				return fmt.Errorf("%w: %s must be true or false", models.ErrInvalidInput, f.Label)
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
				return fmt.Errorf("%w: %s is required", models.ErrInvalidInput, f.Label)
			}
			setShadowText(cfg, f.Key, v)
		case sa.FieldList:
			v, err := settingList(f, raw, given)
			if err != nil {
				return err
			}
			if active && f.Required && len(v) == 0 {
				return fmt.Errorf("%w: %s needs at least one value", models.ErrInvalidInput, f.Label)
			}
			if spec.Provider == models.ShadowProviderGoogle && f.Key == "projectIds" {
				for _, p := range v {
					if !googleProjectRE.MatchString(p) {
						return fmt.Errorf("%w: %q is not a Google Cloud project ID: use the project ID (lowercase letters, digits "+
							"and hyphens, 6 to 30 characters, starting with a letter) or the project number, as the Google Cloud "+
							"console's project picker shows them", models.ErrInvalidInput, sa.Truncate(p, 64))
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
					return fmt.Errorf("%w: %s must be the JSON key file", models.ErrInvalidInput, f.Label)
				}
				setShadowSecret(secret, f.Key, v)
			case active && f.Required && (create || !shadowSecretHas(*secret, f.Key)):
				// On update an empty value keeps the stored secret, unless
				// none is stored.
				return fmt.Errorf("%w: %s is required", models.ErrInvalidInput, f.Label)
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
				return fmt.Errorf("%w: %s must map IDs to keys", models.ErrInvalidInput, f.Label)
			}
			next := map[string]string{}
			for id, rv := range m {
				id = strings.TrimSpace(id)
				if id == "" {
					return fmt.Errorf("%w: %s has an empty ID", models.ErrInvalidInput, f.Label)
				}
				val, ok := rv.(string)
				if !ok {
					return fmt.Errorf("%w: %s values must be strings", models.ErrInvalidInput, f.Label)
				}
				val = strings.TrimSpace(val)
				if val == "" {
					// Keep the stored key for this ID.
					if old, ok := secret.ScopedKeys[id]; ok {
						val = old
					} else {
						return fmt.Errorf("%w: %s: a key is required for %s", models.ErrInvalidInput, f.Label, id)
					}
				}
				next[id] = val
			}
			secret.ScopedKeys = next
			cfg.ScopedKeyIDs = sortedKeys(next)
			if active && f.Required && len(next) == 0 {
				return fmt.Errorf("%w: %s needs at least one ID and key", models.ErrInvalidInput, f.Label)
			}
		}
	}
	for _, f := range spec.Fields {
		if f.Kind == sa.FieldKeyMap && f.Required && sa.OptionActive(f.Option, options) && !shadowSecretHas(*secret, f.Key) {
			return fmt.Errorf("%w: %s needs at least one ID and key", models.ErrInvalidInput, f.Label)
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
				return fmt.Errorf("%w: %q is not an AWS region code, such as us-east-1", models.ErrInvalidInput, r)
			}
		}
	case models.ShadowProviderGitHub:
		if !githubOwnerPattern.MatchString(cfg.Organization) {
			return fmt.Errorf("%w: Organization or user account must be a GitHub account name, such as my-org", models.ErrInvalidInput)
		}
		for i, r := range cfg.Repositories {
			name := r
			if owner, n, ok := strings.Cut(r, "/"); ok {
				if !strings.EqualFold(owner, cfg.Organization) {
					return fmt.Errorf("%w: repository %q is not in %s", models.ErrInvalidInput, r, cfg.Organization)
				}
				name = n
			}
			if !githubRepoPattern.MatchString(name) {
				return fmt.Errorf("%w: %q is not a GitHub repository name", models.ErrInvalidInput, r)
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
		return "", fmt.Errorf("%w: %s must be text", models.ErrInvalidInput, f.Label)
	}
	return strings.TrimSpace(v), nil
}

func settingList(f sa.FieldSpec, raw any, given bool) ([]string, error) {
	if !given || raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: %s must be a list", models.ErrInvalidInput, f.Label)
	}
	out := []string{}
	seen := map[string]bool{}
	for _, it := range items {
		s, ok := it.(string)
		if !ok {
			return nil, fmt.Errorf("%w: %s must be a list of text values", models.ErrInvalidInput, f.Label)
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
	case "externalId":
		cfg.ExternalID = v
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
		"tenantId": cfg.TenantID, "clientId": cfg.ClientID, "roleArn": cfg.RoleARN, "externalId": cfg.ExternalID,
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
	ctx context.Context, orgID string, connectionIDs []uuid.UUID,
) (*models.ShadowScan, error) {
	all, err := s.repo.ListConnections(ctx, orgID)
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
				return nil, fmt.Errorf("%w: connection %s not found", models.ErrInvalidInput, id)
			}
			if !ok && fileUpload[id] {
				return nil, fmt.Errorf("%w: connection %s lists the agents of uploaded inventory files; upload a file instead",
					models.ErrInvalidInput, id)
			}
			if !ok {
				return nil, fmt.Errorf("%w: connection %s is a source repository host; run its scan command instead", models.ErrInvalidInput, id)
			}
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id.String())
			}
		}
	}
	if len(ids) == 0 {
		return nil, models.ErrShadowNoConnections
	}
	scan := &models.ShadowScan{
		ID:            uuid.New(),
		OrgID:         orgID,
		Status:        models.ShadowScanQueued,
		ConnectionIDs: ids,
		Options:       models.ShadowScanOptions{},
		Results:       []models.ShadowScanConnectionResult{},
		RequestedBy:   caller(ctx),
	}
	if err := s.repo.CreateScan(ctx, scan); err != nil {
		if errors.Is(err, models.ErrShadowScanInProgress) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to queue the scan: %w", err)
	}
	return scan, nil
}

func (s *shadowAgentService) ListScans(
	ctx context.Context, orgID string, limit, offset int,
) ([]models.ShadowScan, int, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	list, total, err := s.repo.ListScans(ctx, orgID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list scans: %w", err)
	}
	return list, int(total), nil
}

func (s *shadowAgentService) ClearScans(ctx context.Context, orgID string) (int, error) {
	n, err := s.repo.DeleteFinishedScans(ctx, orgID)
	if err != nil {
		return 0, fmt.Errorf("failed to clear scans: %w", err)
	}
	return int(n), nil
}

func (s *shadowAgentService) DeleteScan(ctx context.Context, orgID string, id uuid.UUID) error {
	err := s.repo.DeleteScan(ctx, orgID, id)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return models.ErrShadowScanNotFound
	case errors.Is(err, models.ErrShadowScanActive):
		return err
	default:
		return fmt.Errorf("failed to delete the scan: %w", err)
	}
}

func (s *shadowAgentService) GetScan(ctx context.Context, orgID string, id uuid.UUID) (*models.ShadowScan, error) {
	scan, err := s.repo.GetScan(ctx, orgID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, models.ErrShadowScanNotFound
		}
		return nil, fmt.Errorf("failed to get scan: %w", err)
	}
	return scan, nil
}

func (s *shadowAgentService) Summary(ctx context.Context, orgID string) (repositories.ShadowSummary, *models.ShadowScan, error) {
	sum, err := s.repo.Summary(ctx, orgID)
	if err != nil {
		return sum, nil, fmt.Errorf("failed to summarize agents: %w", err)
	}
	latest, err := s.repo.LatestScan(ctx, orgID)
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
	ctx context.Context, orgID string, f repositories.ShadowFindingFilter,
) ([]repositories.ShadowFindingRow, int, error) {
	if f.Provider != "" {
		if _, ok := sa.Provider(f.Provider); !ok {
			return nil, 0, fmt.Errorf("%w: unknown platform %q", models.ErrInvalidInput, f.Provider)
		}
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	rows, total, err := s.repo.ListFindings(ctx, orgID, f)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list agents: %w", err)
	}
	return rows, total, nil
}

func (s *shadowAgentService) GetFinding(ctx context.Context, orgID string, id uuid.UUID) (*ShadowFindingView, error) {
	row, err := s.repo.GetFinding(ctx, orgID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, models.ErrShadowFindingNotFound
		}
		return nil, fmt.Errorf("failed to get the agent: %w", err)
	}
	signals, err := s.repo.ListSignals(ctx, orgID, id)
	if err != nil {
		return nil, fmt.Errorf("failed to list the agent's evidence: %w", err)
	}
	related, err := s.relatedViews(ctx, orgID, row.Related)
	if err != nil {
		return nil, err
	}
	view := &ShadowFindingView{Row: *row, Signals: signals, Related: related}
	if err := s.setLinkedAgent(ctx, orgID, view); err != nil {
		return nil, err
	}
	return view, nil
}

// setLinkedAgent sets the project and name of the agent the finding was
// onboarded as. The finding keeps only the agent's ID, so they are read from
// the core each time and never go stale. An agent deleted meanwhile leaves
// them empty: its delete hook removes the link.
func (s *shadowAgentService) setLinkedAgent(ctx context.Context, orgID string, view *ShadowFindingView) error {
	if view.Row.LinkedAgentID == nil {
		return nil
	}
	agent, err := s.agents.GetAgent(ctx, orgID, view.Row.LinkedAgentID.String())
	if errors.Is(err, modkit.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to get the onboarded agent: %w", err)
	}
	view.LinkedProject, view.LinkedAgent = agent.ProjectName, agent.Name
	return nil
}

func (s *shadowAgentService) relatedViews(
	ctx context.Context, orgID string, rels []models.ShadowFindingRelation,
) ([]ShadowRelationView, error) {
	out := make([]ShadowRelationView, 0, len(rels))
	for _, rel := range rels {
		v := ShadowRelationView{ShadowFindingRelation: rel}
		if id, err := uuid.Parse(rel.FindingID); err == nil {
			other, err := s.repo.GetFinding(ctx, orgID, id)
			switch {
			case err == nil:
				v.DisplayName, v.Provider = deref(other.DisplayName), other.Provider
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

func (s *shadowAgentService) DeleteFinding(ctx context.Context, orgID string, id uuid.UUID) error {
	found, err := s.repo.DeleteFinding(ctx, orgID, id)
	if err != nil {
		return fmt.Errorf("failed to delete the agent: %w", err)
	}
	if !found {
		return models.ErrShadowFindingNotFound
	}
	return nil
}

// Onboard links the agent to the agent registered for it. The agent must
// exist in the caller's organization (the org comes from the token, never
// from the request) and in the project named. It is locked while the link is
// saved, so a delete of it waits, and its delete hook then removes the link.
func (s *shadowAgentService) Onboard(
	ctx context.Context, orgID string, id uuid.UUID, projectName, agentName string,
) (*ShadowFindingView, error) {
	projectName, agentName = strings.TrimSpace(projectName), strings.TrimSpace(agentName)
	if projectName == "" || agentName == "" {
		return nil, fmt.Errorf("%w: projectName and agentName are required", models.ErrInvalidInput)
	}
	if _, err := s.GetFinding(ctx, orgID, id); err != nil {
		return nil, err
	}
	agent, err := s.agents.GetAgentByName(ctx, orgID, projectName, agentName)
	if errors.Is(err, modkit.ErrNotFound) {
		return nil, models.ErrAgentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to find the agent: %w", err)
	}
	agentID, err := uuid.Parse(agent.ID)
	if err != nil {
		return nil, fmt.Errorf("the agent's id %q is not a UUID: %w", agent.ID, err)
	}
	modkit.AuditResource(ctx, AuditResourceFinding, id.String(), "")
	modkit.AuditDetail(ctx, AuditDetailAgentID, agent.ID)
	lockAgent := func(tx *gorm.DB) error {
		_, err := s.agents.LockAgent(ctx, tx, orgID, agent.ID)
		if errors.Is(err, modkit.ErrNotFound) {
			return models.ErrAgentNotFound
		}
		return err
	}
	err = s.repo.OnboardFinding(ctx, orgID, id, agentID, deref(caller(ctx)), s.now().UTC(), lockAgent)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nil, models.ErrShadowFindingNotFound
	case errors.Is(err, models.ErrShadowAlreadyOnboarded), errors.Is(err, models.ErrAgentNotFound):
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("failed to onboard the agent: %w", err)
	}
	return s.GetFinding(ctx, orgID, id)
}

func (s *shadowAgentService) DeleteFindings(ctx context.Context, orgID string) (int, error) {
	n, err := s.repo.DeleteFindings(ctx, orgID)
	if err != nil {
		return 0, fmt.Errorf("failed to delete the agents: %w", err)
	}
	return int(n), nil
}

// CancelScan cancels a scan of the org. A pending source code scan
// fails with no results: its results file will not be uploaded, and results
// uploaded for it later are refused. A queued or running cloud
// scan fails at once (see repositories.ShadowAgentRepository.CancelActiveScan);
// its worker stops within a few seconds. A scan that has finished is refused
// with models.ErrShadowScanFinished, or models.ErrShadowScanNotPending when it
// was a pending scan that was cancelled or expired.
func (s *shadowAgentService) CancelScan(ctx context.Context, orgID string, scanID uuid.UUID) (*models.ShadowScan, error) {
	scan, err := s.GetScan(ctx, orgID, scanID)
	if err != nil {
		return nil, err
	}
	switch scan.Status {
	case models.ShadowScanPending:
		return s.cancelPendingScan(ctx, orgID, scanID)
	case models.ShadowScanQueued, models.ShadowScanRunning:
		return s.cancelActiveScan(ctx, orgID, scanID)
	default:
		return nil, shadowScanFinishedError(scan)
	}
}

func (s *shadowAgentService) cancelPendingScan(ctx context.Context, orgID string, scanID uuid.UUID) (*models.ShadowScan, error) {
	cancelled, err := s.repo.CancelPendingScan(ctx, orgID, scanID, s.now().UTC())
	if err != nil {
		return nil, fmt.Errorf("failed to cancel the scan: %w", err)
	}
	scan, err := s.GetScan(ctx, orgID, scanID)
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
	return scan, nil
}

func (s *shadowAgentService) cancelActiveScan(ctx context.Context, orgID string, scanID uuid.UUID) (*models.ShadowScan, error) {
	cancelled, err := s.repo.CancelActiveScan(ctx, orgID, scanID, s.now().UTC())
	if err != nil {
		return nil, fmt.Errorf("failed to cancel the scan: %w", err)
	}
	scan, err := s.GetScan(ctx, orgID, scanID)
	if err != nil {
		return nil, err
	}
	if !cancelled {
		if scan.Status == models.ShadowScanQueued || scan.Status == models.ShadowScanRunning {
			// Every connection has finished; the worker is recording the scan.
			return nil, fmt.Errorf("%w: every platform has been scanned", models.ErrShadowScanFinished)
		}
		// It finished in the meantime.
		return nil, shadowScanFinishedError(scan)
	}
	return scan, nil
}

// shadowScanFinishedError is the error for cancelling a scan that has
// finished. A pending scan that ended with no results (cancelled, expired,
// superseded, or its platform deleted) says so, as an upload to it does.
func shadowScanFinishedError(scan *models.ShadowScan) error {
	for _, r := range scan.Results {
		if models.ShadowScanEndedWithoutResults(r.Message) {
			return repositories.ShadowScanNotPendingError(scan)
		}
	}
	return fmt.Errorf("%w: %s", models.ErrShadowScanFinished, scan.Status)
}

// deref is *p, or "" when p is nil.
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
