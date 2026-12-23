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

package gwmodels

import (
	"time"

	"github.com/google/uuid"
)

// ImportedBudgetCopy is one gateway's copy of a budget the gateways made: the revision it last
// pushed, and when it removed the budget (nil while it still has it).
type ImportedBudgetCopy struct {
	BudgetID  uuid.UUID  `gorm:"column:budget_id;primaryKey"`
	GatewayID uuid.UUID  `gorm:"column:gateway_id;primaryKey"`
	OrgID     string     `gorm:"column:org_id"`
	DPID      string     `gorm:"column:dpid"`
	Revision  int64      `gorm:"column:revision"`
	RemovedAt *time.Time `gorm:"column:removed_at"`
	CreatedAt time.Time  `gorm:"column:created_at"`
	UpdatedAt time.Time  `gorm:"column:updated_at"`
}

// TableName returns the table name for the ImportedBudgetCopy model
func (ImportedBudgetCopy) TableName() string { return "mod_ai_gateway_imported_budgets" }

// RefusedBudget records a gateway whose budget of a name was refused because a console budget holds it. ClearedAt is
// when the gateway deleted that budget, or nil.
type RefusedBudget struct {
	OrgID     string     `gorm:"column:org_id;primaryKey"`
	GatewayID uuid.UUID  `gorm:"column:gateway_id;primaryKey"`
	Name      string     `gorm:"column:name;primaryKey"`
	CreatedAt time.Time  `gorm:"column:created_at"`
	ClearedAt *time.Time `gorm:"column:cleared_at"`
}

// TableName returns the table name for the RefusedBudget model
func (RefusedBudget) TableName() string { return "mod_ai_gateway_import_refused_budgets" }

// BudgetOrigin says who created a budget.
type BudgetOrigin string

const (
	// BudgetOriginControlPlane budgets are created and managed in the control plane.
	BudgetOriginControlPlane BudgetOrigin = "control_plane"
	// BudgetOriginGateway budgets were created by a gateway through its own API.
	BudgetOriginGateway BudgetOrigin = "gateway_api"
)

// Budget is a spend limit on LLM traffic, named by the budget name (unique in the
// organization). Configuration is the control-plane model, as LLMProviderConfig is for a
// provider: the spec of the Budget kind, which is built from it when it is sent out. The
// repository maps it to a column per field. Key is what gateways count its spend under:
// the repository makes it when the budget is created, and it never changes.
type Budget struct {
	ID            uuid.UUID
	OrgID         string
	Name          string
	Key           string
	Origin        BudgetOrigin
	Configuration BudgetConfig
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time

	// The organization's handle, from the core; the repository fills it in after reading.
	OrgName string
}

// BudgetConfig is a budget's settings, with defaults filled in: the
// spec of the Budget kind.
type BudgetConfig struct {
	DisplayName string            `json:"displayName,omitempty"`
	Description *string           `json:"description,omitempty"`
	Status      string            `json:"status"`
	Limit       BudgetLimit       `json:"limit"`
	Filters     []BudgetFilter    `json:"filters"`
	Exemptions  []BudgetExemption `json:"exemptions"`
	Warnings    *BudgetWarnings   `json:"warnings,omitempty"`
	// Labels are the kind's metadata.labels, kept with the spec: one-word labels to
	// organize and find budgets. Not in the spec's JSON and never sent to gateways.
	Labels []string `json:"-"`
}

// BudgetLimit is how much may be spent per period, what happens when it is used up, and
// what gets its own limit.
type BudgetLimit struct {
	Amount  string `json:"amount"`
	Period  string `json:"period"`
	Action  string `json:"action"`
	BlockAt *int32 `json:"blockAt,omitempty"`
	// SplitBy gives each value of a type its own limit; nil: one shared limit for all
	// matching usage.
	SplitBy *BudgetSplit `json:"splitBy,omitempty"`
}

// BudgetSplit is what a budget gives a separate limit to: each LLM provider, project,
// agent, API key, or value of an attribute expression.
type BudgetSplit struct {
	Type       string  `json:"type"`
	Expression *string `json:"expression,omitempty"`
}

// BudgetFilter selects the usage a budget counts; filters combine with AND, and none
// counts all LLM usage.
type BudgetFilter struct {
	Type string  `json:"type"`
	ID   *string `json:"id,omitempty"`
	// Project is an agent filter's project (agent names are unique only per project).
	Project    *string `json:"project,omitempty"`
	Expression *string `json:"expression,omitempty"`
}

// BudgetExemption is traffic a budget neither counts nor blocks.
type BudgetExemption struct {
	Type       string  `json:"type"`
	ID         *string `json:"id,omitempty"`
	Project    *string `json:"project,omitempty"`
	Expression *string `json:"expression,omitempty"`
}

// BudgetWarnings is when, and to which notification channels, a budget warns.
type BudgetWarnings struct {
	Thresholds []int32 `json:"thresholds"`
	// Channels are notification channel handles, as in the kind.
	Channels []string `json:"channels"`
}

// KindBudget is the Budget kind. Budgets are not artifacts: they are not deployed.
const KindBudget = "Budget"

// BudgetFilterLLMProvider is the type of a budget filter, split or exemption that names
// an LLM provider.
const BudgetFilterLLMProvider = "llmProvider"

// BudgetAPIVersion is the apiVersion of the control plane's Budget document, which pipelines
// keep in files. ACP stores only its spec, as BudgetConfig.
const BudgetAPIVersion = "acp.choreolabs.com/v1"

// GatewayBudgetAPIVersion is the apiVersion of a gateway's Budget kind.
const GatewayBudgetAPIVersion = "gateway.choreolabs.com/v1"

// GatewayBudget is a budget as a gateway's Budget kind.
type GatewayBudget struct {
	APIVersion string             `json:"apiVersion" yaml:"apiVersion"`
	Kind       string             `json:"kind" yaml:"kind"`
	Metadata   BudgetKindMetadata `json:"metadata" yaml:"metadata"`
	Spec       GatewayBudgetSpec  `json:"spec" yaml:"spec"`
}

// GatewayBudgetSpec is what a gateway enforces. A gateway refuses a field it does not know,
// so the control plane's display name, description and warnings are not here.
type GatewayBudgetSpec struct {
	// BudgetKey is what the gateway counts the budget's spend under.
	BudgetKey  string            `json:"budgetKey,omitempty" yaml:"budgetKey,omitempty"`
	Status     string            `json:"status" yaml:"status"`
	Limit      BudgetLimit       `json:"limit" yaml:"limit"`
	Filters    []BudgetFilter    `json:"filters" yaml:"filters"`
	Exemptions []BudgetExemption `json:"exemptions" yaml:"exemptions"`
}

// BudgetKindMetadata names the budget and, by annotation, its organization.
type BudgetKindMetadata struct {
	Name        string            `json:"name" yaml:"name"`
	Annotations map[string]string `json:"annotations,omitempty" yaml:"annotations,omitempty"`
	Labels      []string          `json:"labels,omitempty" yaml:"labels,omitempty"`
}

// BudgetGatewayPayload is a budget as a gateway gets it, in budget.created and
// budget.updated events and from GET /api/internal/v1/budgets. A gateway ignores one whose
// updatedAt is older than its stored copy.
type BudgetGatewayPayload struct {
	BudgetID  string        `json:"budgetId"`
	UpdatedAt time.Time     `json:"updatedAt"`
	Budget    GatewayBudget `json:"budget"`
}

// BudgetDeletedPayload is the payload of budget.deleted.
type BudgetDeletedPayload struct {
	BudgetID string `json:"budgetId"`
}
