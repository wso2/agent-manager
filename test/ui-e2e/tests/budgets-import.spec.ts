import { BudgetsPage, ImportBudgetsDialog } from '../pages/CostPages';
import { uniqueName } from '../support/env';
import { expect, test } from '../support/fixtures';

const COLUMNS = 'name,displayName,amount,period,action,blockAt';

// Importing budgets from a CSV file: the file is checked first, and nothing is created
// unless every row is valid.
test.describe('budget import', () => {
  const id = uniqueName('imp');
  const monthly = { name: `${id}-a`, displayName: `UI e2e import ${id} monthly` };
  const daily = { name: `${id}-b`, displayName: `UI e2e import ${id} daily` };

  test.afterAll(async ({ api }) => {
    for (const { name } of [monthly, daily]) {
      if ((await api.getBudget(name)).status === 200) await api.deleteBudget(name);
    }
  });

  test('a file with a bad row is refused, then a good file creates the budgets', async ({ page, api }) => {
    const budgets = new BudgetsPage(page);
    await budgets.goto();
    await budgets.startImport();
    const dialog = new ImportBudgetsDialog(page);
    await expect(dialog.dialog).toBeVisible();

    await test.step('a bad row fails the whole file, and nothing is imported', async () => {
      await dialog.choose(
        'budgets.csv',
        [
          COLUMNS,
          `${monthly.name},${monthly.displayName},120.00,month,block,95`,
          `${daily.name},${daily.displayName},15.00,yearly,allow,`,
        ].join('\n'),
      );
      await expect(dialog.dialog.getByText('Validation failed.')).toBeVisible();
      await expect(dialog.dialog.getByText('Invalid', { exact: true })).toBeVisible();
      await expect(dialog.importNow).toBeDisabled();
      expect((await api.getBudget(monthly.name)).status).toBe(404);
    });

    await test.step('a good file passes the check and creates both budgets', async () => {
      await dialog.choose(
        'budgets.csv',
        [
          COLUMNS,
          `${monthly.name},${monthly.displayName},120.00,month,block,95`,
          `${daily.name},${daily.displayName},15.00,day,allow,`,
        ].join('\n'),
      );
      await expect(dialog.dialog.getByText('Validation passed.')).toBeVisible();
      await expect(dialog.dialog.getByText('Ready to create', { exact: true })).toHaveCount(2);
      await dialog.importNow.click();
      await expect(dialog.dialog).toBeHidden();
    });

    await test.step('the list shows them, as the file said', async () => {
      await budgets.find(id);
      await expect(budgets.row(monthly.displayName)).toBeVisible();
      await expect(budgets.row(daily.displayName)).toBeVisible();

      const a = await api.getBudget(monthly.name);
      expect(a.body.spec.limit).toMatchObject({ amount: '120.00', period: 'month', action: 'block', blockAt: 95 });
      const b = await api.getBudget(daily.name);
      expect(b.body.spec.limit).toMatchObject({ amount: '15.00', period: 'day', action: 'allow' });
    });
  });
});
