import { AgentOverviewPage, RegisterAgentPage, SetupAgentDrawer } from '../pages/AgentPages';
import { uniqueName } from '../support/env';
import { expect, test } from '../support/fixtures';

test('register an external agent and open its setup', async ({ page, api, workerProject }) => {
  const handle = uniqueName('agent');
  const displayName = `Agent ${handle}`;

  const form = new RegisterAgentPage(page);
  await form.goto(workerProject);
  await expect(form.heading).toBeVisible();
  await form.register(displayName, handle);

  // Registration opens the agent with its setup drawer.
  await expect(page).toHaveURL(new RegExp(`/agents/${handle}\\?setup=true`));
  const drawer = new SetupAgentDrawer(page);
  await expect(drawer.root).toBeVisible();

  const got = await api.getAgent(workerProject, handle);
  expect(got.status).toBe(200);
  expect(got.body.spec.displayName).toBe(displayName);

  // This stack runs with observability off, so the setup asks for no span key.
  await expect(drawer.observabilityOff).toBeVisible();
  await expect(drawer.generate).toHaveCount(0);

  await drawer.close.click();
  await expect(drawer.root).toBeHidden();
  await expect(new AgentOverviewPage(page).viewApiKey).toBeVisible();
});
