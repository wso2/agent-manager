import { BudgetDetailPage, BudgetsPage, QuickBudgetDialog } from '../pages/CostPages';
import { orgName, uniqueName } from '../support/env';
import { expect, test } from '../support/fixtures';

// A project's own Budgets page: budgets are added there with a quick form, made at the
// organization level, and shown on the project read-only.
test.describe('budgets of a project', () => {
  const displayName = `UI e2e project budget ${uniqueName('p')}`;
  let handle = '';

  test.afterAll(async ({ api }) => {
    if (handle && (await api.getBudget(handle)).status === 200) await api.deleteBudget(handle);
  });

  test('add a budget for a project, then see it on the project read-only', async ({ page, api, workerProject }) => {
    // The worker's project is named `UI e2e <name>` (see support/fixtures.ts).
    const projectLabel = `UI e2e ${workerProject}`;
    const projectBudgets = `/org/${orgName}/project/${workerProject}/cost-management/budgets`;

    await test.step('a project with no budgets offers Add budget', async () => {
      await page.goto(projectBudgets);
      await expect(page.getByText('No budgets apply to this project')).toBeVisible();
      await page.getByRole('button', { name: 'Add budget' }).click();
    });

    await test.step('the quick form creates an organization budget for the project', async () => {
      const quick = new QuickBudgetDialog(page, projectLabel);
      await expect(quick.dialog).toBeVisible();
      await quick.name.fill(displayName);
      await quick.amount.fill('200');
      await quick.create.click();

      // It opens the budget on the organization's page, which names the project.
      await expect(page).toHaveURL(new RegExp(`/org/${orgName}/cost-management/budgets/view/[^/]+$`));
      handle = new URL(page.url()).pathname.split('/').pop() ?? '';
      await expect(page.getByText(projectLabel).first()).toBeVisible();

      const got = await api.getBudget(handle);
      expect(got.status).toBe(200);
      expect(got.body.spec.displayName).toBe(displayName);
      expect(got.body.spec.limit.amount).toBe('200.00');
      expect(got.body.spec.filters).toEqual([{ type: 'project', id: workerProject }]);
    });

    await test.step("the project's Budgets page lists it, with no way to manage it", async () => {
      await page.goto(projectBudgets);
      const budgets = new BudgetsPage(page);
      const row = budgets.row(displayName);
      await expect(row).toBeVisible();
      await expect(row).toContainText('$200');
      await expect(page.getByText('Delete', { exact: true })).toHaveCount(0);

      await row.getByText(displayName).click();
      await expect(page).toHaveURL(new RegExp(`/project/${workerProject}/cost-management/budgets/view/${handle}$`));
      const detail = new BudgetDetailPage(page);
      await expect(page.getByText(displayName).first()).toBeVisible();
      await expect(detail.edit).toHaveCount(0);
      await expect(detail.disable).toHaveCount(0);
    });

    await test.step('budgets are created at the organization level, so create goes back to the list', async () => {
      await page.goto(`${projectBudgets}/create`);
      await expect(page).toHaveURL(new RegExp(`${projectBudgets}$`));
    });
  });
});
