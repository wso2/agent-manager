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
package gwrepo

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// A provider save given the revision its caller read goes ahead only while the stored gateway config still has it, so
// a save built from an earlier read cannot overwrite a newer config. With none it is never refused.
func TestRequireExpectedGatewayConfig(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_txlock=immediate&_time_format=sqlite"
	db, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	module, err := os.ReadFile(filepath.Join("..", "migrations", "sqlite", "001_init.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(module)).Error; err != nil {
		t.Fatal(err)
	}

	stored, missing := uuid.New(), uuid.New()
	now := dbx.Now()
	if err := db.Create(&gwmodels.LLMProviderGateway{ProviderID: stored, OrgID: "org", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	var row gwmodels.LLMProviderGateway
	if err := db.Where("provider_id = ?", stored).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	read, zero, earlier := row.UpdatedAt, time.Time{}, row.UpdatedAt.Add(-time.Second)
	check := func(id uuid.UUID, expected *time.Time) error {
		return db.Transaction(func(tx *gorm.DB) error {
			return requireExpectedGatewayConfig(tx, &gwmodels.LLMProvider{UUID: id, OrgID: "org", ExpectedGatewayConfigUpdatedAt: expected})
		})
	}
	for name, tc := range map[string]struct {
		id       uuid.UUID
		expected *time.Time
		refused  bool
	}{
		"no expectation":              {stored, nil, false},
		"the revision read":           {stored, &read, false},
		"an earlier revision":         {stored, &earlier, true},
		"none read, one stored since": {stored, &zero, true},
		"none read, none stored":      {missing, &zero, false},
		"one read, removed since":     {missing, &read, true},
	} {
		err := check(tc.id, tc.expected)
		if refused := errors.Is(err, gwmodels.ErrGatewayConfigChanged); refused != tc.refused || (err != nil && !refused) {
			t.Errorf("%s: got %v, want refused=%v", name, err, tc.refused)
		}
	}
}
