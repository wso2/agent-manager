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
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// kindBudget is the gateway's Budget kind.
const kindBudget = gwmodels.KindBudget

const (
	// importedBudgetCreator is the creator recorded on a budget a gateway made.
	importedBudgetCreator = "gateway-import"
	msgBudgetConsoleName  = "a budget named %q was created in Agent Control Plane; " +
		"rename the gateway's budget to import it"
	msgBudgetKeyTaken = fieldBudgetKey + ": another budget in Agent Control Plane counts under this key"
	// msgBudgetDiffers names a field that says what the budget counts, or its key, where the push differs.
	msgBudgetDiffers = "%s: differs from budget %q in Agent Control Plane"
)

// importedBudget is a pushed Budget as Agent Control Plane stores it.
type importedBudget struct {
	Name   string
	Key    string
	Config gwmodels.BudgetConfig
}

// decodeImportedBudget reads a pushed Budget and checks it as a console budget is checked, so a stored budget always
// reads back. Its key is spec.budgetKey or, left out, the name, as on the gateway.
func decodeImportedBudget(cfg json.RawMessage) (importedBudget, error) {
	var doc gwmodels.GatewayBudget
	if err := json.Unmarshal(cfg, &doc); err != nil {
		return importedBudget{}, newItemError("configuration is not a valid %s", kindBudget)
	}
	name, spec := doc.Metadata.Name, doc.Spec
	if !budgetNamePattern.MatchString(name) {
		return importedBudget{}, budgetItemError(invalidBudget("metadata.name", msgName))
	}
	key := spec.BudgetKey
	if key == "" {
		key = name
	}
	if !budgetKeyPattern.MatchString(key) {
		return importedBudget{}, budgetItemError(invalidBudget(fieldBudgetKey, msgKey))
	}
	req := budgetRequest{
		Name: name, Limit: apiBudgetLimit(spec.Limit), Filters: make([]apiv1.BudgetFilter, 0, len(spec.Filters)),
		Exemptions: make([]apiv1.BudgetExemption, 0, len(spec.Exemptions)), Labels: doc.Metadata.Labels,
	}
	if spec.Status != "" {
		req.Status = &spec.Status
	}
	for _, f := range spec.Filters {
		req.Filters = append(req.Filters,
			apiv1.BudgetFilter{Type: f.Type, Id: f.ID, Project: f.Project, Expression: f.Expression})
	}
	for _, e := range spec.Exemptions {
		req.Exemptions = append(req.Exemptions,
			apiv1.BudgetExemption{Type: e.Type, Id: e.ID, Project: e.Project, Expression: e.Expression})
	}
	// No display name, description or warnings: the gateway has none, so they take their defaults.
	normalized, err := normalizeBudget(req)
	if err != nil {
		return importedBudget{}, budgetItemError(err)
	}
	return importedBudget{Name: name, Key: key, Config: *normalized}, nil
}

func apiBudgetLimit(l gwmodels.BudgetLimit) apiv1.BudgetLimit {
	out := apiv1.BudgetLimit{Amount: l.Amount, Period: l.Period, Action: l.Action, BlockAt: l.BlockAt}
	if l.SplitBy != nil {
		out.SplitBy = &apiv1.BudgetSplit{Type: l.SplitBy.Type, Expression: l.SplitBy.Expression}
	}
	return out
}

// budgetItemError is a budget check's refusal as an item error: the field and the check's fixed message, which never
// quotes a value.
func budgetItemError(err error) error {
	var be *BudgetError
	if !errors.As(err, &be) {
		return err
	}
	return newItemError("%s: %s", be.Field, be.Message)
}

// budgetImporter keeps the budgets gateways made as budgets of origin gateway_api: one per name however many gateways
// have it, with each gateway's copy beside it. They are never sent to a gateway.
type budgetImporter struct {
	svc *ArtifactImportService
}

func (i *budgetImporter) kind() string { return kindBudget }

// unchanged is always false: the pre-read holds no budgets, so apply compares the revisions itself.
func (i *budgetImporter) unchanged(context.Context, importInput) (string, bool) { return "", false }

// apply creates the budget, or records this gateway's copy of the one of its name, in one transaction.
func (i *budgetImporter) apply(ctx context.Context, in importInput) importOutcome {
	pushed, err := decodeImportedBudget(in.Config)
	if err != nil {
		return importOutcome{Err: err}
	}
	var id string
	var console bool
	err = i.svc.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		id, console, err = i.write(ctx, tx, in, pushed)
		return err
	})
	if err != nil {
		return importOutcome{Err: err}
	}
	if console {
		// Reported after the commit, so the refusal stays recorded.
		return importOutcome{Err: newItemError(msgBudgetConsoleName, pushed.Name)}
	}
	return importOutcome{ID: id}
}

// write creates the budget or records this gateway's copy of it, and returns its id. The bool reports a name a console
// budget holds; the gateway's refusal is then recorded.
func (i *budgetImporter) write(
	ctx context.Context, tx *gorm.DB, in importInput, pushed importedBudget,
) (string, bool, error) {
	s := i.svc
	for joining := false; ; joining = true {
		stored, err := s.budgets.GetForUpdate(ctx, tx, in.OUID, pushed.Name)
		switch {
		case errors.Is(err, gwerr.ErrBudgetNotFound):
			id, err := i.create(ctx, tx, in, pushed)
			// Another gateway created it after the read: read it again and join it.
			if !joining && errors.Is(err, gwerr.ErrBudgetAlreadyExists) {
				continue
			}
			return id, false, err
		case err != nil:
			return "", false, fmt.Errorf("failed to read budget %q: %w", pushed.Name, err)
		case stored.Origin != gwmodels.BudgetOriginGateway:
			if err := s.imports.RefuseBudget(ctx, tx, in.OUID, in.Gateway.UUID, pushed.Name); err != nil {
				return "", false, fmt.Errorf("failed to record the refusal of budget %q: %w", pushed.Name, err)
			}
			return "", true, nil
		default:
			id, err := i.join(ctx, tx, in, pushed, stored)
			return id, false, err
		}
	}
}

// create stores the pushed budget with this gateway's copy. A name another budget took meanwhile is
// gwerr.ErrBudgetAlreadyExists; a key another budget holds fails the item.
func (i *budgetImporter) create(
	ctx context.Context, tx *gorm.DB, in importInput, pushed importedBudget,
) (string, error) {
	b := &gwmodels.Budget{
		OrgID: in.OUID, Name: pushed.Name, Key: pushed.Key, Configuration: pushed.Config, CreatedBy: importedBudgetCreator,
	}
	if err := i.svc.budgets.CreateFromGateway(ctx, tx, b); err != nil {
		// A key clash also unwraps to ErrBudgetAlreadyExists, so it is told apart first.
		var keyTaken *gwrepo.BudgetKeyTakenError
		if errors.As(err, &keyTaken) {
			return "", newItemError(msgBudgetKeyTaken)
		}
		return "", err
	}
	if err := i.hold(ctx, tx, in, b.ID); err != nil {
		return "", err
	}
	return b.ID.String(), nil
}

// join records this gateway's copy of a budget the gateways share. The copy must count the same traffic under the same
// key. The newest revision among the gateways that still have it sets the gateway's fields; the rest are Agent Control
// Plane's.
func (i *budgetImporter) join(
	ctx context.Context, tx *gorm.DB, in importInput, pushed importedBudget, stored *gwmodels.Budget,
) (string, error) {
	s := i.svc
	id := stored.ID.String()
	byBudget, err := s.imports.BudgetCopies(ctx, tx, in.OUID, []uuid.UUID{stored.ID})
	if err != nil {
		return "", fmt.Errorf("failed to read the copies of budget %q: %w", pushed.Name, err)
	}
	own, newest := budgetCopyRevisions(byBudget[stored.ID], in.Gateway.UUID)
	// What the gateway pushed before, or removed since, already stands: a reconnect writes nothing.
	if own != nil && in.Revision <= own.Revision {
		return id, nil
	}
	if field := differingBudgetField(stored, pushed); field != "" {
		return "", newItemError(msgBudgetDiffers, field, pushed.Name)
	}
	if err := i.hold(ctx, tx, in, stored.ID); err != nil {
		return "", err
	}
	if in.Revision <= newest {
		return id, nil
	}
	cfg, next := &stored.Configuration, pushed.Config
	cfg.Status, cfg.Exemptions, cfg.Labels = next.Status, next.Exemptions, next.Labels
	cfg.Limit.Amount, cfg.Limit.Action, cfg.Limit.BlockAt = next.Limit.Amount, next.Limit.Action, next.Limit.BlockAt
	if err := s.budgets.UpdateInTx(ctx, tx, stored); err != nil {
		return "", fmt.Errorf("failed to update budget %q: %w", pushed.Name, err)
	}
	return id, nil
}

// budgetCopyRevisions returns the gateway's own copy, or nil, and the newest revision among the other gateways that
// still have the budget.
func budgetCopyRevisions(
	copies []gwmodels.ImportedBudgetCopy, gatewayID uuid.UUID,
) (*gwmodels.ImportedBudgetCopy, int64) {
	var own *gwmodels.ImportedBudgetCopy
	var newest int64
	for i := range copies {
		switch c := &copies[i]; {
		case c.GatewayID == gatewayID:
			own = c
		case c.RemovedAt == nil && c.Revision > newest:
			newest = c.Revision
		}
	}
	return own, newest
}

// differingBudgetField is the first field that says what the budget counts, or under which key, where the push
// differs from the stored budget; "" when none does.
func differingBudgetField(stored *gwmodels.Budget, pushed importedBudget) string {
	have, got := stored.Configuration, pushed.Config
	switch {
	case stored.Key != pushed.Key:
		return fieldBudgetKey
	case have.Limit.Period != got.Limit.Period:
		return "spec.limit.period"
	case !reflect.DeepEqual(have.Limit.SplitBy, got.Limit.SplitBy):
		return "spec.limit.splitBy"
	case !sameBudgetFilters(have.Filters, got.Filters):
		return "spec.filters"
	}
	return ""
}

// hold records this gateway's copy of the budget at the push's revision. A refusal of the name, left from a console
// budget that has since gone, no longer applies.
func (i *budgetImporter) hold(ctx context.Context, tx *gorm.DB, in importInput, budgetID uuid.UUID) error {
	s := i.svc
	err := s.imports.PutBudgetCopy(ctx, tx, gwmodels.ImportedBudgetCopy{
		BudgetID: budgetID, GatewayID: in.Gateway.UUID, OrgID: in.OUID, DPID: in.DPID, Revision: in.Revision,
	})
	if err != nil {
		return fmt.Errorf("failed to record the copy of budget %q: %w", in.Handle, err)
	}
	if err := s.imports.ClearRefusedBudget(ctx, tx, in.OUID, in.Gateway.UUID, in.Handle); err != nil {
		return fmt.Errorf("failed to clear the refusal of budget %q: %w", in.Handle, err)
	}
	return nil
}

// remove records that the gateway deleted its budget: its copy is marked removed, and the budget stays. A name the
// gateway has no copy of only drops its refusal. Nothing is sent to any gateway.
func (i *budgetImporter) remove(ctx context.Context, in importInput) importOutcome {
	s := i.svc
	var id string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stored, err := s.budgets.GetForUpdate(ctx, tx, in.OUID, in.Handle)
		if err != nil && !errors.Is(err, gwerr.ErrBudgetNotFound) {
			return fmt.Errorf("failed to read budget %q: %w", in.Handle, err)
		}
		if err == nil && stored.Origin == gwmodels.BudgetOriginGateway {
			byBudget, err := s.imports.BudgetCopies(ctx, tx, in.OUID, []uuid.UUID{stored.ID})
			if err != nil {
				return fmt.Errorf("failed to read the copies of budget %q: %w", in.Handle, err)
			}
			if own, _ := budgetCopyRevisions(byBudget[stored.ID], in.Gateway.UUID); own != nil {
				id = stored.ID.String()
				// A removal older than the copy is stale (one without a time is not), and a removed copy keeps the
				// time it was first removed.
				if own.RemovedAt != nil || (in.Revision != 0 && own.Revision > in.Revision) {
					return nil
				}
				_, err := s.imports.RemoveBudgetCopy(ctx, tx, in.OUID, stored.ID, in.Gateway.UUID, time.Now().UTC())
				if err != nil {
					return fmt.Errorf("failed to record the removal of budget %q: %w", in.Handle, err)
				}
				return nil
			}
		}
		if err := s.imports.ClearRefusedBudget(ctx, tx, in.OUID, in.Gateway.UUID, in.Handle); err != nil {
			return fmt.Errorf("failed to clear the refusal of budget %q: %w", in.Handle, err)
		}
		return nil
	})
	if err != nil {
		return importOutcome{Err: err}
	}
	return importOutcome{ID: id}
}
