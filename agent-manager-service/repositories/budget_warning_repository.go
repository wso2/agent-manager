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

package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// BudgetWarningRepository reads and writes inside the transaction of a budget usage write, for
// the warnings that write raises. Every method takes that transaction as tx.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/budget_warning_repository_mock.go . BudgetWarningRepository:BudgetWarningRepositoryMock
type BudgetWarningRepository interface {
	// BudgetByID returns the organization's budget with that ID, or utils.ErrBudgetNotFound when
	// it is gone.
	BudgetByID(ctx context.Context, tx *gorm.DB, ouID string, id uuid.UUID) (*models.Budget, error)
	// QueueDeliveries records, in tx, a pending delivery of e to each event destination of the
	// organization that channels name and that may be used for project (models.BudgetChannelUsable;
	// "" when the warning belongs to no single project). The destinations are locked until tx
	// ends, so none is deleted between the check and the insert. A name that matches no
	// destination is skipped; a repeated event ID, the same warning, queues nothing more. It
	// returns how many destinations it queued the event for and the names of those it skipped
	// because they may not be used for project.
	QueueDeliveries(ctx context.Context, tx *gorm.DB, ouID, project string, channels []string, e events.Event) (queued int, notUsable []string, err error)
}

type budgetWarningRepository struct{}

// NewBudgetWarningRepository creates a BudgetWarningRepository.
func NewBudgetWarningRepository() BudgetWarningRepository { return &budgetWarningRepository{} }

func (r *budgetWarningRepository) BudgetByID(ctx context.Context, tx *gorm.DB, ouID string, id uuid.UUID) (*models.Budget, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	var row budgetRow
	err := tx.WithContext(ctx).Where("ou_id = ? AND id = ?", ouID, id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrBudgetNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get budget %s: %w", id, err)
	}
	b := row.budget()
	return &b, nil
}

func (r *budgetWarningRepository) QueueDeliveries(ctx context.Context, tx *gorm.DB, ouID, project string, channels []string, e events.Event) (int, []string, error) {
	if ouID == "" {
		return 0, nil, errNoOrganization
	}
	if e.OrgID != ouID {
		return 0, nil, errors.New("warning organization does not match its budget")
	}
	if len(channels) == 0 {
		return 0, nil, nil
	}
	var destinations []models.EventDestination
	if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "KEY SHARE"}).
		Where("ou_id = ? AND name IN ?", ouID, channels).Order("id").Find(&destinations).Error; err != nil {
		return 0, nil, fmt.Errorf("failed to read notification channels: %w", err)
	}
	payload, err := json.Marshal(e)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to encode budget warning: %w", err)
	}
	deliveries := &eventRepository{db: tx}
	queued := 0
	var notUsable []string
	for i := range destinations {
		d := &destinations[i]
		if !models.BudgetChannelUsable(d, project) {
			notUsable = append(notUsable, d.Name)
			continue
		}
		delivery := &models.EventDelivery{
			OUID: ouID, DestinationID: d.ID, SubscriptionIDs: []string{},
			SourceEventID: e.ID, Payload: payload,
			EventID: e.ID, EventType: e.Name(), EventScope: string(e.Scope),
			Status: models.EventDeliveryPending,
		}
		if err := deliveries.RecordQueuedDelivery(ctx, delivery); err != nil {
			return 0, nil, fmt.Errorf("failed to queue budget warning delivery: %w", err)
		}
		queued++
	}
	return queued, notUsable, nil
}
