import { AddUserPage, RolePage, UsersPage } from '../pages/IdentityPages';
import { BudgetDetailPage, BudgetsPage } from '../pages/CostPages';
import { LoginPage } from '../pages/LoginPage';
import { OrgOverviewPage } from '../pages/OrgOverviewPage';
import { baseURL, orgName, uniqueName } from '../support/env';
import { expect, test } from '../support/fixtures';

// The predefined Developer role holds costs.read only: it may see budgets, not change them.
test.describe('budgets for a user who can only read them', () => {
  const id = uniqueName('rd');
  const username = id.replace(/-/g, '.');
  const password = `Uie2e-${Date.now()}-Pw!`;
  const budget = { name: `${id}-b`, displayName: `UI e2e read-only ${id}` };

  test.beforeAll(async ({ api }) => {
    await api.createBudget(budget.name, budget.displayName);
  });

  test.afterAll(async ({ api }) => {
    await api.deleteBudget(budget.name);
    await api.deleteUser(username);
  });

  test('sees budgets, with nothing to create, edit, disable or delete', async ({ page, browser, api }) => {
    await test.step('the admin adds a user with the Developer role', async () => {
      const users = new UsersPage(page);
      await users.goto();
      await users.addUser.click();
      const add = new AddUserPage(page);
      await add.username.fill(username);
      await add.password.fill(password);
      await add.create.click();
      await expect(page).toHaveURL(/\/settings\/identities\/users$/);

      const roles = await api.get(`${api.org}/identities/roles`);
      expect(roles.status).toBe(200);
      const list: any[] = roles.body.roles ?? roles.body;
      const developer = list.find((r) => r.name === 'Developer');
      expect(developer, 'the predefined Developer role').toBeTruthy();
      const rolePage = new RolePage(page);
      await rolePage.goto(developer.id);
      await rolePage.usersTab.click();
      await rolePage.addUser.fill(username);
      await page.getByRole('option', { name: new RegExp(username) }).click();
      await expect(page.getByRole('row').filter({ hasText: username })).toBeVisible();
      await rolePage.save.click();
      await expect(rolePage.updated).toBeVisible();
    });

    // A browser context of its own, so the admin's session is left alone.
    const context = await browser.newContext({ baseURL, storageState: { cookies: [], origins: [] } });
    try {
      const reader = await context.newPage();

      await test.step('the user signs in', async () => {
        const login = new LoginPage(reader);
        await login.goto();
        await login.signInAs(username, password);
        await expect(reader).toHaveURL(new RegExp(`/org/${orgName}$`));
        await expect(new OrgOverviewPage(reader).greeting).toBeVisible();
      });

      await test.step('the list shows the budget, with no way to create one', async () => {
        const budgets = new BudgetsPage(reader);
        await budgets.goto();
        await expect(budgets.heading).toBeVisible();
        await budgets.find(budget.displayName);
        await expect(budgets.row(budget.displayName)).toBeVisible();
        await expect(budgets.createMenu).toHaveCount(0);
        await expect(reader.getByText('Delete', { exact: true })).toHaveCount(0);
      });

      await test.step('the budget has no Edit, Disable or Delete', async () => {
        await reader.goto(`/org/${orgName}/cost-management/budgets/view/${budget.name}`);
        await expect(reader.getByText(budget.displayName).first()).toBeVisible();
        const detail = new BudgetDetailPage(reader);
        await expect(detail.edit).toHaveCount(0);
        await expect(detail.disable).toHaveCount(0);
        await expect(detail.remove).toHaveCount(0);
      });

      await test.step('the create page is not open to them', async () => {
        await reader.goto(`/org/${orgName}/cost-management/budgets/create`);
        await expect(reader).toHaveURL(new RegExp(`/org/${orgName}/cost-management/budgets$`));
      });
    } finally {
      await context.close();
    }
  });
});
