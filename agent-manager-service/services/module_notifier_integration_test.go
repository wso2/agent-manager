//go:build integration

//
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
//

package services

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/vault/vaulttest"
)

// With one database connection, a notification sent inside the caller's transaction finds its
// channels through that transaction: a lookup on another connection would wait for the one the
// transaction holds.
func TestModuleNotifier_ResolvesChannelsInTheCallersTransaction(t *testing.T) {
	gdb := db.GetDB()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ou := uuid.NewString()
	repo := repositories.NewEventRepository(gdb, repositories.NewSecretStore(vaulttest.Local(t)))
	require.NoError(t, repo.CreateDestination(ctx, &models.EventDestination{
		OUID: ou, Handle: "finance-slack", Name: "finance-slack", Kind: models.DestinationKindNotify,
		Config:       json.RawMessage(`{"service":"slack"}`),
		Availability: models.DestinationAvailableOrg, Projects: []string{},
	}))
	sqlDB, err := gdb.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.SetMaxOpenConns(0) })
	notifier := NewModuleNotifier(func(d *gorm.DB) repositories.EventRepository {
		return repositories.NewEventRepository(d, nil)
	}, repositories.NewEventOutboxRepository, gdb)

	err = gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return notifier.Notify(ctx, tx, notifyv1.Notification{
			OrgID: ou, Channels: []string{"finance-slack"}, Type: "ai-gateway.budget.threshold_crossed",
			ID: "notifier-test-" + uuid.NewString(),
		})
	})

	require.NoError(t, err)
	var queued int64
	require.NoError(t, gdb.Raw(`SELECT COUNT(*) FROM event_outbox WHERE org_id = ?`, ou).Scan(&queued).Error)
	assert.EqualValues(t, 1, queued)
}
