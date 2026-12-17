/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { expect, test } from '../support/fixtures';
import { orgName, uniqueName } from '../support/env';

// Publishing an external A2A agent to an API portal from its Publish tab. Needs a reachable
// portal (PORTAL_URL, default: a portal on the host) with agents turned on that accepts
// PORTAL_SHARED_KEY (an access key made in it). Skipped without PORTAL_SHARED_KEY.
//
// The full publish needs an agent the gateway serves: an A2A proxy in front of a public A2A
// agent whose card URL is A2A_AGENT_CARD_URL (the AI Gateway fetches only public card URLs).
// Without it, only the "card can't be read" journey runs.
const portalUrl = process.env.PORTAL_URL ?? 'https://host.docker.internal:19543';
const publicUrl = process.env.PORTAL_PUBLIC_URL ?? 'https://localhost:19543/api-portal/default';
const sharedKey = process.env.PORTAL_SHARED_KEY;
const cardUrl = process.env.A2A_AGENT_CARD_URL;

const portalHandle = uniqueName('portal');
const portalName = `UI e2e ${portalHandle}`;
const agentName = uniqueName('agent');
// The organization comes from the token, not the path; the agent's project is a query parameter.
const hub = '/api/v1';

test.describe.configure({ mode: 'serial' });

test.describe('A2A agent listing', () => {
  let project = '';
  const listing = () => `${hub}/ai-hubs/${portalHandle}/agents/${agentName}`;
  const q = () => `?project=${encodeURIComponent(project)}`;
  const publishTab = () => `/org/${orgName}/project/${project}/agents/${agentName}`;
  const listingPage = () =>
    `/org/${orgName}/project/${project}/agents/${agentName}/environment/default/publish/${portalHandle}`;

  test.beforeAll(async ({ api, workerProject }) => {
    test.skip(!sharedKey, 'set PORTAL_SHARED_KEY to an access key the portal accepts');
    project = workerProject;
    const res = await api.ctx.post(`${hub}/ai-hubs`, {
      data: {
        apiVersion: 'ai-control-plane.choreolabs.com/v1',
        kind: 'ApiPortal',
        metadata: { name: portalHandle },
        spec: { displayName: portalName, url: portalUrl, publicUrl, sharedKey },
      },
    });
    expect(res.status(), await res.text()).toBe(201);
    await api.createExternalAgent(project, agentName, `UI e2e ${agentName}`);
  });

  test.afterAll(async ({ api }) => {
    if (!project) return;
    // Each step runs even when one before it fails; the first failure is still reported.
    const failures: unknown[] = [];
    const step = async (run: () => Promise<unknown>) => {
      try {
        await run();
      } catch (err) {
        failures.push(err);
      }
    };
    await step(async () => {
      // Not published (409) or never registered (404) is fine.
      const gone = await api.ctx.post(`${listing()}/change-status${q()}&action=UNPUBLISH`);
      expect([204, 404, 409], await gone.text()).toContain(gone.status());
    });
    await step(() => api.delete(api.agentPath(project, agentName)));
    await step(async () => {
      const res = await api.ctx.delete(`${hub}/ai-hubs/${portalHandle}`);
      expect([204, 404], await res.text()).toContain(res.status());
    });
    if (failures.length > 0) throw failures[0];
  });

  test('an agent whose card nobody can read cannot be published', async ({ page, api }) => {
    // Not served by the gateway and no card URL: the server says so.
    const list = await api.get(`${hub}/agents/${agentName}/publications${q()}`);
    expect(list.status, JSON.stringify(list.body)).toBe(200);
    expect(list.body).toMatchObject({ count: 0, cardStatus: 'NOT_EXPOSED' });

    // The Publish tab shows one notice instead of the AI Hubs, linking to the A2A settings.
    await page.goto(publishTab());
    await page.getByRole('tab', { name: 'Publish' }).click();
    await expect(page).toHaveURL(/\/environment\/[^/]+\/publish$/);
    await expect(page.getByText("Register the agent's card URL first")).toBeVisible();
    await expect(page.getByRole('link', { name: 'Go to A2A settings' })).toHaveAttribute(
      'href',
      /\/configure\?tab=a2a/,
    );
    await expect(page.getByRole('button', { name: `Configure & publish on ${portalName}` })).toHaveCount(0);

    // The listing page, opened directly, says why and keeps Publish off.
    await page.goto(listingPage());
    await expect(page.getByText("The agent's card can't be read")).toBeVisible();
    await expect(page.getByRole('button', { name: 'Publish', exact: true })).toBeDisabled();
    // Under the agent's Publish tab: the agent's trail continues.
    await expect(page.getByRole('navigation', { name: 'Breadcrumb' })).toContainText(
      `Publish to ${portalName}`,
    );

    // The API refuses to publish a listing without a card, naming why.
    const draft = await api.ctx.put(`${listing()}/draft${q()}`, {
      data: { displayName: 'Agent', version: 'v1', productionUrl: 'https://agent.example.com/a2a' },
    });
    expect(draft.status(), await draft.text()).toBe(200);
    const publish = await api.ctx.post(`${listing()}/change-status${q()}&action=PUBLISH`);
    expect(publish.status(), await publish.text()).toBe(400);
    expect((await publish.json()).code ?? '').toContain('DEFINITION_INVALID');
  });

  test('publish through the gateway from the listing page, then unpublish', async ({ page, api }) => {
    test.skip(!cardUrl, 'set A2A_AGENT_CARD_URL to a public A2A agent card');
    // Longer than the 90 s wait for the card below, plus the steps after it.
    test.setTimeout(240_000);
    // Route the agent through the gateway and wait for its card.
    const src = await api.ctx.put(`${hub}/agents/${agentName}/agent-card/source${q()}`, {
      data: { url: cardUrl },
    });
    expect(src.status(), await src.text()).toBeLessThan(300);
    const proxy = await api.ctx.post(`${hub}/a2a-proxies`, {
      data: {
        apiVersion: 'ai-control-plane.choreolabs.com/v1',
        kind: 'A2aProxy',
        metadata: {
          name: agentName,
          annotations: { 'ai-control-plane.choreolabs.com/project-id': project },
        },
        spec: { agent: agentName },
      },
    });
    expect(proxy.status(), await proxy.text()).toBeLessThan(300);
    await expect
      .poll(async () => (await api.get(`${hub}/agents/${agentName}/publications${q()}`)).body?.cardStatus, {
        timeout: 90_000,
      })
      .toBe('READY');
    const now = (await api.get(`${hub}/agents/${agentName}/publications${q()}`)).body;

    // The first test left a draft without a card: the page offers the agent's card.
    await page.goto(publishTab());
    await page.getByRole('tab', { name: 'Publish' }).click();
    await page.getByRole('button', { name: `Configure & publish on ${portalName}` }).click();
    await expect(page).toHaveURL(new RegExp(`/publish/${portalHandle}$`));
    // The note above the tabs offers it; the Agent Card tab would offer it a second time.
    await page.getByRole('button', { name: 'Load the current Agent Card' }).click();
    await expect(page.getByText('This listing has no Agent Card yet')).toHaveCount(0);
    await page.getByRole('tab', { name: 'Agent Card' }).click();
    await expect(page.getByRole('button', { name: 'Load the current Agent Card' })).toHaveCount(0);
    // The card URL comes from the agent with its card: shown read only, not edited.
    await expect(page.getByLabel('Agent Card URL', { exact: true })).toHaveValue(now.cardUrl);
    await page.getByRole('tab', { name: 'Details' }).click();
    const production = page.getByLabel('Production URL', { exact: true });
    await production.fill(now.agentUrl);
    await expect(page.getByText('Unsaved changes')).toBeVisible();

    // Publish saves the details, then the card, then publishes; back on the Publish tab.
    await page.getByRole('button', { name: 'Publish', exact: true }).click();
    await expect(page.getByText(`Published to ${portalName}.`)).toBeVisible({ timeout: 30_000 });
    await expect(page).toHaveURL(/\/environment\/[^/]+\/publish$/);

    // The listing holds the agent's card as the page sent it, and the gateway's URLs.
    const live = await api.get(`${listing()}/publication${q()}`);
    expect(live.status, JSON.stringify(live.body)).toBe(200);
    expect(live.body).toMatchObject({
      status: 'PUBLISHED',
      productionUrl: now.agentUrl,
      cardUrl: now.cardUrl,
    });
    const card = await api.get(`${listing()}/publication/definition${q()}`);
    expect(card.body).toEqual(now.agentCard);

    // Unpublish from the published version, confirming with the listing's name.
    await page.goto(listingPage());
    await page.getByRole('button', { name: 'Unpublish', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel(`Type "${live.body.displayName}" to confirm`).fill(live.body.displayName);
    await dialog.getByRole('button', { name: 'Unpublish' }).click();
    await expect(page.getByText(`Unpublished from ${portalName}.`)).toBeVisible();
    expect((await api.get(`${listing()}/publication${q()}`)).status).toBe(404);
  });
});
