import { AgentOverviewPage, RegisterAgentPage, SetupAgentDrawer } from '../pages/AgentPages';
import { uniqueName } from '../support/env';
import { expect, test } from '../support/fixtures';

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

// The Configure instrumentation drawer and its Configure instrumentation button come from the
// observability module: with it off, registration opens the agent without them.
test('register an external agent and copy its connection token', async ({ page, api, workerProject }) => {
  const observability = await api.moduleOn('observability');
  const handle = uniqueName('agent');
  const displayName = `Agent ${handle}`;

  const form = new RegisterAgentPage(page);
  await form.goto(workerProject);
  await expect(form.heading).toBeVisible();
  await form.register(displayName, handle);

  await expect(page).toHaveURL(new RegExp(`/agents/${handle}\\?setup=true`));
  const drawer = new SetupAgentDrawer(page);
  const overview = new AgentOverviewPage(page);

  const got = await api.getAgent(workerProject, handle);
  expect(got.status).toBe(200);
  expect(got.body.spec.displayName).toBe(displayName);

  if (!observability) {
    await expect(page.getByText(displayName).first()).toBeVisible();
    await expect(drawer.root).toBeHidden();
    await expect(overview.configureInstrumentation).toBeHidden();
    return;
  }

  // Registration opens the agent with its setup drawer, which generates a token on open.
  await expect(drawer.root).toBeVisible();
  await expect(drawer.generated).toBeVisible();
  await drawer.copyToken.click();
  const token = await page.evaluate(() => navigator.clipboard.readText());
  expect(token.split('.'), 'the copied token is a JWT').toHaveLength(3);

  await drawer.close.click();
  await expect(drawer.root).toBeHidden();
  await expect(overview.configureInstrumentation).toBeVisible();
});
