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

package services

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/modelv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"gorm.io/gorm"
)

// ModelService serves an organization's Models and model endpoints. They need no gateway: serving them is the AI
// Gateway's part, which is asked (modelv1.Check) before an update changes what it serves.
type ModelService interface {
	ListModels(ctx context.Context, ouID string, filter repositories.ModelFilter, limit, offset int32) ([]*models.ModelResponse, int32, error)
	GetModel(ctx context.Context, ouID, handle string) (*models.ModelResponse, error)
	CreateModel(ctx context.Context, ouID string, in repositories.ModelInput) (*models.ModelResponse, error)
	UpdateModel(ctx context.Context, ouID string, in repositories.ModelInput, opts modelv1.Options) (*models.ModelResponse, error)
	DeleteModel(ctx context.Context, ouID, handle string) error

	ListModelEndpoints(ctx context.Context, ouID string, limit, offset int32) ([]*models.ModelEndpointResponse, int32, error)
	GetModelEndpoint(ctx context.Context, ouID, handle string) (*models.ModelEndpointResponse, error)
	CreateModelEndpoint(ctx context.Context, ouID string, in repositories.ModelEndpointInput) (*models.ModelEndpointResponse, error)
	UpdateModelEndpoint(ctx context.Context, ouID string, in repositories.ModelEndpointInput, opts modelv1.Options) (*models.ModelEndpointResponse, error)
	DeleteModelEndpoint(ctx context.Context, ouID, handle string) error
	// CreateModelEndpointTx and UpdateModelEndpointTx check and write an endpoint in tx for a module that manages
	// it. They accept the built-in `openai`, which only a gateway's push may write, and keep in.CreatedBy as given.
	// CreateModelTx and UpdateModelTx check and write a Model in tx for a module that manages it, keeping
	// in.CreatedBy as given. The module that serves Models is not asked: it is the one writing.
	CreateModelTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.ModelInput) (*models.ModelResponse, error)
	UpdateModelTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.ModelInput) (*models.ModelResponse, error)
	CreateModelEndpointTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.ModelEndpointInput) (*models.ModelEndpointResponse, error)
	UpdateModelEndpointTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.ModelEndpointInput) (*models.ModelEndpointResponse, error)
}

type modelService struct {
	models    repositories.ModelRepository
	endpoints repositories.ModelEndpointRepository
	// checker finds the module that serves Models; ok is false while none is on.
	checker func() (modelv1.Checker, bool)
}

// NewModelService returns the Model service over its repositories.
func NewModelService(m repositories.ModelRepository, e repositories.ModelEndpointRepository) ModelService {
	return &modelService{models: m, endpoints: e, checker: func() (modelv1.Checker, bool) {
		return coreext.Lookup[modelv1.Checker](modelv1.Check.ID())
	}}
}

// The Model routers the gateways ship, at the only version a Model may name them by; their v0 takes other params.
// Any other routing policy is accepted at any major version: the policy catalog (for=routing) is what offers them.
var modelRouters = map[string]string{
	"model-round-robin":          "v1",
	"model-weighted-round-robin": "v1",
}

var (
	modelHandlePattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	modelVersionPattern   = regexp.MustCompile(`^v\d+\.\d+$`)
	modelNamePattern      = regexp.MustCompile(`^[a-zA-Z0-9\-_\. ]{1,100}$`)
	modelAliasPattern     = regexp.MustCompile(`^[a-zA-Z0-9\-_]{1,100}$`)
	modelContextPattern   = regexp.MustCompile(`^\/([a-zA-Z0-9_\-\/]*[^\/])?$`)
	routingPolicyPattern  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	routingVersionPattern = regexp.MustCompile(`^v\d+$`)
)

const (
	maxModelDescription     = 512
	maxModelVersion         = 30
	maxModelEndpoints       = 64
	maxModelName            = 256
	maxModelEndpointContext = 200
	maxRoutingPolicyName    = 100
)

var modelInboundFormats = map[string]bool{
	models.ModelInboundOpenAI: true, models.ModelInboundAnthropic: true, models.ModelInboundGemini: true,
}

func invalidModel(format string, args ...any) error {
	return httpx.NewInvalidInputError("Invalid model", fmt.Sprintf(format, args...))
}

func invalidEndpoint(format string, args ...any) error {
	return httpx.NewInvalidInputError("Invalid model endpoint", fmt.Sprintf(format, args...))
}

// checkModel checks a Model's own fields; its providers and endpoints are checked against the organization when it
// is written.
func checkModel(in *repositories.ModelInput) error {
	switch {
	case !modelHandlePattern.MatchString(in.Handle):
		return invalidModel("metadata.name must be lowercase letters, digits and hyphens, at most 63 characters")
	case !modelNamePattern.MatchString(in.DisplayName):
		return invalidModel("spec.displayName must be 1-100 letters, digits, spaces, hyphens, underscores or dots")
	case !modelVersionPattern.MatchString(in.Version) || len(in.Version) > maxModelVersion:
		return invalidModel("spec.version must look like v1.0, at most %d characters", maxModelVersion)
	case in.ModelName == "" || len(in.ModelName) > maxModelName:
		return invalidModel("spec.modelName must be 1-%d characters", maxModelName)
	case utf8.RuneCountInString(in.Description) > maxModelDescription:
		return invalidModel("spec.description is at most %d characters", maxModelDescription)
	case len(in.Endpoints) > maxModelEndpoints:
		return invalidModel("a Model names at most %d endpoints", maxModelEndpoints)
	case len(in.Targets) == 0:
		return invalidModel("a Model needs at least one target")
	}
	if len(in.Endpoints) == 0 {
		in.Endpoints = []string{models.BuiltInModelEndpointHandle}
	}
	seen := map[string]bool{}
	for _, e := range in.Endpoints {
		if seen[e] {
			return invalidModel("spec.endpoints names %q twice", e)
		}
		seen[e] = true
	}
	pairs, names := map[string]bool{}, map[string]bool{}
	for i, t := range in.Targets {
		if strings.TrimSpace(t.Provider) == "" {
			return invalidModel("spec.targets[%d].provider is required", i)
		}
		if t.Name == "" || len(t.Name) > maxModelName {
			return invalidModel("spec.targets[%d].name must be 1-%d characters", i, maxModelName)
		}
		if t.Alias != "" && !modelAliasPattern.MatchString(t.Alias) {
			return invalidModel("spec.targets[%d].alias must be letters, digits, hyphens or underscores", i)
		}
		pair := t.Provider + "/" + t.Name
		if pairs[pair] {
			return invalidModel("spec.targets[%d]: the provider and name pair is already a target", i)
		}
		pairs[pair] = true
		name := models.ModelTargetResponse{Name: t.Name, Alias: t.Alias}.RoutingName()
		if names[name] {
			return invalidModel("spec.targets[%d]: %q already names a target; give one of them an alias", i, name)
		}
		names[name] = true
	}
	if len(in.Targets) > 1 && in.Routing == nil {
		return invalidModel("spec.routing is required when a Model has more than one target")
	}
	if in.Routing != nil {
		name, version := in.Routing.Policy.Name, in.Routing.Policy.Version
		if len(name) > maxRoutingPolicyName || !routingPolicyPattern.MatchString(name) {
			return invalidModel("spec.routing.policy.name must be lowercase letters, digits and hyphens, at most %d characters",
				maxRoutingPolicyName)
		}
		if want, ok := modelRouters[name]; ok && version != want {
			return invalidModel("spec.routing.policy.version must be %s for %s", want, name)
		}
		if !routingVersionPattern.MatchString(version) {
			return invalidModel("spec.routing.policy.version must be a major version such as v1")
		}
		if err := checkRoutingNames(in.Routing.Params, names); err != nil {
			return err
		}
	}
	return nil
}

// checkRoutingNames refuses routing params whose model fields name no target: the gateway would send those
// requests to the first target without saying so.
func checkRoutingNames(params map[string]any, names map[string]bool) error {
	var walk func(v any) error
	walk = func(v any) error {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if k == "model" || k == "defaultModel" || k == "modelName" {
					if name, ok := val.(string); ok && !names[name] {
						return invalidModel("spec.routing.params name %q, which is not a target's alias or name", name)
					}
				}
				if err := walk(val); err != nil {
					return err
				}
			}
		case []any:
			for _, item := range x {
				if err := walk(item); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(map[string]any(params))
}

// normalizeModelContext drops a trailing slash; an empty context is /.
func normalizeModelContext(c string) string {
	c = strings.TrimRight(strings.TrimSpace(c), "/")
	if c == "" {
		return "/"
	}
	return c
}

func checkModelEndpoint(in *repositories.ModelEndpointInput) error {
	if in.Handle == models.BuiltInModelEndpointHandle {
		return invalidEndpoint("%s is the built-in model endpoint's name", models.BuiltInModelEndpointHandle)
	}
	return checkModelEndpointSpec(in)
}

// checkModelEndpointSpec checks an endpoint's fields. Only the built-in endpoint may use the built-in context; its
// gateways may also serve it at another.
func checkModelEndpointSpec(in *repositories.ModelEndpointInput) error {
	builtIn := in.Handle == models.BuiltInModelEndpointHandle
	if in.InboundFormat == "" {
		in.InboundFormat = models.ModelInboundOpenAI
	}
	in.Context = normalizeModelContext(in.Context)
	switch {
	case !modelHandlePattern.MatchString(in.Handle):
		return invalidEndpoint("metadata.name must be lowercase letters, digits and hyphens, at most 63 characters")
	case !modelNamePattern.MatchString(in.DisplayName):
		return invalidEndpoint("spec.displayName must be 1-100 letters, digits, spaces, hyphens, underscores or dots")
	case !modelVersionPattern.MatchString(in.Version) || len(in.Version) > maxModelVersion:
		return invalidEndpoint("spec.version must look like v1.0, at most %d characters", maxModelVersion)
	case utf8.RuneCountInString(in.Description) > maxModelDescription:
		return invalidEndpoint("spec.description is at most %d characters", maxModelDescription)
	case len(in.Context) > maxModelEndpointContext || !modelContextPattern.MatchString(in.Context) || in.Context == "/":
		return invalidEndpoint("spec.context must be a path such as /partners/v1, at most %d characters", maxModelEndpointContext)
	case (in.Context == models.BuiltInModelEndpointContext || strings.HasPrefix(in.Context, models.BuiltInModelEndpointContext+"/")) && !builtIn:
		return invalidEndpoint("spec.context %s and the paths under it are the built-in endpoint's", models.BuiltInModelEndpointContext)
	case !modelInboundFormats[in.InboundFormat]:
		return invalidEndpoint("spec.inboundFormat must be openai, anthropic or gemini")
	}
	return nil
}

func createdBy(ctx context.Context) string {
	if claims := jwtassertion.GetTokenClaims(ctx); claims != nil {
		return claims.Sub
	}
	return ""
}

func page[T any](all []T, limit, offset int32) ([]T, int32) {
	total := int32(len(all))
	start := min(offset, total)
	end := min(start+limit, total)
	return all[start:end], total
}

func (s *modelService) ListModels(ctx context.Context, ouID string, filter repositories.ModelFilter, limit, offset int32) ([]*models.ModelResponse, int32, error) {
	all, err := s.models.List(ctx, ouID, filter)
	if err != nil {
		return nil, 0, err
	}
	out, total := page(all, limit, offset)
	return out, total, nil
}

func (s *modelService) GetModel(ctx context.Context, ouID, handle string) (*models.ModelResponse, error) {
	return s.models.Get(ctx, ouID, handle)
}

func (s *modelService) CreateModel(ctx context.Context, ouID string, in repositories.ModelInput) (*models.ModelResponse, error) {
	if err := checkModel(&in); err != nil {
		return nil, err
	}
	in.CreatedBy = createdBy(ctx)
	return s.models.Create(ctx, ouID, in)
}

// UpdateModel asks the module that serves Models before it saves: a change the gateways the Model is placed on
// cannot serve is refused there, before anything is written.
func (s *modelService) UpdateModel(ctx context.Context, ouID string, in repositories.ModelInput, opts modelv1.Options) (*models.ModelResponse, error) {
	if err := checkModel(&in); err != nil {
		return nil, err
	}
	before, err := s.models.Get(ctx, ouID, in.Handle)
	if err != nil {
		return nil, err
	}
	if checker, ok := s.checker(); ok {
		after, err := s.models.Resolve(ctx, ouID, in)
		if err != nil {
			return nil, err
		}
		after.UUID = before.UUID
		if err := checker.CheckModelUpdate(ctx, before.OrgID, repositories.ModelForModules(before),
			repositories.ModelForModules(after), opts); err != nil {
			return nil, err
		}
	}
	return s.models.Update(ctx, ouID, in)
}

func (s *modelService) DeleteModel(ctx context.Context, ouID, handle string) error {
	return s.models.Delete(ctx, ouID, handle)
}

func (s *modelService) ListModelEndpoints(ctx context.Context, ouID string, limit, offset int32) ([]*models.ModelEndpointResponse, int32, error) {
	all, err := s.endpoints.List(ctx, ouID)
	if err != nil {
		return nil, 0, err
	}
	out, total := page(all, limit, offset)
	return out, total, nil
}

func (s *modelService) GetModelEndpoint(ctx context.Context, ouID, handle string) (*models.ModelEndpointResponse, error) {
	return s.endpoints.Get(ctx, ouID, handle)
}

func (s *modelService) CreateModelEndpoint(ctx context.Context, ouID string, in repositories.ModelEndpointInput) (*models.ModelEndpointResponse, error) {
	if err := checkModelEndpoint(&in); err != nil {
		return nil, err
	}
	in.CreatedBy = createdBy(ctx)
	return s.endpoints.Create(ctx, ouID, in)
}

func (s *modelService) UpdateModelEndpoint(ctx context.Context, ouID string, in repositories.ModelEndpointInput, opts modelv1.Options) (*models.ModelEndpointResponse, error) {
	if in.Handle != models.BuiltInModelEndpointHandle {
		if err := checkModelEndpoint(&in); err != nil {
			return nil, err
		}
	}
	before, err := s.endpoints.Get(ctx, ouID, in.Handle)
	if err != nil {
		return nil, err
	}
	if before.BuiltIn {
		return nil, utils.ErrModelEndpointBuiltIn
	}
	if checker, ok := s.checker(); ok {
		after := *before
		after.DisplayName, after.Description, after.Version = in.DisplayName, in.Description, in.Version
		after.Context, after.InboundFormat = in.Context, in.InboundFormat
		if err := checker.CheckModelEndpointUpdate(ctx, before.OrgID, repositories.ModelEndpointForModules(before),
			repositories.ModelEndpointForModules(&after), opts); err != nil {
			return nil, err
		}
	}
	return s.endpoints.Update(ctx, ouID, in)
}

func (s *modelService) DeleteModelEndpoint(ctx context.Context, ouID, handle string) error {
	return s.endpoints.Delete(ctx, ouID, handle)
}

func (s *modelService) CreateModelEndpointTx(
	ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.ModelEndpointInput,
) (*models.ModelEndpointResponse, error) {
	if err := checkModelEndpointSpec(&in); err != nil {
		return nil, err
	}
	return s.endpoints.CreateTx(ctx, tx, orgID, in)
}

func (s *modelService) UpdateModelEndpointTx(
	ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.ModelEndpointInput,
) (*models.ModelEndpointResponse, error) {
	if err := checkModelEndpointSpec(&in); err != nil {
		return nil, err
	}
	return s.endpoints.UpdateTx(ctx, tx, orgID, in)
}

func (s *modelService) CreateModelTx(
	ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.ModelInput,
) (*models.ModelResponse, error) {
	if err := checkModel(&in); err != nil {
		return nil, err
	}
	return s.models.CreateTx(ctx, tx, orgID, in)
}

func (s *modelService) UpdateModelTx(
	ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.ModelInput,
) (*models.ModelResponse, error) {
	if err := checkModel(&in); err != nil {
		return nil, err
	}
	return s.models.UpdateTx(ctx, tx, orgID, in)
}
