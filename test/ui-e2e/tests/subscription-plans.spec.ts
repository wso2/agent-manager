import { McpServerPlansTab, PlanFormPage, SubscriptionPlansPage } from '../pages/SubscriptionPlanPages';
import { uniqueName } from '../support/env';
import { expect, test } from '../support/fixtures';

// Subscription plans are core resources, there whichever modules are on. An MCP proxy (the AI
// Gateway's) offers them on its Subscription Plans tab, with or without the AI Hub module. A plan
// is deleted only while nothing uses it, and can't be while that can't be checked (a module off);
// otherwise it is deprecated, and stays, read only, for the subscriptions on it. So these journeys
// delete their plans, or leave them behind, deprecated.
test.describe.serial('Subscription plans', () => {
  const plan = uniqueName('plan');
  const retired = uniqueName('plan');
  const other = uniqueName('plan');
  const proxy = uniqueName('mcp');
  let proxyCreated = false;

  test.afterAll(async ({ api }) => {
    // The proxy fronts a server of the same handle, which can go only after it.
    await api.delete(`/api/v2/mcp-proxies/${proxy}`);
    await api.delete(`/api/v2/mcp-servers/${proxy}`);
    for (const handle of [plan, retired, other]) {
      if ((await api.delete(`${api.plans}/${handle}`)) === 409) {
        await api.post(`${api.plans}/deprecate`, { id: handle });
      }
    }
  });

  test('create a plan with a tool-call limit', async ({ page, api }) => {
    const list = new SubscriptionPlansPage(page);
    await list.goto();
    await expect(list.heading).toBeVisible();
    // An organization with no plans shows the create button in its empty state instead.
    await list.create.first().click();

    const form = new PlanFormPage(page);
    await form.name.fill(plan);
    await form.conditionType('Tool-call count').click();
    await form.count.fill('5');
    await form.add.click();

    await expect(page).toHaveURL(/\/subscription-plans$/);
    await list.find(plan);
    await expect(list.row(plan)).toBeVisible();
    await expect(list.status(plan)).toBeChecked();

    const { status, body } = await api.get(`${api.plans}/${plan}`);
    expect(status).toBe(200);
    expect(body.status.origin).toBe('ai-control-plane');
    expect(body.spec.conditions).toEqual([
      expect.objectContaining({ type: 'tool-call-count' }),
    ]);
    expect(body.status.deprecated).toBe(false);
  });

  test('edit the description, and deactivate and activate the plan', async ({ page, api }) => {
    const list = new SubscriptionPlansPage(page);
    await list.goto();
    await list.find(plan);
    await list.edit(plan).click();

    const form = new PlanFormPage(page);
    await expect(form.name).toHaveValue(plan);
    await form.description.fill('For the UI journey');
    await form.save.click();
    await expect(page).toHaveURL(/\/subscription-plans$/);
    await expect
      .poll(async () => (await api.get(`${api.plans}/${plan}`)).body?.spec?.description)
      .toBe('For the UI journey');

    await list.find(plan);
    await list.status(plan).click();
    await expect
      .poll(async () => (await api.get(`${api.plans}/${plan}`)).body?.spec?.status)
      .toBe('INACTIVE');
    await list.status(plan).click();
    await expect
      .poll(async () => (await api.get(`${api.plans}/${plan}`)).body?.spec?.status)
      .toBe('ACTIVE');
  });

  test('an MCP server offers active plans, never a deprecated one', async ({ page, api }) => {
    const target = await api.activeGateway();
    test.skip(!target, 'no active gateway serves the default environment');
    await api.createPlan(retired, { displayName: retired });
    expect((await api.post(`${api.plans}/deprecate`, { id: retired })).status).toBe(200);
    await api.createMcpProxy(proxy, target!, [plan]);
    proxyCreated = true;

    const tab = new McpServerPlansTab(page);
    await tab.goto(proxy);
    await expect(tab.card(plan)).toHaveAttribute('aria-checked', 'true');
    await expect(tab.card(retired)).toHaveCount(0);
  });

  test('deprecate the plan: it stays, read only, and its offer stays', async ({ page, api }) => {
    const list = new SubscriptionPlansPage(page);
    await list.goto();
    await list.find(plan);
    await list.deprecate(plan);

    const row = list.row(plan);
    await expect(row.getByText('Deprecated', { exact: true })).toBeVisible();
    await expect(list.edit(plan)).toHaveCount(0);
    await expect(list.deprecateButton(plan)).toHaveCount(0);
    await expect(list.status(plan)).toHaveCount(0);
    await expect
      .poll(async () => (await api.get(`${api.plans}/${plan}`)).body?.status?.deprecated)
      .toBe(true);

    test.skip(!proxyCreated, 'no MCP server was created to offer the plan');
    const tab = new McpServerPlansTab(page);
    await tab.goto(proxy);
    const card = tab.card(plan);
    await expect(card).toHaveAttribute('aria-checked', 'true');
    await expect(card.getByText('Deprecated', { exact: true })).toBeVisible();
  });

  test('another plan saves beside the deprecated one; removing it asks first, then saves', async ({ page, api }) => {
    test.skip(!proxyCreated, 'no MCP server was created to offer the plan');
    await api.createPlan(other, { displayName: other });
    const tab = new McpServerPlansTab(page);
    await tab.goto(proxy);
    // The offered deprecated plan stays; another plan can be offered beside it.
    await tab.card(other).click();
    // Ticking a plan may offer its policies; this journey is about the plans only.
    await tab.skipPolicies();
    await expect(tab.save).toBeEnabled();
    await tab.save.click();
    await expect
      .poll(async () => [...((await api.get(`/api/v2/mcp-proxies/${proxy}`)).body?.spec?.subscriptionPlans ?? [])].sort())
      .toEqual([other, plan].sort());

    // Unticking the deprecated plan asks first: once saved, it can't be offered again.
    await tab.card(plan).click();
    const confirm = page.getByRole('dialog', { name: 'Remove this plan?' });
    await expect(confirm).toContainText(`“${plan}” is deprecated.`);
    await confirm.getByRole('button', { name: 'Remove' }).click();
    // Until saved, it stays listed, greyed out and unselectable.
    await expect(tab.card(plan)).toHaveAttribute('aria-checked', 'false');
    await expect(tab.card(plan)).toHaveAttribute('aria-disabled', 'true');
    await tab.save.click();
    await expect
      .poll(async () => (await api.get(`/api/v2/mcp-proxies/${proxy}`)).body?.spec?.subscriptionPlans)
      .toEqual([other]);
    // Saved: it leaves the list.
    await expect(tab.card(plan)).toHaveCount(0);
  });
});
