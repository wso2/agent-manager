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
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// Two organizations of the price catalog tests.
const (
	priceOrgA = "0198f7a0-0000-7000-8000-00000000000a"
	priceOrgB = "0198f7a0-0000-7000-8000-00000000000b"
)

// emptyCatalog clears every organization's price catalog, now and when the test ends, so a
// test starts from nothing and leaves nothing.
func emptyCatalog(t *testing.T) ModelPriceRepository {
	t.Helper()
	clear := func() { require.NoError(t, db.GetDB().Exec("DELETE FROM mod_ai_gateway_model_prices").Error) }
	clear()
	t.Cleanup(clear)
	return NewModelPriceRepository(db.GetDB())
}

func s(v string) *string { return &v }

func TestModelPricesUpsertAddsNewModelsAndTheLastPushWins(t *testing.T) {
	repo := emptyCatalog(t)
	ctx := context.Background()

	changes, err := repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{
		{Model: "gpt-4o", Provider: s("openai"), InputPerMillion: s("2.50")},
		{Model: "gpt-4o-mini", Provider: s("openai"), InputPerMillion: s("0.15")},
		{Model: "dall-e-2"},
	})
	require.NoError(t, err)
	assert.Equal(t, PriceChanges{Added: 3}, changes)

	// A second push: another price for a stored model, the same price for another, and one new model.
	changes, err = repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{
		{Model: "gpt-4o", Provider: s("azure"), InputPerMillion: s("99.00"), OutputPerMillion: s("1.00")},
		{Model: "gpt-4o-mini", Provider: s("openai"), InputPerMillion: s("0.15")},
		{Model: "gpt-4.1", Provider: s("openai"), InputPerMillion: s("2.00")},
	})
	require.NoError(t, err)
	assert.Equal(t, PriceChanges{Added: 1, Updated: 1}, changes, "a new model is added, a changed price replaces the stored one, an unchanged one is not touched")

	rows, total, err := repo.List(ctx, priceOrgA, ModelPriceFilter{})
	require.NoError(t, err)
	assert.EqualValues(t, 4, total, "the model the second file did not list is kept")
	byModel := map[string]gwmodels.ModelPrice{}
	for _, r := range rows {
		byModel[r.Model] = r
	}
	last := byModel["gpt-4o"]
	assert.Equal(t, s("azure"), last.Provider, "the last push wins")
	assert.Equal(t, s("99.00"), last.InputPerMillion)
	assert.Equal(t, s("1.00"), last.OutputPerMillion, "a price the first file lacked is filled in")
	assert.Equal(t, priceOrgA, last.OrgID)
	assert.Nil(t, byModel["dall-e-2"].InputPerMillion)
	assert.Equal(t, s("2.00"), byModel["gpt-4.1"].InputPerMillion)

	// A later file that lacks a price the stored one has clears it: the last push wins as a whole.
	changes, err = repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{{Model: "gpt-4o", Provider: s("azure"), InputPerMillion: s("99.00")}})
	require.NoError(t, err)
	assert.Equal(t, PriceChanges{Updated: 1}, changes)
	rows, _, err = repo.List(ctx, priceOrgA, ModelPriceFilter{Search: "gpt-4o"})
	require.NoError(t, err)
	for _, r := range rows {
		if r.Model == "gpt-4o" {
			assert.Nil(t, r.OutputPerMillion)
		}
	}
}

// Two gateways of one organization send different files: the catalog is the union of
// them, and a model both list carries the price of the later push.
func TestModelPricesOfTwoGatewaysOfOneOrganizationAreCombined(t *testing.T) {
	repo := emptyCatalog(t)
	ctx := context.Background()
	_, err := repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{ // gateway 1: a, b
		{Model: "a", InputPerMillion: s("1.00")}, {Model: "b", InputPerMillion: s("2.00")},
	})
	require.NoError(t, err)
	changes, err := repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{ // gateway 2: a, c
		{Model: "a", InputPerMillion: s("1.50")}, {Model: "c", InputPerMillion: s("3.00")},
	})
	require.NoError(t, err)
	assert.Equal(t, PriceChanges{Added: 1, Updated: 1}, changes)

	rows, total, err := repo.List(ctx, priceOrgA, ModelPriceFilter{})
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	assert.Equal(t, []string{"a", "b", "c"}, modelNames(rows), "a, b and c")
	assert.Equal(t, s("1.50"), rows[0].InputPerMillion, "a has the price of the later push")
	assert.Equal(t, s("2.00"), rows[1].InputPerMillion, "b is kept though gateway 2 does not list it")
}

// An unchanged price is not written, so a gateway that sends the same file on every
// connect does not move the catalog's last-updated time.
func TestModelPricesAnUnchangedPriceIsNotWritten(t *testing.T) {
	repo := emptyCatalog(t)
	ctx := context.Background()
	file := []gwmodels.ModelPrice{{Model: "a", Provider: s("openai"), InputPerMillion: s("1.00")}, {Model: "b"}}
	_, err := repo.Upsert(ctx, priceOrgA, file)
	require.NoError(t, err)
	first, err := repo.Newest(ctx, priceOrgA)
	require.NoError(t, err)
	time.Sleep(5 * time.Millisecond)

	changes, err := repo.Upsert(ctx, priceOrgA, file)
	require.NoError(t, err)
	assert.Equal(t, PriceChanges{}, changes)
	again, err := repo.Newest(ctx, priceOrgA)
	require.NoError(t, err)
	assert.Equal(t, first, again, "nothing changed, so the time did not move")
}

// The same model in two organizations is two rows with their own prices; a push of one
// organization never reaches the other's catalog.
func TestModelPricesAreKeptPerOrganization(t *testing.T) {
	repo := emptyCatalog(t)
	ctx := context.Background()
	_, err := repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{{Model: "gpt-x", Provider: s("openai"), InputPerMillion: s("0.01")}, {Model: "only-a", Provider: s("pa")}})
	require.NoError(t, err)
	changes, err := repo.Upsert(ctx, priceOrgB, []gwmodels.ModelPrice{{Model: "gpt-x", Provider: s("azure"), InputPerMillion: s("99")}})
	require.NoError(t, err)
	assert.Equal(t, PriceChanges{Added: 1}, changes, "B's gpt-x is new to B, not an update of A's")

	a, totalA, err := repo.List(ctx, priceOrgA, ModelPriceFilter{})
	require.NoError(t, err)
	b, totalB, err := repo.List(ctx, priceOrgB, ModelPriceFilter{})
	require.NoError(t, err)
	assert.EqualValues(t, 2, totalA)
	assert.EqualValues(t, 1, totalB)
	assert.Equal(t, s("0.01"), a[0].InputPerMillion, "A keeps its price")
	assert.Equal(t, s("99"), b[0].InputPerMillion)

	provA, err := repo.Providers(ctx, priceOrgA)
	require.NoError(t, err)
	provB, err := repo.Providers(ctx, priceOrgB)
	require.NoError(t, err)
	assert.Equal(t, []string{"openai", "pa"}, provA)
	assert.Equal(t, []string{"azure"}, provB)

	// B's later change leaves A alone, and the other way round.
	_, err = repo.Upsert(ctx, priceOrgB, []gwmodels.ModelPrice{{Model: "gpt-x", Provider: s("azure"), InputPerMillion: s("5")}})
	require.NoError(t, err)
	a, _, _ = repo.List(ctx, priceOrgA, ModelPriceFilter{Search: "gpt-x"})
	assert.Equal(t, s("0.01"), a[0].InputPerMillion)

	none, err := repo.Newest(ctx, "0198f7a0-0000-7000-8000-00000000000c")
	require.NoError(t, err)
	assert.Nil(t, none, "an organization with no prices has an empty catalog")
}

func TestModelPricesUpsertNothingIsFine(t *testing.T) {
	repo := emptyCatalog(t)
	changes, err := repo.Upsert(context.Background(), priceOrgA, nil)
	require.NoError(t, err)
	assert.Equal(t, PriceChanges{}, changes)
	_, total, err := repo.List(context.Background(), priceOrgA, ModelPriceFilter{})
	require.NoError(t, err)
	assert.Zero(t, total)
}

func TestModelPricesUpsertInBatches(t *testing.T) {
	repo := emptyCatalog(t)
	ctx := context.Background()
	rows := make([]gwmodels.ModelPrice, 0, 841)
	for i := 0; i < 841; i++ {
		rows = append(rows, gwmodels.ModelPrice{Model: fmt.Sprintf("model-%04d", i), Provider: s(fmt.Sprintf("p%d", i%15)), InputPerMillion: s("1.00")})
	}
	changes, err := repo.Upsert(ctx, priceOrgA, rows)
	require.NoError(t, err)
	assert.Equal(t, PriceChanges{Added: 841}, changes, "more than one batch")

	changes, err = repo.Upsert(ctx, priceOrgA, rows)
	require.NoError(t, err)
	assert.Equal(t, PriceChanges{}, changes, "the same file again changes nothing")

	_, total, err := repo.List(ctx, priceOrgA, ModelPriceFilter{Limit: 1})
	require.NoError(t, err)
	assert.EqualValues(t, 841, total)
	providers, err := repo.Providers(ctx, priceOrgA)
	require.NoError(t, err)
	assert.Len(t, providers, 15)
}

func seedSearchable(t *testing.T) ModelPriceRepository {
	t.Helper()
	repo := emptyCatalog(t)
	_, err := repo.Upsert(context.Background(), priceOrgA, []gwmodels.ModelPrice{
		{Model: "azure/eu/GPT-4o", Provider: s("azure")},
		{Model: "gpt-4o", Provider: s("openai")},
		{Model: "gpt-4o-mini", Provider: s("openai")},
		{Model: "claude-3", Provider: s("anthropic")},
		{Model: "a_b", Provider: s("x")},
		{Model: "aXb", Provider: s("x")},
		{Model: "100%", Provider: s("")},
		{Model: "no-provider"},
	})
	require.NoError(t, err)
	return repo
}

func modelNames(rows []gwmodels.ModelPrice) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Model)
	}
	return out
}

func TestModelPricesSearchAndProviderFilter(t *testing.T) {
	repo := seedSearchable(t)
	ctx := context.Background()
	list := func(f ModelPriceFilter) ([]string, int64) {
		rows, total, err := repo.List(ctx, priceOrgA, f)
		require.NoError(t, err)
		return modelNames(rows), total
	}

	names, total := list(ModelPriceFilter{Search: "GPT-4O"})
	assert.Equal(t, []string{"azure/eu/GPT-4o", "gpt-4o", "gpt-4o-mini"}, names, "any case, by model name")
	assert.EqualValues(t, 3, total)

	names, _ = list(ModelPriceFilter{Search: "gpt", Provider: "openai"})
	assert.Equal(t, []string{"gpt-4o", "gpt-4o-mini"}, names)

	names, _ = list(ModelPriceFilter{Provider: "anthropic"})
	assert.Equal(t, []string{"claude-3"}, names)

	names, total = list(ModelPriceFilter{Search: "nothing like this"})
	assert.Empty(t, names)
	assert.Zero(t, total)

	names, _ = list(ModelPriceFilter{Search: "a_b"})
	assert.Equal(t, []string{"a_b"}, names, "an underscore is a character, not a wildcard")
	names, _ = list(ModelPriceFilter{Search: "%"})
	assert.Equal(t, []string{"100%"}, names, "a percent sign is a character, not a wildcard")
	names, _ = list(ModelPriceFilter{Search: "!"})
	assert.Empty(t, names, "the escape character itself is safe")
	names, _ = list(ModelPriceFilter{Search: "  claude  "})
	assert.Equal(t, []string{"claude-3"}, names, "the search is trimmed")
}

func TestModelPricesPaging(t *testing.T) {
	repo := seedSearchable(t)
	ctx := context.Background()
	all, total, err := repo.List(ctx, priceOrgA, ModelPriceFilter{})
	require.NoError(t, err)
	assert.EqualValues(t, 8, total)
	require.Len(t, all, 8)
	// Sorted by model name. How punctuation and case sort depends on the database's
	// collation ("a_b" against "aXb"), so only names that sort alike everywhere are compared.
	position := map[string]int{}
	for i, name := range modelNames(all) {
		position[name] = i
	}
	for _, pair := range [][2]string{{"100%", "claude-3"}, {"claude-3", "gpt-4o"}, {"gpt-4o", "gpt-4o-mini"}, {"gpt-4o-mini", "no-provider"}} {
		assert.Less(t, position[pair[0]], position[pair[1]], "%s sorts before %s", pair[0], pair[1])
	}

	page, total, err := repo.List(ctx, priceOrgA, ModelPriceFilter{Limit: 3, Offset: 2})
	require.NoError(t, err)
	assert.EqualValues(t, 8, total, "the total counts the whole filter")
	assert.Equal(t, modelNames(all[2:5]), modelNames(page))

	page, _, err = repo.List(ctx, priceOrgA, ModelPriceFilter{Limit: 3, Offset: 7})
	require.NoError(t, err)
	assert.Equal(t, modelNames(all[7:]), modelNames(page), "a short last page")

	page, _, err = repo.List(ctx, priceOrgA, ModelPriceFilter{Limit: 3, Offset: 100})
	require.NoError(t, err)
	assert.Empty(t, page)
}

func TestModelPricesProvidersAreTheOrganizationsCatalogSorted(t *testing.T) {
	repo := seedSearchable(t)
	providers, err := repo.Providers(context.Background(), priceOrgA)
	require.NoError(t, err)
	assert.Equal(t, []string{"anthropic", "azure", "openai", "x"}, providers, "distinct, sorted, no blanks")
}

func TestModelPricesNewestIsWhenAPriceWasLastAddedOrChanged(t *testing.T) {
	repo := emptyCatalog(t)
	ctx := context.Background()
	newest, err := repo.Newest(ctx, priceOrgA)
	require.NoError(t, err)
	assert.Nil(t, newest, "nothing stored yet")

	before := time.Now().UTC().Add(-time.Second)
	_, err = repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{{Model: "a"}})
	require.NoError(t, err)
	newest, err = repo.Newest(ctx, priceOrgA)
	require.NoError(t, err)
	require.NotNil(t, newest)
	assert.True(t, newest.After(before), "%s", newest)
	assert.Equal(t, time.UTC, newest.Location())

	first := *newest
	time.Sleep(5 * time.Millisecond)
	_, err = repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{{Model: "a"}, {Model: "b"}})
	require.NoError(t, err)
	newest, err = repo.Newest(ctx, priceOrgA)
	require.NoError(t, err)
	assert.True(t, newest.After(first), "a later model moves it")

	second := *newest
	time.Sleep(5 * time.Millisecond)
	_, err = repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{{Model: "a", InputPerMillion: s("1.00")}})
	require.NoError(t, err)
	newest, err = repo.Newest(ctx, priceOrgA)
	require.NoError(t, err)
	assert.True(t, newest.After(second), "so does a changed price")
}

func TestModelPricesCanBeListedByProviderWithBlankOnesLast(t *testing.T) {
	repo := seedSearchable(t)
	rows, total, err := repo.List(context.Background(), priceOrgA, ModelPriceFilter{ByProvider: true})
	require.NoError(t, err)
	assert.EqualValues(t, 8, total)
	names := modelNames(rows)
	require.Len(t, names, 8)
	assert.Equal(t, []string{"claude-3", "azure/eu/GPT-4o", "gpt-4o", "gpt-4o-mini"}, names[:4], "anthropic, azure, openai")
	assert.ElementsMatch(t, []string{"a_b", "aXb"}, names[4:6], "provider x")
	assert.Equal(t, []string{"100%", "no-provider"}, names[6:], "blank and missing providers last")
}

// Two pushes at once apply one after the other: the catalog never mixes them into prices neither
// sent. SQLite lets one writer in at a time anyway.
func TestModelPricesTwoPushesAtOnceDoNotMix(t *testing.T) {
	gdb := db.GetDB()
	if gdb.Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	ctx := context.Background()
	repo := emptyCatalog(t)
	priced := func(model, input string) gwmodels.ModelPrice {
		return gwmodels.ModelPrice{Model: model, InputPerMillion: s(input), OutputPerMillion: s("1")}
	}
	_, err := repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{priced("x", "1"), priced("y", "1")})
	require.NoError(t, err)

	earlier := gdb.Begin()
	require.NoError(t, earlier.Error)
	defer earlier.Rollback()
	require.NoError(t, earlier.Table(gwmodels.ModelPrice{}.TableName()).
		Where("org_id = ? AND model = ?", priceOrgA, "x").Update("input_per_million", "2").Error)

	done := make(chan error, 1)
	go func() {
		_, err := repo.Upsert(ctx, priceOrgA, []gwmodels.ModelPrice{priced("x", "1"), priced("y", "2")})
		done <- err
	}()
	var finished error
	waited := false
	select {
	case finished = <-done:
	case <-time.After(700 * time.Millisecond):
		waited = true
	}
	require.NoError(t, earlier.Commit().Error)
	if waited {
		finished = <-done
	}
	require.NoError(t, finished)

	var rows []gwmodels.ModelPrice
	require.NoError(t, gdb.Where("org_id = ?", priceOrgA).Find(&rows).Error)
	got := map[string]string{}
	for _, r := range rows {
		got[r.Model] = *r.InputPerMillion
	}
	assert.Equal(t, map[string]string{"x": "1", "y": "2"}, got, "the later push's own prices")
}

// A push that changes nothing, the usual one, takes no lock: it does not wait for held rows.
func TestModelPricesAnUnchangedPushDoesNotWait(t *testing.T) {
	gdb := db.GetDB()
	if gdb.Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	repo := emptyCatalog(t)
	rows := []gwmodels.ModelPrice{{Model: "x", InputPerMillion: s("1"), OutputPerMillion: s("1")}}
	_, err := repo.Upsert(context.Background(), priceOrgA, rows)
	require.NoError(t, err)

	holder := gdb.Begin()
	require.NoError(t, holder.Error)
	defer holder.Rollback()
	_, err = dbx.LockRows(holder, gwmodels.ModelPrice{}.TableName(), "updated_at", "org_id = ?", priceOrgA)
	require.NoError(t, err)

	bounded, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	changes, err := repo.Upsert(bounded, priceOrgA, rows)
	require.NoError(t, err)
	assert.Equal(t, PriceChanges{}, changes)
}
