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
	"slices"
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
	// msgBudgetDeleteToImport ends msgBudgetDiffers when no gateway holds the budget any more.
	msgBudgetDeleteToImport = "; delete it in Agent Control Plane to import this one"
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

// apply creates the budget, or records this gateway's copy of the one of its name, in one transaction. An item error
// commits what was written for it, such as a refusal, before it is reported.
func (i *budgetImporter) apply(ctx context.Context, in importInput) importOutcome {
	pushed, refused := decodeImportedBudget(in.Config)
	var ie *itemError
	if refused != nil && !errors.As(refused, &ie) {
		return importOutcome{Err: refused}
	}
	var out importOutcome
	err := i.svc.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if refused != nil {
			// A copy of a version Agent Control Plane can't keep stops counting, as does a console budget's name.
			out = importOutcome{Err: refused}
			stored, h, err := i.heldBudget(ctx, tx, in, true)
			if err != nil || stored == nil {
				return err
			}
			return i.release(ctx, tx, in, stored.ID, h.own)
		}
		id, err := i.write(ctx, tx, in, pushed)
		if errors.As(err, &ie) {
			out = importOutcome{Err: err}
			return nil
		}
		out = importOutcome{ID: id}
		return err
	})
	if err != nil {
		return importOutcome{Err: err}
	}
	return out
}

// write creates the budget or records this gateway's copy of it, and returns its id. A name a console budget holds is
// refused, and the refusal recorded.
func (i *budgetImporter) write(
	ctx context.Context, tx *gorm.DB, in importInput, pushed importedBudget,
) (string, error) {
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
			return id, err
		case err != nil:
			return "", fmt.Errorf("failed to read budget %q: %w", pushed.Name, err)
		case stored.Origin != gwmodels.BudgetOriginGateway:
			if err := i.refuse(ctx, tx, in); err != nil {
				return "", err
			}
			return "", newItemError(msgBudgetConsoleName, pushed.Name)
		default:
			return i.join(ctx, tx, in, pushed, stored)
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
// key, or this gateway stops holding the budget. The newest copy any gateway still holds sets the gateway's fields;
// the rest are Agent Control Plane's.
func (i *budgetImporter) join(
	ctx context.Context, tx *gorm.DB, in importInput, pushed importedBudget, stored *gwmodels.Budget,
) (string, error) {
	s := i.svc
	id := stored.ID.String()
	h, err := i.holders(ctx, tx, in, stored.ID)
	if err != nil {
		return "", err
	}
	// The version this gateway holds, pushed again on a reconnect, only brings back fields that drifted.
	same := h.own != nil && h.own.RemovedAt == nil && in.Revision == h.own.Revision
	if h.own != nil && in.Revision <= h.own.Revision && !same {
		return id, nil
	}
	if !same {
		if field := differingBudgetField(stored, pushed); field != "" {
			if err := i.release(ctx, tx, in, stored.ID, h.own); err != nil {
				return "", err
			}
			format := msgBudgetDiffers
			if h.others == 0 {
				format += msgBudgetDeleteToImport
			}
			return "", newItemError(format, field, pushed.Name)
		}
		if err := i.hold(ctx, tx, in, stored.ID); err != nil {
			return "", err
		}
	}
	// An equal revision of another held copy keeps the stored fields, so copies never take turns.
	if in.Revision <= h.newest || sameGatewayFields(stored.Configuration, pushed.Config) {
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

// budgetHolders is what a budget's copies say to one gateway's push.
type budgetHolders struct {
	// own is this gateway's copy, or nil.
	own *gwmodels.ImportedBudgetCopy
	// others is how many other gateways still hold the budget, and newest the newest revision among them.
	others int
	newest int64
}

// holders reads the budget's copies, in tx, as the pushing gateway sees them.
func (i *budgetImporter) holders(
	ctx context.Context, tx *gorm.DB, in importInput, budgetID uuid.UUID,
) (budgetHolders, error) {
	byBudget, err := i.svc.imports.BudgetCopies(ctx, tx, in.OUID, []uuid.UUID{budgetID})
	if err != nil {
		return budgetHolders{}, fmt.Errorf("failed to read the copies of budget %q: %w", in.Handle, err)
	}
	var h budgetHolders
	copies := byBudget[budgetID]
	for n := range copies {
		switch c := &copies[n]; {
		case c.GatewayID == in.Gateway.UUID:
			h.own = c
		case c.RemovedAt == nil:
			h.others++
			h.newest = max(h.newest, c.Revision)
		}
	}
	return h, nil
}

// sameGatewayFields reports whether two budgets agree on the fields a gateway sets; a list left out equals an empty
// one.
func sameGatewayFields(a, b gwmodels.BudgetConfig) bool {
	return a.Status == b.Status && a.Limit.Amount == b.Limit.Amount && a.Limit.Action == b.Limit.Action &&
		reflect.DeepEqual(a.Limit.BlockAt, b.Limit.BlockAt) && slices.Equal(a.Labels, b.Labels) &&
		slices.EqualFunc(a.Exemptions, b.Exemptions, func(x, y gwmodels.BudgetExemption) bool {
			return reflect.DeepEqual(x, y)
		})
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

// release marks this gateway's live copy removed when its push is refused. The copy keeps its revision, so the
// gateway's next version revives it; a push older than the copy is stale (one without a time is not).
func (i *budgetImporter) release(
	ctx context.Context, tx *gorm.DB, in importInput, budgetID uuid.UUID, own *gwmodels.ImportedBudgetCopy,
) error {
	if own == nil || own.RemovedAt != nil || (in.Revision != 0 && own.Revision > in.Revision) {
		return nil
	}
	return i.markRemoved(ctx, tx, in, budgetID, own.Revision)
}

// removeCopy records that the gateway deleted its copy. The copy takes the delete's revision when newer, so a push
// made before the delete but received after it is stale. A removed copy keeps its first time.
func (i *budgetImporter) removeCopy(
	ctx context.Context, tx *gorm.DB, in importInput, budgetID uuid.UUID, own *gwmodels.ImportedBudgetCopy,
) error {
	revision := max(own.Revision, in.Revision)
	if (in.Revision != 0 && own.Revision > in.Revision) || (own.RemovedAt != nil && revision == own.Revision) {
		return nil
	}
	return i.markRemoved(ctx, tx, in, budgetID, revision)
}

// markRemoved marks this gateway's copy removed now, unless it already was, at the revision.
func (i *budgetImporter) markRemoved(
	ctx context.Context, tx *gorm.DB, in importInput, budgetID uuid.UUID, revision int64,
) error {
	_, err := i.svc.imports.RemoveBudgetCopy(ctx, tx, in.OUID, budgetID, in.Gateway.UUID, revision, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("failed to record the removal of budget %q: %w", in.Handle, err)
	}
	return nil
}

// refuse records that the gateway's budget of the item's name was refused for a console budget's, so the gateway's
// reports for the name stop counting toward it.
func (i *budgetImporter) refuse(ctx context.Context, tx *gorm.DB, in importInput) error {
	if err := i.svc.imports.RefuseBudget(ctx, tx, in.OUID, in.Gateway.UUID, in.Handle); err != nil {
		return fmt.Errorf("failed to record the refusal of budget %q: %w", in.Handle, err)
	}
	return nil
}

// heldBudget reads the gateway budget of the item's name, locked, with its copies as this gateway sees them; nil when
// no gateway budget has the name. With refuseConsole, a console budget's name is refused.
func (i *budgetImporter) heldBudget(
	ctx context.Context, tx *gorm.DB, in importInput, refuseConsole bool,
) (*gwmodels.Budget, budgetHolders, error) {
	stored, err := i.svc.budgets.GetForUpdate(ctx, tx, in.OUID, in.Handle)
	if errors.Is(err, gwerr.ErrBudgetNotFound) {
		return nil, budgetHolders{}, nil
	}
	if err != nil {
		return nil, budgetHolders{}, fmt.Errorf("failed to read budget %q: %w", in.Handle, err)
	}
	if stored.Origin != gwmodels.BudgetOriginGateway {
		if refuseConsole {
			return nil, budgetHolders{}, i.refuse(ctx, tx, in)
		}
		return nil, budgetHolders{}, nil
	}
	h, err := i.holders(ctx, tx, in, stored.ID)
	if err != nil {
		return nil, budgetHolders{}, err
	}
	return stored, h, nil
}

// remove records that the gateway deleted its budget: its copy is marked removed, and the budget stays. With no copy,
// a removed one is recorded, so a push received after the delete stays removed. Nothing is sent to any gateway.
func (i *budgetImporter) remove(ctx context.Context, in importInput) importOutcome {
	s := i.svc
	var id string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stored, h, err := i.heldBudget(ctx, tx, in, false)
		if err != nil {
			return err
		}
		if stored != nil {
			id = stored.ID.String()
			if h.own != nil {
				return i.removeCopy(ctx, tx, in, stored.ID, h.own)
			}
			now := time.Now().UTC()
			err := s.imports.PutBudgetCopy(ctx, tx, gwmodels.ImportedBudgetCopy{
				BudgetID: stored.ID, GatewayID: in.Gateway.UUID, OrgID: in.OUID, DPID: in.DPID, Revision: in.Revision,
				RemovedAt: &now,
			})
			if err != nil {
				return fmt.Errorf("failed to record the removal of budget %q: %w", in.Handle, err)
			}
		}
		// A refusal of the name no longer applies once the gateway deleted its budget.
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
