//go:build integration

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
	"context"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/db"
	"github.com/wso2/agent-manager/acp/db/dbtest"
	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
)

func budgetConfig(displayName, amount string) gwmodels.BudgetConfig {
	return gwmodels.BudgetConfig{
		DisplayName: displayName, Status: "active",
		Limit:   gwmodels.BudgetLimit{Amount: amount, Period: "month", Action: "allow"},
		Filters: []gwmodels.BudgetFilter{}, Exemptions: []gwmodels.BudgetExemption{},
	}
}

// coreOwners answers as the core API does outside a request: the handle is the id.
type coreOwners struct{ db *gorm.DB }

func (o coreOwners) GetOrg(ctx context.Context, orgID string) (modkit.Org, error) {
	return modkit.Org{ID: orgID, Handle: orgID}, nil
}

func newBudgetRepo(gdb *gorm.DB) BudgetRepository { return NewBudgetRepository(gdb, coreOwners{gdb}) }

// createBudget stores a control-plane budget named name and returns its ID.
func createBudget(t *testing.T, gdb *gorm.DB, ouID, name string) uuid.UUID {
	t.Helper()
	b := gwmodels.Budget{OrgID: ouID, Configuration: budgetConfig(name, "1000")}
	require.NoError(t, newBudgetRepo(gdb).CreateForControlPlane(context.Background(), &b, name))
	return b.ID
}

func budgetsByName(t *testing.T, repo BudgetRepository, ouID string) map[string]gwmodels.Budget {
	t.Helper()
	rows, err := repo.List(context.Background(), ouID)
	require.NoError(t, err)
	out := map[string]gwmodels.Budget{}
	for _, r := range rows {
		out[r.Name] = r
	}
	return out
}

func keys(m map[string]gwmodels.Budget) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestBudgetRepository_CreateForControlPlane(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)

	b := gwmodels.Budget{
		OrgID: ou, CreatedBy: "alice",
		Configuration: budgetConfig("Org monthly", "5000"),
	}
	require.NoError(t, repo.CreateForControlPlane(ctx, &b, "org-monthly"))
	assert.NotEqual(t, uuid.Nil, b.ID)
	assert.Equal(t, "org-monthly", b.Name)
	assert.False(t, b.CreatedAt.IsZero())

	stored := budgetsByName(t, repo, ou)["org-monthly"]
	assert.Equal(t, b.ID, stored.ID)
	assert.Equal(t, "alice", stored.CreatedBy)
	assert.False(t, stored.CreatedAt.IsZero())
	assert.Equal(t, b.Configuration, stored.Configuration)

	again := gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("x", "1")}
	assert.ErrorIs(t, repo.CreateForControlPlane(ctx, &again, "org-monthly"), gwerr.ErrBudgetAlreadyExists)
	assert.Len(t, budgetsByName(t, repo, ou), 1)
}

func TestBudgetRepository_GetUpdateDelete(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	otherOrg := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)

	b := gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("Team A", "100")}
	require.NoError(t, repo.CreateForControlPlane(ctx, &b, "team-a"))

	got, err := repo.Get(ctx, ou, "team-a")
	require.NoError(t, err)
	assert.Equal(t, b.ID, got.ID)
	assert.Equal(t, "team-a", got.Name)
	assert.Equal(t, "100", got.Configuration.Limit.Amount)
	for _, missing := range []struct{ org, name string }{{ou, "nope"}, {otherOrg, "team-a"}} {
		_, err = repo.Get(ctx, missing.org, missing.name)
		assert.ErrorIs(t, err, gwerr.ErrBudgetNotFound, missing.name)
	}

	got.Configuration.Limit.Amount = "150"
	time.Sleep(10 * time.Millisecond)
	require.NoError(t, repo.Update(ctx, got))
	again, err := repo.Get(ctx, ou, "team-a")
	require.NoError(t, err)
	assert.Equal(t, "150", again.Configuration.Limit.Amount)
	assert.True(t, again.UpdatedAt.After(again.CreatedAt), "updated_at moves")

	assert.ErrorIs(t, repo.Delete(ctx, otherOrg, "team-a"), gwerr.ErrBudgetNotFound)
	require.NoError(t, repo.Delete(ctx, ou, "team-a"))
	_, err = repo.Get(ctx, ou, "team-a")
	assert.ErrorIs(t, err, gwerr.ErrBudgetNotFound)
}

// Reads carry the organization's handle, and a budget belongs to the organization only: a
// gateway's push stores it as the organization's whatever else the gateway's kind names.
func TestBudgetRepository_BudgetsBelongToTheOrganization(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	orgHandle := ou // the core names an organization by its id outside a request
	repo := newBudgetRepo(gdb)

	orgBudget := gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("Org", "5000")}
	require.NoError(t, repo.CreateForControlPlane(ctx, &orgBudget, "org-monthly"))
	all := budgetsByName(t, repo, ou)
	assert.Equal(t, orgHandle, all["org-monthly"].OrgName)
	got, err := repo.Get(ctx, ou, "org-monthly")
	require.NoError(t, err)
	assert.Equal(t, orgHandle, got.OrgName)

	assert.False(t, gdb.Migrator().HasColumn("mod_ai_gateway_budgets", "project_id"), "the table has no owning project")
}

// An import saves every budget or none, and finds names budgets already hold.
func TestBudgetRepository_CreateManyIsAllOrNothing(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)
	createBudget(t, gdb, ou, "existing")

	taken, err := repo.TakenNames(ctx, ou, []string{"team-a", "existing"})
	require.NoError(t, err)
	assert.Equal(t, []string{"existing"}, taken)

	newBudget := func(amount string) *gwmodels.Budget {
		return &gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("x", amount)}
	}
	err = repo.CreateManyForControlPlane(ctx, []*gwmodels.Budget{newBudget("1"), newBudget("2")}, []string{"team-a", "existing"}, nil)
	var nameTaken *BudgetNameTakenError
	require.ErrorAs(t, err, &nameTaken)
	assert.Equal(t, "existing", nameTaken.Name)
	assert.ErrorIs(t, err, gwerr.ErrBudgetAlreadyExists)
	assert.ElementsMatch(t, []string{"existing"}, keys(budgetsByName(t, repo, ou)), "team-a was rolled back")

	require.NoError(t, repo.CreateManyForControlPlane(ctx, []*gwmodels.Budget{newBudget("1"), newBudget("2")}, []string{"team-a", "team-b"}, nil))
	assert.ElementsMatch(t, []string{"existing", "team-a", "team-b"}, keys(budgetsByName(t, repo, ou)))

	// Updates go in the same transaction: a failed create leaves an update undone.
	teamA := budgetsByName(t, repo, ou)["team-a"]
	teamA.Configuration.Limit.Amount = "99"
	err = repo.CreateManyForControlPlane(ctx, []*gwmodels.Budget{newBudget("3")}, []string{"existing"}, []*gwmodels.Budget{&teamA})
	require.ErrorAs(t, err, &nameTaken)
	assert.Equal(t, "1", budgetsByName(t, repo, ou)["team-a"].Configuration.Limit.Amount, "rolled back")
	require.NoError(t, repo.CreateManyForControlPlane(ctx, []*gwmodels.Budget{newBudget("3")}, []string{"team-c"}, []*gwmodels.Budget{&teamA}))
	assert.Equal(t, "99", budgetsByName(t, repo, ou)["team-a"].Configuration.Limit.Amount)
	assert.Len(t, budgetsByName(t, repo, ou), 4)

	// And a failed update leaves the creates before it undone.
	gone := teamA
	gone.ID = uuid.Must(uuid.NewV7())
	err = repo.CreateManyForControlPlane(ctx, []*gwmodels.Budget{newBudget("4")}, []string{"team-d"}, []*gwmodels.Budget{&gone})
	require.ErrorIs(t, err, gwerr.ErrBudgetNotFound)
	assert.NotContains(t, budgetsByName(t, repo, ou), "team-d", "rolled back")
}

// Each field of the kind has its own column, the limit and the lists as JSON, and what is not set is
// NULL; a provider a budget
// uses cannot be deleted.
func TestBudgetRepository_AColumnPerFieldAndBudgetsUsing(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)

	openai, group, expr, description, blockAt := "openai", "attribute", `request.Auth.Claims["groups"]`, "Shared cap", int32(90)
	cfg := budgetConfig("OpenAI monthly", "1000.50")
	cfg.Description = &description
	cfg.Limit = gwmodels.BudgetLimit{
		Amount: "1000.50", Period: "month", Action: "block", BlockAt: &blockAt,
		SplitBy: &gwmodels.BudgetSplit{Type: group, Expression: &expr},
	}
	cfg.Filters = []gwmodels.BudgetFilter{{Type: "llmProvider", ID: &openai}}
	cfg.Exemptions = []gwmodels.BudgetExemption{{Type: "apiKey", ID: &openai}}
	cfg.Warnings = &gwmodels.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{"finance-email"}}
	cfg.Labels = []string{"finance"}
	b := gwmodels.Budget{OrgID: ou, Configuration: cfg, CreatedBy: "alice"}
	require.NoError(t, repo.CreateForControlPlane(ctx, &b, "openai-monthly"))

	var row struct {
		DisplayName, Description, Status, LimitConfig     string
		Filters, Exemptions, Thresholds, Channels, Labels string
	}
	require.NoError(t, gdb.Table("mod_ai_gateway_budgets").Where("id = ?", b.ID).Take(&row).Error)
	assert.Equal(t, "OpenAI monthly", row.DisplayName)
	assert.Equal(t, description, row.Description)
	assert.Equal(t, "active", row.Status)
	assert.JSONEq(t, `{"amount":"1000.50","period":"month","action":"block","blockAt":90,
		"splitBy":{"type":"attribute","expression":"request.Auth.Claims[\"groups\"]"}}`, row.LimitConfig, "the kind's spec.limit")
	assert.False(t, gdb.Migrator().HasColumn("mod_ai_gateway_budgets", "limit_amount"), "the limit is one column")
	assert.JSONEq(t, `[{"type":"llmProvider","id":"openai"}]`, row.Filters)
	assert.JSONEq(t, `[{"type":"apiKey","id":"openai"}]`, row.Exemptions)
	assert.JSONEq(t, `[80]`, row.Thresholds)
	assert.JSONEq(t, `["finance-email"]`, row.Channels, "channels by name")
	assert.JSONEq(t, `["finance"]`, row.Labels)
	read, err := repo.Get(ctx, ou, "openai-monthly")
	require.NoError(t, err)
	assert.Equal(t, cfg, read.Configuration, "every field reads back")

	empty := ""
	bare := budgetConfig("All", "5")
	bare.Description = &empty
	other := gwmodels.Budget{OrgID: ou, Configuration: bare}
	require.NoError(t, repo.CreateForControlPlane(ctx, &other, "all-providers"))
	var unset int
	require.NoError(t, gdb.Raw(`SELECT COUNT(*) FROM mod_ai_gateway_budgets WHERE id = ? AND description IS NULL
		AND thresholds IS NULL AND channels IS NULL`, other.ID).Scan(&unset).Error)
	assert.Equal(t, 1, unset, "what is not set is NULL, an empty description included")
	var stored struct{ LimitConfig string }
	require.NoError(t, gdb.Table("mod_ai_gateway_budgets").Where("id = ?", other.ID).Take(&stored).Error)
	assert.JSONEq(t, `{"amount":"5","period":"month","action":"allow"}`, stored.LimitConfig, "only what is set")
	read, err = repo.Get(ctx, ou, "all-providers")
	require.NoError(t, err)
	assert.Nil(t, read.Configuration.Warnings)
	assert.Nil(t, read.Configuration.Labels, "no labels read back as none")
	assert.NotNil(t, read.Configuration.Filters, "no filters: an empty list, all LLM usage")

	// An update replaces every field, dropping what is not set.
	update := *read
	update.ID, update.Configuration = b.ID, bare
	update.Name = "openai-monthly"
	require.NoError(t, repo.Update(ctx, &update))
	read, err = repo.Get(ctx, ou, "openai-monthly")
	require.NoError(t, err)
	bare.Description = nil
	assert.Equal(t, bare, read.Configuration)
	assert.Equal(t, "alice", read.CreatedBy, "who created it stays")
	require.NoError(t, repo.Update(ctx, &gwmodels.Budget{ID: b.ID, OrgID: ou, Name: "openai-monthly", Configuration: cfg}))

	names, err := NewLLMProviderRepo(gdb, nil).BudgetsUsing(ctx, ou, "openai")
	require.NoError(t, err)
	assert.Equal(t, []string{"openai-monthly"}, names)
	names, err = NewLLMProviderRepo(gdb, nil).BudgetsUsing(ctx, ou, "anthropic")
	require.NoError(t, err)
	assert.Empty(t, names)
}

func TestBudgetRepository_ChannelBudgetsNamesTheBudgetsThatUseAChannel(t *testing.T) {
	gdb := db.GetDB()
	ou := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)
	add := func(name string, channels ...string) {
		cfg := budgetConfig(name, "50")
		if channels != nil {
			cfg.Warnings = &gwmodels.BudgetWarnings{Thresholds: []int32{80}, Channels: channels}
		}
		b := gwmodels.Budget{OrgID: ou, Configuration: cfg}
		require.NoError(t, repo.CreateForControlPlane(context.Background(), &b, name))
	}
	add("org-daily", "finance-webhook", "pasan-email")
	add("openai-monthly", "finance-webhook")
	add("returns-bot-weekly", "support-email")
	add("no-warnings")

	names, err := ChannelBudgets(gdb, ou, "finance-webhook")
	require.NoError(t, err)
	assert.Equal(t, []string{"openai-monthly", "org-daily"}, names, "sorted by name")

	names, err = ChannelBudgets(gdb, ou, "unused-channel")
	require.NoError(t, err)
	assert.Empty(t, names)

	names, err = ChannelBudgets(gdb, dbtest.Org(t, gdb), "finance-webhook")
	require.NoError(t, err)
	assert.Empty(t, names, "another organization's budgets are not counted")
}

func TestBudgetRepository_ATakenNameIsRefused(t *testing.T) {
	gdb := db.GetDB()
	ou := dbtest.Org(t, gdb)
	createBudget(t, gdb, ou, "org-daily")
	b := gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("org-daily", "10")}
	err := newBudgetRepo(gdb).CreateForControlPlane(context.Background(), &b, "org-daily")
	require.ErrorIs(t, err, gwerr.ErrBudgetAlreadyExists)
	var taken *BudgetNameTakenError
	require.ErrorAs(t, err, &taken)
	assert.Equal(t, `budget name "org-daily" is taken`, taken.Error())
}

func TestBudgetRepository_OriginIsControlPlaneAndNeverChanges(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)

	b := gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("Org daily", "10")}
	require.NoError(t, repo.CreateForControlPlane(ctx, &b, "org-daily"))
	assert.Equal(t, gwmodels.BudgetOriginControlPlane, b.Origin, "a budget created here is a control-plane budget")

	var origin string
	require.NoError(t, gdb.Raw("SELECT origin FROM mod_ai_gateway_budgets WHERE id = ?", b.ID).Scan(&origin).Error)
	assert.Equal(t, "control_plane", origin)
	read, err := repo.Get(ctx, ou, "org-daily")
	require.NoError(t, err)
	assert.Equal(t, gwmodels.BudgetOriginControlPlane, read.Origin)

	// An update writes only the editable columns: the origin stays.
	read.Origin = gwmodels.BudgetOriginGateway
	read.Configuration.Limit.Amount = "20"
	require.NoError(t, repo.Update(ctx, read))
	require.NoError(t, gdb.Raw("SELECT origin FROM mod_ai_gateway_budgets WHERE id = ?", b.ID).Scan(&origin).Error)
	assert.Equal(t, "control_plane", origin)

	// The column takes only the two origins.
	require.NoError(t, gdb.Exec("UPDATE mod_ai_gateway_budgets SET origin = 'gateway_api' WHERE id = ?", b.ID).Error)
	assert.Error(t, gdb.Exec("UPDATE mod_ai_gateway_budgets SET origin = 'other' WHERE id = ?", b.ID).Error)
}

// budgetKeyColumn reads the stored budget_key of a budget.
func budgetKeyColumn(t *testing.T, gdb *gorm.DB, id uuid.UUID) string {
	t.Helper()
	var key string
	require.NoError(t, gdb.Raw("SELECT budget_key FROM mod_ai_gateway_budgets WHERE id = ?", id).Scan(&key).Error)
	return key
}

func TestBudgetRepository_AKeyIsMadeOnCreateAndNeverChanges(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)

	b := gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("OpenAI monthly", "50")}
	require.NoError(t, repo.CreateForControlPlane(ctx, &b, "openai-monthly"))
	assert.Regexp(t, regexp.MustCompile(`^openai-monthly-[0-9a-f]{8}$`), b.Key, "the name, a dash and 8 hex characters")
	assert.Equal(t, b.Key, budgetKeyColumn(t, gdb, b.ID), "stored in its own column")

	read, err := repo.Get(ctx, ou, "openai-monthly")
	require.NoError(t, err)
	assert.Equal(t, b.Key, read.Key)
	assert.Equal(t, b.Key, budgetsByName(t, repo, ou)["openai-monthly"].Key, "listed with its key")

	// An update replaces the editable fields only, whatever key the budget in hand holds.
	read.Key = "changed-by-mistake"
	read.Configuration.Limit.Amount = "75"
	require.NoError(t, repo.Update(ctx, read))
	assert.Equal(t, b.Key, budgetKeyColumn(t, gdb, b.ID), "never changed by an update")

	// A budget deleted and created again under the same name is a new budget with a new key.
	require.NoError(t, repo.Delete(ctx, ou, "openai-monthly"))
	again := gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("OpenAI monthly", "50")}
	require.NoError(t, repo.CreateForControlPlane(ctx, &again, "openai-monthly"))
	assert.NotEqual(t, b.Key, again.Key)
}

func TestBudgetRepository_ASentKeyIsUsedAsSentAndAKeyTakenIsRefused(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	otherOrg := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)

	first := gwmodels.Budget{OrgID: ou, Key: "eng.2026_q1-a", Configuration: budgetConfig("Eng", "10")}
	require.NoError(t, repo.CreateForControlPlane(ctx, &first, "eng"))
	assert.Equal(t, "eng.2026_q1-a", budgetKeyColumn(t, gdb, first.ID), "used as sent")

	// Another budget of the organization with the same key is refused, as a key and not as a name.
	second := gwmodels.Budget{OrgID: ou, Key: "eng.2026_q1-a", Configuration: budgetConfig("Ops", "10")}
	err := repo.CreateForControlPlane(ctx, &second, "ops")
	var keyTaken *BudgetKeyTakenError
	require.ErrorAs(t, err, &keyTaken)
	assert.Equal(t, "eng.2026_q1-a", keyTaken.Key)
	assert.NotErrorAs(t, err, new(*BudgetNameTakenError))
	assert.Equal(t, `budget key "eng.2026_q1-a" is taken`, keyTaken.Error())
	assert.Len(t, budgetsByName(t, repo, ou), 1, "nothing is saved")

	// The name is reported first when both are taken.
	both := gwmodels.Budget{OrgID: ou, Key: "eng.2026_q1-a", Configuration: budgetConfig("Eng", "10")}
	err = repo.CreateForControlPlane(ctx, &both, "eng")
	require.ErrorAs(t, err, new(*BudgetNameTakenError))
	assert.NotErrorAs(t, err, new(*BudgetKeyTakenError))

	// Keys are unique per organization: another organization may use the same one.
	elsewhere := gwmodels.Budget{OrgID: otherOrg, Key: "eng.2026_q1-a", Configuration: budgetConfig("Eng", "10")}
	require.NoError(t, repo.CreateForControlPlane(ctx, &elsewhere, "eng"))
}

func TestBudgetRepository_CreateManyMakesKeysAndAnUpdateKeepsTheKey(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)

	existing := gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("Team A", "100")}
	require.NoError(t, repo.CreateForControlPlane(ctx, &existing, "team-a"))
	kept := budgetKeyColumn(t, gdb, existing.ID)

	one := &gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("One", "1")}
	two := &gwmodels.Budget{OrgID: ou, Configuration: budgetConfig("Two", "2")}
	changed := existing
	changed.Key = "changed-by-mistake"
	changed.Configuration.Limit.Amount = "250"
	require.NoError(t, repo.CreateManyForControlPlane(ctx, []*gwmodels.Budget{one, two}, []string{"one", "two"}, []*gwmodels.Budget{&changed}))

	assert.Regexp(t, regexp.MustCompile(`^one-[0-9a-f]{8}$`), budgetKeyColumn(t, gdb, one.ID), "a created row gets a key")
	assert.Regexp(t, regexp.MustCompile(`^two-[0-9a-f]{8}$`), budgetKeyColumn(t, gdb, two.ID))
	assert.Equal(t, kept, budgetKeyColumn(t, gdb, existing.ID), "an updated row keeps its key")
	assert.Equal(t, "250", budgetsByName(t, repo, ou)["team-a"].Configuration.Limit.Amount)
}

// Update returns the revision it stored, and one later than the stored one even when the instance
// that wrote that one has a clock ahead of this one.
func TestBudgetRepository_UpdateRevisionIsLaterAndReturnedAsStored(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	createBudget(t, gdb, ou, "revision")
	repo := newBudgetRepo(gdb)
	b, err := repo.Get(ctx, ou, "revision")
	require.NoError(t, err)
	ahead := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	require.NoError(t, gdb.Table(budgetRow{}.TableName()).Where("id = ?", b.ID).Update("updated_at", ahead).Error)

	require.NoError(t, repo.Update(ctx, b))

	stored, err := repo.Get(ctx, ou, "revision")
	require.NoError(t, err)
	assert.True(t, stored.UpdatedAt.After(ahead), "stored %s after %s", stored.UpdatedAt, ahead)
	assert.True(t, stored.UpdatedAt.Equal(b.UpdatedAt), "returned %s, stored %s", b.UpdatedAt, stored.UpdatedAt)
}

// An import locks the budgets it changes in key order, the order recording usage takes them in, so
// the two cannot deadlock.
func TestBudgetRepository_ImportUpdatesLockBudgetsInKeyOrder(t *testing.T) {
	gdb := db.GetDB()
	if gdb.Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	createBudget(t, gdb, ou, "one")
	createBudget(t, gdb, ou, "two")
	repo := newBudgetRepo(gdb)
	first, err := repo.Get(ctx, ou, "one")
	require.NoError(t, err)
	second, err := repo.Get(ctx, ou, "two")
	require.NoError(t, err)
	if slices.Compare(first.ID[:], second.ID[:]) > 0 {
		first, second = second, first
	}

	holder := gdb.Begin()
	require.NoError(t, holder.Error)
	defer holder.Rollback()
	_, err = dbx.LockRows(holder, budgetRow{}.TableName(), "updated_at", "id = ?", first.ID)
	require.NoError(t, err)
	var holderPID int
	require.NoError(t, holder.Raw("SELECT pg_backend_pid()").Scan(&holderPID).Error)

	done := make(chan error, 1)
	go func() { done <- repo.CreateManyForControlPlane(ctx, nil, nil, []*gwmodels.Budget{second, first}) }()
	require.Eventually(t, func() bool {
		var waiting int
		err := gdb.Raw("SELECT COUNT(*) FROM pg_stat_activity WHERE ? = ANY(pg_blocking_pids(pid))", holderPID).Scan(&waiting).Error
		return err == nil && waiting > 0
	}, 10*time.Second, 20*time.Millisecond, "the import never waited for the held budget")

	probe := gdb.Begin()
	require.NoError(t, probe.Error)
	err = probe.Exec("SELECT id FROM "+budgetRow{}.TableName()+" WHERE id = ? FOR NO KEY UPDATE NOWAIT", second.ID).Error
	probe.Rollback()
	assert.NoError(t, err, "the import already holds the second budget: it locks out of key order")

	require.NoError(t, holder.Rollback().Error)
	require.NoError(t, <-done)
}

func TestCreateFromGatewayKeyTaken(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)

	first := gwmodels.Budget{OrgID: ou, Key: "eng.k", Configuration: budgetConfig("Eng", "10")}
	require.NoError(t, repo.CreateForControlPlane(ctx, &first, "eng"))

	create := func(b *gwmodels.Budget) error {
		return gdb.Transaction(func(tx *gorm.DB) error { return repo.CreateFromGateway(ctx, tx, b) })
	}
	clash := gwmodels.Budget{OrgID: ou, Name: "ops", Key: "eng.k", Configuration: budgetConfig("Ops", "10")}
	err := create(&clash)
	var keyTaken *BudgetKeyTakenError
	require.ErrorAs(t, err, &keyTaken)
	assert.Equal(t, "eng.k", keyTaken.Key)

	sameName := gwmodels.Budget{OrgID: ou, Name: "eng", Key: "other.k", Configuration: budgetConfig("Eng", "10")}
	err = create(&sameName)
	require.ErrorAs(t, err, new(*BudgetNameTakenError))
	assert.ErrorIs(t, err, gwerr.ErrBudgetAlreadyExists)

	ok := gwmodels.Budget{OrgID: ou, Name: "team-a", Key: "team-a.k", Configuration: budgetConfig("Team A", "10")}
	require.NoError(t, create(&ok))
	got, err := repo.Get(ctx, ou, "team-a")
	require.NoError(t, err)
	assert.Equal(t, gwmodels.BudgetOriginGateway, got.Origin)
	assert.Equal(t, "team-a.k", got.Key)
	assert.Equal(t, ok.ID, got.ID)
}

// countedOwners counts the owner lookups it answers.
type countedOwners struct{ calls *int }

func (o countedOwners) GetOrg(ctx context.Context, orgID string) (modkit.Org, error) {
	*o.calls++
	return modkit.Org{ID: orgID, Handle: orgID}, nil
}

// A locked read holds its transaction's connection, so it must not take another one for the owner lookup.
func TestBudgetGetForUpdateLooksUpNoOwner(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	calls := 0
	repo := NewBudgetRepository(gdb, countedOwners{&calls})
	createBudget(t, gdb, ou, "team-a")

	err := gdb.Transaction(func(tx *gorm.DB) error {
		_, err := repo.GetForUpdate(ctx, tx, ou, "team-a")
		return err
	})
	require.NoError(t, err)
	assert.Zero(t, calls)
}

func TestBudgetGetForUpdateAndUpdateInTx(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)
	createBudget(t, gdb, ou, "team-a")

	err := gdb.Transaction(func(tx *gorm.DB) error {
		b, err := repo.GetForUpdate(ctx, tx, ou, "team-a")
		require.NoError(t, err)
		b.Configuration.Limit.Amount = "250"
		return repo.UpdateInTx(ctx, tx, b)
	})
	require.NoError(t, err)
	got, err := repo.Get(ctx, ou, "team-a")
	require.NoError(t, err)
	assert.Equal(t, "250", got.Configuration.Limit.Amount)

	err = gdb.Transaction(func(tx *gorm.DB) error {
		_, err := repo.GetForUpdate(ctx, tx, ou, "missing")
		return err
	})
	assert.ErrorIs(t, err, gwerr.ErrBudgetNotFound)
}
