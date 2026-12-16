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
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Limits of one source code scan publish. Saving cost follows the evidence
// rows, so the most agents times the most evidence per agent stays 50,000.
const (
	maxShadowPublishAgents       = 5000
	maxShadowPublishEvidence     = 10
	maxShadowPublishRepositories = 5000
	// maxShadowPublishDetailValues bounds the JSON values in all agents'
	// attributes and evidence. They decode into maps, where each value costs
	// memory however short it is: 8 MiB of {} grows the heap by about
	// 180 MiB, and 1,000,000 of them by about 64 MiB. A scan command's
	// results spend at least about 10 bytes a value, so 8 MiB of them hold
	// under 1,000,000.
	maxShadowPublishDetailValues = 1_000_000
)

// Who confirmed a code agent (the reviewedBy attribute).
const (
	shadowReviewedByRules    = "rules"
	shadowReviewedByAIReview = "ai_review"
)

// ErrShadowScanPublishDisabled is returned when source code scans are turned
// off (AMP_SHADOW_RUNNER_ENABLED). It wraps utils.ErrNotFound, so the endpoint
// answers 404, as the build publisher does while build tokens are off.
var ErrShadowScanPublishDisabled = fmt.Errorf("%w: source code scan publishing is turned off on this server",
	utils.ErrNotFound)

// PublishRunnerScan saves what a source code scan command found for its
// pending scan and finishes the scan. The organization comes from the scan
// token. Every agent must be valid, or nothing is saved. It is refused with
// ErrShadowScanPublishDisabled while source code scans are turned off, and
// with utils.ErrShadowScanTokenExpired for a scan older than a scan token
// lives, and with utils.ErrShadowScanTokenNotForScan unless the request's
// token is the one issued for this scan. bodySHA256 is the SHA-256 of the
// request body, stored with the results. A repeat of the publish that
// finished the scan, with that token and the same body (the scan command
// retries when the answer to its publish was lost), writes nothing and
// answers with the scan's saved status and agent count; any other publish to
// a finished scan is refused.
func (s *shadowAgentService) PublishRunnerScan(
	ctx context.Context, ouID string, scanID uuid.UUID, req *models.PublishShadowScanRequest, bodySHA256 []byte,
) (*models.PublishShadowScanResponse, error) {
	// The publish comes from a machine client with an organization's scan
	// token and changes the organization's agents: no RBAC user is behind it.
	scanToken := jwtassertion.GetJWTFromContext(ctx)
	checkToken := func(scan *models.ShadowScan) error { return checkShadowScanToken(scan.ScanTokenSHA256, scanToken) }
	return s.publishRunnerScan(ctx, ouID, scanID, req, s.now().UTC().Add(-shadowScanTokenLife), checkToken, bodySHA256,
		audit.SurfaceOpt(audit.SurfacePublisher),
		audit.Actor(audit.ActorService, buildTokenClientID(ctx), ""),
		audit.AuthMethod("shadow-scan-token"),
	)
}

// UploadRunnerScanResults saves the results file of a source code scan,
// uploaded by a signed-in user of the organization, exactly as
// PublishRunnerScan saves a scan command's publish, at any time while the
// scan is pending.
func (s *shadowAgentService) UploadRunnerScanResults(
	ctx context.Context, ouID string, scanID uuid.UUID, req *models.PublishShadowScanRequest,
) (*models.PublishShadowScanResponse, error) {
	return s.publishRunnerScan(ctx, ouID, scanID, req, time.Time{}, nil, nil)
}

// CheckRunnerScanToken checks the request's scan token against the token
// hash the scan stores, as PublishRunnerScan does, reading only that hash.
// An unknown scan is not found, as it is for PublishRunnerScan.
func (s *shadowAgentService) CheckRunnerScanToken(ctx context.Context, ouID string, scanID uuid.UUID) error {
	stored, err := s.repo.GetScanTokenSHA256(ctx, ouID, scanID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return utils.ErrShadowScanNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to read the scan token: %w", err)
	}
	return checkShadowScanToken(stored, jwtassertion.GetJWTFromContext(ctx))
}

// checkShadowScanToken refuses a publish whose scan token was not issued for
// the scan: stored is the SHA-256 of the scan's own token (none for a scan
// whose results file is uploaded from the console), and a scan token
// otherwise acts for every pending scan of its organization.
func checkShadowScanToken(stored []byte, token string) error {
	if token == "" || len(stored) != sha256.Size {
		return utils.ErrShadowScanTokenNotForScan
	}
	sum := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(sum[:], stored) != 1 {
		return utils.ErrShadowScanTokenNotForScan
	}
	return nil
}

// publishRunnerScan saves the results for the scan. A scan created at or
// before tokenExpiredCreatedBy is refused (the zero time refuses none).
// checkToken, when set, refuses a scan the caller's token was not issued for.
// bodySHA256 is the SHA-256 of the request body. A scan command's publish
// (with checkToken) of results in one body stores it with the results, and
// a repeat with the same hash gets the saved outcome. A part of results
// split into parts is stored with the hash of its decoded results instead
// (shadowPartSHA256), on either route, and a repeat of a part received
// before gets the scan's current state. actor names who sent them in the
// audit record.
func (s *shadowAgentService) publishRunnerScan(
	ctx context.Context, ouID string, scanID uuid.UUID, req *models.PublishShadowScanRequest,
	tokenExpiredCreatedBy time.Time, checkToken func(*models.ShadowScan) error, bodySHA256 []byte,
	actor ...audit.Option,
) (*models.PublishShadowScanResponse, error) {
	if !s.runner.Enabled {
		return nil, ErrShadowScanPublishDisabled
	}
	if err := checkShadowPublishLimits(req); err != nil {
		return nil, err
	}
	if err := checkShadowPublishPart(req); err != nil {
		return nil, err
	}
	// Only a scan command's publish of results in one body keeps its hash.
	publishSHA256 := bodySHA256
	if checkToken == nil || req.Part != nil {
		publishSHA256 = nil
	}
	scan, err := s.GetScan(ctx, ouID, scanID)
	if err != nil {
		return nil, err
	}
	if checkToken != nil {
		if err := checkToken(scan); err != nil {
			return nil, err
		}
	}
	if len(scan.ConnectionIDs) != 1 {
		return nil, fmt.Errorf("%w: not a source code scan", utils.ErrShadowScanNotFound)
	}
	connID, err := uuid.Parse(scan.ConnectionIDs[0])
	if err != nil {
		return nil, fmt.Errorf("%w: not a source code scan", utils.ErrShadowScanNotFound)
	}
	if checkToken != nil && shadowRepeatPublish(scan, publishSHA256) {
		return shadowPublishedResponse(scan), nil
	}
	// A part may repeat one received by a scan that has finished since.
	if req.Part == nil || !repositories.ShadowScanPublished(scan) {
		if err := repositories.ShadowScanNotPendingError(scan); err != nil {
			return nil, err
		}
	}
	c, err := s.loadConnection(ctx, ouID, connID)
	if err != nil {
		return nil, err
	}
	if spec, ok := sa.Provider(c.Provider); !ok || !spec.SourceHost {
		return nil, fmt.Errorf("%w: not a source code scan", utils.ErrShadowScanNotFound)
	}

	org := c.Config.Organization
	scanned := normaliseShadowRepos(c.Provider, org, req.ScannedRepositories)
	failed := normaliseShadowFailedRepos(c.Provider, org, req.FailedRepositories)
	complete, unfinished := shadowPublishCoverage(c, req.Complete, scanned, failed)
	part, err := shadowPublishPart(req, scanned, failed)
	if err != nil {
		return nil, err
	}
	if repeat, err := s.checkShadowScanPart(ctx, scan, part); err != nil || repeat {
		if err != nil {
			return nil, err
		}
		return shadowPublishedResponse(scan), nil
	}
	out, err := shadowPublishFindings(c.Provider, org, scan.Options, req.Agents, scanned)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	// A pending scan has no start time of its own: it started when the scan
	// command was created. Its evidence is dated then too, so a later scan of
	// the connection, which started after it, removes what it no longer sees
	// even when this one published last.
	apply := toShadowApply(scan, c, out, scan.CreatedAt, scan.CreatedAt, complete, s.logger)
	apply.UnfinishedScopes = unfinished
	result, status := shadowPublishOutcome(c, scanned, failed, complete)
	// New results only: a repeat answered above saves nothing.
	if err := s.checkStoredAgents(ctx, ouID); err != nil {
		return nil, err
	}

	// The results change the organization's agents, so they are recorded
	// fail-closed: nothing is saved unrecorded.
	opts := append([]audit.Option{
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceShadowConnection, c.ID.String(), c.Name),
		audit.Detail("provider", c.Provider),
		audit.Detail("scanId", scan.ID.String()),
		audit.Detail("agents", len(apply.Findings)),
		audit.Detail("scannedRepositories", len(scanned)),
		audit.Detail("failedRepositories", len(failed)),
		audit.Detail("complete", complete),
	}, actor...)
	if part != nil {
		opts = append(opts, audit.Detail("part", part.Part), audit.Detail("parts", part.Parts))
	}
	attempt, err := audit.Begin(ctx, audit.ActionShadowScanPublish, opts...)
	if err != nil {
		return nil, err
	}
	// The save runs to its end even when the sender goes away (a scan
	// command's read timeout, a dropped link): it commits, and the sender's
	// retry gets the saved outcome instead of saving it all again.
	saveCtx := context.WithoutCancel(ctx)
	n, err := s.repo.PublishScanResults(saveCtx, repositories.ShadowScanPublish{
		Apply: apply, Status: status, Result: result, FinishedAt: now,
		TokenExpiredCreatedBy: tokenExpiredCreatedBy, BodySHA256: publishSHA256, Part: part,
	})
	attempt.Complete(saveCtx, err)
	if err != nil && checkToken != nil && errors.Is(err, utils.ErrShadowScanNotPending) {
		// A repeat publish that waited for the first one to commit.
		if done, getErr := s.GetScan(saveCtx, ouID, scanID); getErr == nil && shadowRepeatPublish(done, publishSHA256) {
			return shadowPublishedResponse(done), nil
		}
	}
	if err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			return nil, utils.ErrShadowScanNotFound
		case errors.Is(err, utils.ErrShadowScanNotPending), errors.Is(err, utils.ErrShadowScanSuperseded),
			errors.Is(err, utils.ErrShadowScanTokenExpired), errors.Is(err, utils.ErrShadowScanPartMismatch),
			errors.Is(err, utils.ErrShadowScanPartConflict):
			return nil, err
		default:
			return nil, fmt.Errorf("failed to save the scan results: %w", err)
		}
	}
	resp := &models.PublishShadowScanResponse{ScanID: scan.ID.String(), Status: status, FindingsCount: n}
	if part != nil {
		// The answer is the scan as the part left it: still pending while
		// parts are missing, finished once the last one is in.
		done, err := s.GetScan(saveCtx, ouID, scanID)
		if err != nil {
			return nil, fmt.Errorf("failed to read the scan after saving its results: %w", err)
		}
		if done.Status == models.ShadowScanPending {
			return shadowPublishedResponse(done), nil
		}
		resp = shadowPublishedResponse(done)
	}
	// The results are saved; possible duplicates across connections are
	// recomputed as after a cloud scan, and a failure there is only logged.
	if err := correlateShadowOrg(saveCtx, s.repo, ouID, now); err != nil {
		s.logger.Error("Failed to correlate agents across connections", "ouID", ouID, "scanId", scan.ID, "error", err)
	}
	// The scan has finished: the source's oldest finished scans may go.
	s.pruneScansLater(saveCtx, ouID, scan.ConnectionIDs)
	return resp, nil
}

// checkShadowScanPart checks a publish to scan against the parts of
// results the scan received before (repositories.ShadowScanPartCheck), for
// a pending scan or, with part, one finished with its results. It reports a
// repeat of a part received before. The save checks again under the scan's
// lock; this check spares a repeat the audit record and the save.
func (s *shadowAgentService) checkShadowScanPart(
	ctx context.Context, scan *models.ShadowScan, part *repositories.ShadowScanPartPublish,
) (bool, error) {
	if part == nil {
		if scan.Status != models.ShadowScanPending {
			return false, nil
		}
		return repositories.ShadowScanPartCheck(scan, nil, nil)
	}
	prev, err := s.repo.GetScanPart(ctx, scan.OUID, scan.ID, part.Part)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		prev = nil
	case err != nil:
		return false, fmt.Errorf("failed to read the part: %w", err)
	}
	repeat, err := repositories.ShadowScanPartCheck(scan, prev, part)
	if err != nil || repeat {
		return repeat, err
	}
	// A new part to a finished scan.
	return false, repositories.ShadowScanNotPendingError(scan)
}

// shadowResultsIDPattern is a valid resultsId of results split into parts.
var shadowResultsIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// checkShadowPublishPart refuses results that set only some of part, parts
// and resultsId, or set them out of range.
func checkShadowPublishPart(req *models.PublishShadowScanRequest) error {
	refuse := func(msg string) error { return utils.NewInvalidInputError(msg, msg) }
	set := 0
	for _, isSet := range []bool{req.Part != nil, req.Parts != nil, req.ResultsID != nil} {
		if isSet {
			set++
		}
	}
	switch {
	case set == 0:
		return nil
	case set < 3:
		return refuse("These results set only some of part, parts and resultsId. Results in parts set all three.")
	case *req.Parts < 1 || *req.Parts > models.MaxShadowScanParts:
		return refuse(fmt.Sprintf("These results say they are in %d parts. Results come in 1 to %d parts.",
			*req.Parts, models.MaxShadowScanParts))
	case *req.Part < 1 || *req.Part > *req.Parts:
		return refuse(fmt.Sprintf("These results say they are part %d of %d.", *req.Part, *req.Parts))
	case !shadowResultsIDPattern.MatchString(*req.ResultsID):
		return refuse("The resultsId of these results must be 1 to 64 letters, digits, _ or -.")
	}
	return nil
}

// shadowPublishPart is the part a publish of results split into parts
// carries, or nil for results in one body. Its coverage hash covers the
// normalised repository lists, in a set order, and complete: what every part
// of one run repeats. Its body hash is that of the decoded results, not of
// the bytes sent: the scan command and the console send the same part file
// with other white space, and a part the command published must be a repeat
// when uploaded again from the console. encoding/json encodes the decoded
// results one way (map keys sorted), whatever key order, white space or
// escapes they were sent with, and without the fields it does not know.
func shadowPublishPart(
	req *models.PublishShadowScanRequest, scanned []string, failed []models.ShadowScanFailedRepository,
) (*repositories.ShadowScanPartPublish, error) {
	if req.Part == nil {
		return nil, nil //nolint:nilnil // results in one body have no part
	}
	sortedScanned := slices.Clone(scanned)
	slices.Sort(sortedScanned)
	sortedFailed := slices.Clone(failed)
	slices.SortFunc(sortedFailed, func(a, b models.ShadowScanFailedRepository) int {
		return strings.Compare(a.Name, b.Name)
	})
	coverage, err := json.Marshal(struct {
		Complete bool                                `json:"complete"`
		Scanned  []string                            `json:"scanned"`
		Failed   []models.ShadowScanFailedRepository `json:"failed"`
	}{Complete: req.Complete, Scanned: sortedScanned, Failed: sortedFailed})
	if err != nil {
		return nil, err
	}
	decoded, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	sum, bodySum := sha256.Sum256(coverage), sha256.Sum256(decoded)
	return &repositories.ShadowScanPartPublish{
		Part: *req.Part, Parts: *req.Parts, ResultsID: *req.ResultsID,
		CoverageSHA256: sum[:], BodySHA256: bodySum[:],
	}, nil
}

// shadowRepeatPublish reports whether a scan command's publish whose body
// has the SHA-256 bodySHA256 repeats the publish that finished scan. A scan
// finished by a console upload stores no hash, so no publish repeats it.
func shadowRepeatPublish(scan *models.ShadowScan, bodySHA256 []byte) bool {
	return len(bodySHA256) == sha256.Size && repositories.ShadowScanPublished(scan) &&
		subtle.ConstantTimeCompare(scan.PublishBodySHA256, bodySHA256) == 1
}

// shadowPublishedResponse is the answer to a repeat publish to scan, which
// already has its results.
func shadowPublishedResponse(scan *models.ShadowScan) *models.PublishShadowScanResponse {
	resp := &models.PublishShadowScanResponse{
		ScanID: scan.ID.String(), Status: scan.Status, FindingsCount: scan.FindingsCount,
	}
	if scan.PartsTotal != nil {
		received, total := scan.PartsReceived, *scan.PartsTotal
		resp.PartsReceived, resp.PartsTotal = &received, &total
	}
	return resp
}

// checkShadowPublishLimits refuses results over the publish limits. The
// controller's DecodeShadowScanPublish refuses them while it reads the body;
// this check keeps the limits for every other caller.
func checkShadowPublishLimits(req *models.PublishShadowScanRequest) error {
	switch {
	case len(req.Agents) > maxShadowPublishAgents:
		return shadowPublishLimitError("agents", len(req.Agents), maxShadowPublishAgents)
	case len(req.ScannedRepositories) > maxShadowPublishRepositories:
		return shadowPublishLimitError("scanned repositories", len(req.ScannedRepositories), maxShadowPublishRepositories)
	case len(req.FailedRepositories) > maxShadowPublishRepositories:
		return shadowPublishLimitError("repositories that could not be scanned", len(req.FailedRepositories),
			maxShadowPublishRepositories)
	}
	for i := range req.Agents {
		if n := len(req.Agents[i].Evidence); n > maxShadowPublishEvidence {
			return shadowPublishEvidenceError(shadowAgentLabel(i, req.Agents[i].ExternalID), n)
		}
	}
	return nil
}

// shadowPublishFindings checks every published agent and turns them into
// findings for toShadowApply, which applies the same retention rules as a
// cloud scan. An invalid agent fails the whole publish. Each agent's
// repository must be one of scanned, the results' normalised scanned
// repositories: the scan command publishes agents only from the repositories
// it scanned, and an agent filed under any other name would stay listed under
// a repository the connection does not have.
func shadowPublishFindings(
	provider, org string, opts models.ShadowScanOptions, agents []models.PublishShadowScanAgent, scanned []string,
) (*sa.Result, error) {
	out := &sa.Result{Findings: make([]*sa.Finding, 0, len(agents))}
	seen := make(map[string]bool, len(agents))
	isScanned := make(map[string]bool, len(scanned))
	for _, r := range scanned {
		isScanned[r] = true
	}
	for i := range agents {
		a := &agents[i]
		label := shadowAgentLabel(i, a.ExternalID)
		if strings.TrimSpace(a.ExternalID) == "" {
			return nil, fmt.Errorf("%w: %s has no externalId", utils.ErrInvalidInput, label)
		}
		// The key the agent is stored under (toShadowApply keeps 1024 runes).
		key := sa.Truncate(a.ExternalID, 1024)
		if seen[key] {
			return nil, fmt.Errorf("%w: %s repeats an externalId published earlier", utils.ErrInvalidInput, label)
		}
		seen[key] = true
		if strings.TrimSpace(a.Repository) == "" {
			return nil, fmt.Errorf("%w: %s has no repository", utils.ErrInvalidInput, label)
		}
		if !isScanned[sa.NormaliseScope(provider, org, a.Repository)] {
			return nil, fmt.Errorf("%w: %s is in repository %q, which these results do not list as scanned",
				utils.ErrInvalidInput, label, sa.Truncate(a.Repository, 100))
		}
		if len(a.Evidence) == 0 {
			return nil, fmt.Errorf("%w: %s has no evidence", utils.ErrInvalidInput, label)
		}
		if err := checkShadowReviewedBy(a.Attributes, opts); err != nil {
			return nil, fmt.Errorf("%w: %s %s", utils.ErrInvalidInput, label, err.Error())
		}
		f := &sa.Finding{
			Kind: models.ShadowKindCodeAgent, ExternalID: a.ExternalID, DisplayName: a.Name, Scope: a.Repository,
			Attributes: shadowPublishAttributes(a.Attributes),
		}
		for _, e := range a.Evidence {
			d, ok := sa.Def(e.Code)
			if !ok || d.Provider != provider {
				return nil, fmt.Errorf("%w: %s has evidence code %q, which is not a %s evidence code",
					utils.ErrInvalidInput, label, sa.Truncate(e.Code, 100), provider)
			}
			f.Signals = append(f.Signals, sa.Signal{Code: d.Code, Source: e.Source, Observed: e.Observed})
		}
		out.Findings = append(out.Findings, f)
	}
	return out, nil
}

// checkShadowReviewedBy requires who confirmed the agent, and AI review only
// when the scan was created with it.
func checkShadowReviewedBy(attrs map[string]any, opts models.ShadowScanOptions) error {
	v, _ := attrs["reviewedBy"].(string)
	switch v {
	case shadowReviewedByRules:
		return nil
	case shadowReviewedByAIReview:
		if !opts.AIReview {
			return errors.New("was confirmed by AI review, but the scan was created without AI review")
		}
		return nil
	default:
		return errors.New("needs attributes.reviewedBy: rules or ai_review")
	}
}

// shadowPublishAttributes copies the attributes in the typed forms the cloud
// connectors store, which SanitizeFindingAttributes then applies the allow-list and
// limits to. Attributes decoded from JSON arrive as []any and map[string]any:
// tools become []sa.ToolRef ({type, name}), mcpServers []sa.MCPServerRef
// ({label, origin}), any other list of strings []string and any object of
// strings map[string]string (labels). A value of another shape is dropped.
// The repository URL is reduced to its scheme, host and path.
func shadowPublishAttributes(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if typed, ok := shadowPublishAttributeValue(k, v); ok {
			out[k] = typed
		}
	}
	if raw, ok := out["repositoryUrl"].(string); ok {
		if u := sa.RepositoryURL(raw); u != "" {
			out["repositoryUrl"] = u
		} else {
			delete(out, "repositoryUrl")
		}
	}
	return out
}

// shadowPublishAttributeValue converts one decoded JSON attribute value, and
// reports false for a list or object of the wrong shape.
func shadowPublishAttributeValue(key string, v any) (any, bool) {
	switch x := v.(type) {
	case []any:
		switch key {
		case "tools":
			tools := make([]sa.ToolRef, 0, len(x))
			for _, e := range x {
				fields, ok := shadowStringFields(e, "type", "name")
				if !ok {
					return nil, false
				}
				tools = append(tools, sa.ToolRef{Type: fields["type"], Name: fields["name"]})
			}
			return tools, true
		case "mcpServers":
			servers := make([]sa.MCPServerRef, 0, len(x))
			for _, e := range x {
				fields, ok := shadowStringFields(e, "label", "origin")
				if !ok {
					return nil, false
				}
				servers = append(servers, sa.MCPServerRef{Label: fields["label"], Origin: fields["origin"]})
			}
			return servers, true
		case "skills", "protocolType":
			list := make([]string, 0, len(x))
			for _, e := range x {
				str, ok := e.(string)
				if !ok {
					return nil, false
				}
				list = append(list, str)
			}
			return list, true
		default:
			return nil, false
		}
	case map[string]any:
		if key != "labels" {
			return nil, false
		}
		m := make(map[string]string, len(x))
		for mk, mv := range x {
			str, ok := mv.(string)
			if !ok {
				return nil, false
			}
			m[mk] = str
		}
		return m, true
	default:
		return v, true
	}
}

// shadowStringFields reads the named fields of a decoded JSON object. Each
// must be a string when present; other fields are ignored.
func shadowStringFields(v any, names ...string) (map[string]string, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	out := make(map[string]string, len(names))
	for _, n := range names {
		raw, present := obj[n]
		if !present || raw == nil {
			continue
		}
		str, ok := raw.(string)
		if !ok {
			return nil, false
		}
		out[n] = str
	}
	return out, true
}

func shadowAgentLabel(i int, externalID string) string {
	if id := strings.TrimSpace(externalID); id != "" {
		return fmt.Sprintf("agent %d (%q)", i, sa.Truncate(id, 100))
	}
	return fmt.Sprintf("agent %d", i)
}

// normaliseShadowRepos normalises repository names like finding scopes,
// dropping empty and repeated ones.
func normaliseShadowRepos(provider, org string, names []string) []string {
	out := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		n = sa.NormaliseScope(provider, org, n)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

func normaliseShadowFailedRepos(
	provider, org string, repos []models.PublishShadowScanFailedRepository,
) []models.ShadowScanFailedRepository {
	out := make([]models.ShadowScanFailedRepository, 0, len(repos))
	seen := map[string]bool{}
	for _, r := range repos {
		n := sa.NormaliseScope(provider, org, r.Name)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, models.ShadowScanFailedRepository{Name: n, Message: sa.ScrubText(r.Reason)})
	}
	return out
}

// shadowPublishCoverage decides which agents a publish may mark as gone.
// The listing is complete when the command listed every repository. The
// unfinished scopes are the failed repositories and, for GitHub, the
// configured repositories the command did not report as scanned: their
// agents keep their presence.
func shadowPublishCoverage(
	c *models.ShadowConnection, listed bool, scanned []string, failed []models.ShadowScanFailedRepository,
) (bool, []string) {
	scannedSet := make(map[string]bool, len(scanned))
	for _, n := range scanned {
		scannedSet[n] = true
	}
	unfinished := make([]string, 0, len(failed))
	seen := map[string]bool{}
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			unfinished = append(unfinished, n)
		}
	}
	for _, f := range failed {
		add(f.Name)
	}
	if c.Provider == models.ShadowProviderGitHub && !c.Config.AllRepositories {
		for _, r := range c.Config.Repositories {
			if n := sa.NormaliseScope(c.Provider, c.Config.Organization, r); n != "" && !scannedSet[n] {
				add(n)
			}
		}
	}
	return listed, unfinished
}

// shadowPublishOutcome is the connection's result and the scan's status:
// failed when every repository failed, partial when some failed or the
// listing was not complete (no agent was marked gone), succeeded otherwise.
// A note says how many listed repositories the scan left out (a narrower
// scan is the user's choice, so it alone keeps the scan succeeded).
func shadowPublishOutcome(
	c *models.ShadowConnection, scanned []string, failed []models.ShadowScanFailedRepository, complete bool,
) (models.ShadowScanConnectionResult, string) {
	res := models.ShadowScanConnectionResult{
		ConnectionID: c.ID.String(), ConnectionName: c.Name, Provider: c.Provider,
		Outcome: shadowConnectionOK, Calls: []models.ShadowScanCallResult{},
		ScannedRepositories: scanned, FailedRepositories: failed,
	}
	leftOut := shadowListedNotScanned(c, scanned, failed)
	if len(failed) > 0 && len(scanned) == 0 {
		res.Outcome = shadowConnectionFailed
		res.Message = strings.Join(append([]string{
			sa.Plural(len(failed), "repository", "repositories") + " could not be scanned",
		}, leftOut...), "; ")
		return res, models.ShadowScanFailed
	}
	var notes []string
	if len(failed) > 0 {
		notes = append(notes, fmt.Sprintf("%d of %d repositories could not be scanned", len(failed), len(failed)+len(scanned)))
	}
	if !complete {
		notes = append(notes, "could not list every repository; no agents were marked gone")
	}
	if len(notes) == 0 {
		res.Message = strings.Join(leftOut, "; ")
		return res, models.ShadowScanSucceeded
	}
	res.Outcome, res.Message = shadowConnectionPartial, strings.Join(append(notes, leftOut...), "; ")
	return res, models.ShadowScanPartial
}

// shadowListedNotScanned is a note, or none, on the repositories a GitHub
// connection lists that the scan neither scanned nor failed (the command
// was run on fewer). Their agents are kept (see shadowPublishCoverage). A
// connection of every repository lists none.
func shadowListedNotScanned(
	c *models.ShadowConnection, scanned []string, failed []models.ShadowScanFailedRepository,
) []string {
	if c.Provider != models.ShadowProviderGitHub || c.Config.AllRepositories {
		return nil
	}
	reported := make(map[string]bool, len(scanned)+len(failed))
	for _, n := range scanned {
		reported[n] = true
	}
	for _, f := range failed {
		reported[f.Name] = true
	}
	listed := map[string]bool{}
	left := 0
	for _, r := range c.Config.Repositories {
		n := sa.NormaliseScope(c.Provider, c.Config.Organization, r)
		if n == "" || listed[n] {
			continue
		}
		listed[n] = true
		if !reported[n] {
			left++
		}
	}
	if left == 0 {
		return nil
	}
	if left == 1 {
		return []string{fmt.Sprintf("1 of %d listed repositories was not in this scan; its agents were kept", len(listed))}
	}
	return []string{fmt.Sprintf("%d of %d listed repositories were not in this scan; their agents were kept",
		left, len(listed))}
}
