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

import { request as playwrightRequest, type Page } from '@playwright/test';
import { expect, test } from '../support/fixtures';
import { orgName, uniqueName } from '../support/env';

// Publishing an organization MCP server to an API portal from its listing page.
// Needs a reachable portal (PORTAL_URL, default: a portal on the host) that accepts
// PORTAL_SHARED_KEY (a portal access key made in it), and a deployed MCP server with tools
// (MCP_SERVER, default: deepwiki). Skipped without PORTAL_SHARED_KEY.
const portalUrl = process.env.PORTAL_URL ?? 'https://host.docker.internal:19543';
const publicUrl = process.env.PORTAL_PUBLIC_URL ?? 'https://localhost:19543/api-portal/default';
const proxyId = process.env.MCP_SERVER ?? 'deepwiki';
const sharedKey = process.env.PORTAL_SHARED_KEY;

const portalHandle = uniqueName('portal');
const portalName = `UI e2e ${portalHandle}`;
// The organization comes from the token, not the path.
const hub = '/api/v1';
const listing = `${hub}/api-portals/${portalHandle}/mcp-proxies/${proxyId}`;

/** This portal's card on the Publish tab. */
const portalCard = (page: Page) => page.getByRole('group', { name: portalName, exact: true });

test.describe.configure({ mode: 'serial' });

test.describe('MCP server listing page', () => {
  test.beforeAll(async ({ api }) => {
    test.skip(!sharedKey, 'set PORTAL_SHARED_KEY to a portal access key the portal accepts');
    const res = await api.ctx.post(`${hub}/api-portals`, {
      data: {
        apiVersion: 'ai-control-plane.choreolabs.com/v1',
        kind: 'ApiPortal',
        metadata: { name: portalHandle },
        spec: { displayName: portalName, url: portalUrl, publicUrl, sharedKey },
      },
    });
    expect(res.status(), await res.text()).toBe(201);
    const check = await (await api.ctx.post(`${hub}/api-portals/${portalHandle}/check-connection`)).json();
    test.skip(!check.ok, `the portal is not reachable: ${check.message}`);
  });

  test.afterAll(async ({ api }) => {
    // Nothing was registered when beforeAll skipped for want of a key (and with the
    // ai-hub module off, the calls below answer 501).
    test.skip(!sharedKey, 'set PORTAL_SHARED_KEY to a portal access key the portal accepts');
    // Not published (409) or never registered (404) is fine; after any other failure the
    // registration stays, as the listing is still on the portal and can be removed only through it.
    const gone = await api.ctx.post(`${listing}/unpublish`);
    expect([204, 404, 409], await gone.text()).toContain(gone.status());
    const res = await api.ctx.delete(`${hub}/api-portals/${portalHandle}`);
    expect([204, 404], await res.text()).toContain(res.status());
  });

  test('configure, publish, republish, unpublish, then publish again', async ({ page, api }) => {
    const listingPage = `/org/${orgName}/mcp-proxies/view/${proxyId}/publish/${portalHandle}`;
    // After Publish, Unpublish or Deprecate the listing page goes back to where it was opened.
    const backOnPublishTab = async (toast: string, status: string) => {
      await expect(page.getByText(toast)).toBeVisible();
      await expect(page).toHaveURL(/[?&]tab=publish/);
      // The card has the new status already, not the one from before.
      await expect(portalCard(page).getByText(status, { exact: true })).toBeVisible();
    };

    // From the MCP server's page, Publish tab: this portal's card → Configure & publish.
    await page.goto(`/org/${orgName}/mcp-proxies/view/${proxyId}`);
    await page.getByRole('tab', { name: 'Publish' }).click();
    await expect(page).toHaveURL(/[?&]tab=publish/);
    await page.getByRole('button', { name: `Configure & publish on ${portalName}` }).click();
    // Under the server's own page: its trail continues, and Proxies stays highlighted.
    await expect(page).toHaveURL(new RegExp(`/mcp-proxies/view/${proxyId}/publish/${portalHandle}$`));
    await expect(page.getByRole('heading', { name: /^Publish / })).toBeVisible();
    const trail = page.getByRole('navigation', { name: 'Breadcrumb' });
    await expect(trail).toContainText(/^MCP proxies.+Publish to /);
    await expect(trail).toContainText(`Publish to ${portalName}`);
    // Nothing is live yet: the Published side of the version switch is off.
    await expect(page.getByRole('button', { name: 'Published', exact: true })).toBeDisabled();

    // The listing offers the plans the server offers; a server that offers none points to its plans.
    await page.getByRole('tab', { name: 'Subscription plans' }).click();
    await expect(
      page.getByText(/of \d+ plans selected$|^This MCP proxy offers no subscription plans$/),
    ).toBeVisible();
    await expect(page.getByRole('tab', { name: 'Documentation' })).toHaveCount(0);

    // Details: the defaults come from the server; the form starts clean.
    await page.getByRole('tab', { name: 'Details' }).click();
    const name = page.getByLabel('Name', { exact: true });
    await expect(name).not.toHaveValue('');
    await name.fill('UI e2e DeepWiki');
    await expect(page.getByText('Unsaved changes')).toBeVisible();

    // Tools: all of the server's are ticked; leave one out.
    await page.getByRole('tab', { name: 'Tools' }).click();
    const toolBoxes = page.getByRole('checkbox', { name: /^List / });
    const before = await toolBoxes.count();
    expect(before).toBeGreaterThan(0);
    await expect(page.getByText(`Selected: ${before} of ${before}`)).toBeVisible();
    // A server with one tool keeps it: a listing needs at least one.
    const listed = Math.max(before - 1, 1);
    if (before > 1) {
      await toolBoxes.first().uncheck();
      await expect(page.getByText(`Selected: ${before - 1} of ${before}`)).toBeVisible();
      await expect(page.getByRole('checkbox', { name: 'Select all tools' })).toHaveAttribute(
        'data-indeterminate',
        'true',
      );
    }

    await page.getByRole('button', { name: 'Save draft' }).click();
    await expect(page.getByText('Draft saved.')).toBeVisible();
    await expect(page.getByText(/^Edited /)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save draft' })).toBeDisabled();
    const draft = await (await api.ctx.get(`${listing}/draft`)).json();
    expect(draft.displayName).toBe('UI e2e DeepWiki');
    const draftDef = await (await api.ctx.get(`${listing}/draft/definition`)).json();
    expect(draftDef.tools).toHaveLength(listed);

    // Publish: the portal accepts it; the listing keeps the hand-picked tools.
    await page.getByRole('button', { name: 'Publish', exact: true }).click();
    await backOnPublishTab(`Published to ${portalName}.`, 'Published');
    const liveDef = await (await api.ctx.get(`${listing}/publication/definition`)).json();
    expect(liveDef.tools).toHaveLength(listed);

    // Opened again, the page shows the live listing first, read only, in its own frame.
    await page.goto(listingPage);
    await expect(page.getByRole('group', { name: 'Published version' })).toBeVisible();
    await expect(page.getByText(/^Updated /)).toBeVisible();
    await expect(page.getByLabel('Name', { exact: true })).toHaveValue('UI e2e DeepWiki');
    await expect(page.getByLabel('Name', { exact: true })).toBeDisabled();
    await expect(page.getByRole('link', { name: 'View in portal' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save draft' })).toBeHidden();

    // Edit the draft and republish.
    await page.getByRole('button', { name: 'Draft', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Save draft' })).toBeDisabled();
    await page.getByLabel('Version', { exact: true }).fill('v2');
    await expect(page.getByText('Unsaved changes')).toBeVisible();
    await page.getByRole('button', { name: 'Republish' }).click();
    await backOnPublishTab(`Published to ${portalName}.`, 'Published');
    const live = await (await api.ctx.get(`${listing}/publication`)).json();
    expect(live.version).toBe('v2');

    // Unpublish from the published version's action bar; the listing stays as a draft.
    // It asks for the listing's name first.
    await page.goto(listingPage);
    await page.getByRole('button', { name: 'Unpublish', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('button', { name: 'Unpublish' })).toBeDisabled();
    await dialog.getByLabel('Type "UI e2e DeepWiki" to confirm').fill('UI e2e DeepWiki');
    await dialog.getByRole('button', { name: 'Unpublish' }).click();
    await expect(page.getByText(`Unpublished from ${portalName}.`)).toBeVisible();
    expect((await api.ctx.get(`${listing}/publication`)).status()).toBe(404);

    // Back on the Publish tab (a deep link): the card has no one-click Publish yet;
    // Configure & publish opens the listing page, which publishes the draft.
    await page.goto(`/org/${orgName}/mcp-proxies/view/${proxyId}?tab=publish`);
    await expect(page.getByRole('button', { name: `More publish options for ${portalName}` })).toHaveCount(0);
    await page.getByRole('button', { name: `Configure & publish on ${portalName}` }).click();
    await page.getByRole('button', { name: 'Publish', exact: true }).click();
    await expect
      .poll(async () => (await api.ctx.get(`${listing}/publication`)).status())
      .toBe(200);
  });

  test('thumbnail, landing page, agent visibility, published view, deprecate', async ({ page, api }) => {
    // The first test left the listing published, with no draft.
    const portalApi = await playwrightRequest.newContext({
      baseURL: publicUrl,
      ignoreHTTPSErrors: true,
      extraHTTPHeaders: { Authorization: `SharedKey ${sharedKey}` },
    });
    const onPortal = async () =>
      (await portalApi.get(`/api-portal/api/v0.9/mcp-servers/${proxyId}`)).json();
    const listingPage = `/org/${orgName}/mcp-proxies/view/${proxyId}/publish/${portalHandle}`;
    /** Opens the listing page on its draft (a live listing opens on the published version). */
    const openDraft = async () => {
      await page.goto(listingPage);
      await page.getByRole('button', { name: 'Draft', exact: true }).click();
      await expect(page.getByRole('group', { name: 'Draft version' })).toBeVisible();
    };

    await openDraft();

    // Details: hide from agents, add a thumbnail; a non-image is refused in the form.
    const visible = page.getByLabel('Make this MCP proxy discoverable by AI agents');
    await expect(visible).toBeChecked();
    await visible.uncheck();
    const picker = page.getByLabel('Thumbnail image');
    await picker.setInputFiles({ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('x') });
    await expect(page.getByRole('alert').filter({ hasText: 'Only JPEG and PNG' })).toBeVisible();
    await picker.setInputFiles({ name: 'icon.png', mimeType: 'image/png', buffer: PNG });
    await expect(page.getByRole('button', { name: 'Change thumbnail' })).toBeAttached();

    // Tools: select all, none (publishing then needs a choice), all again.
    await page.getByRole('tab', { name: 'Tools' }).click();
    const selectAll = page.getByRole('checkbox', { name: 'Select all tools' });
    await selectAll.check();
    const total = await page.getByRole('checkbox', { name: /^List / }).count();
    await expect(page.getByText(`Selected: ${total} of ${total}`)).toBeVisible();
    await selectAll.uncheck();
    await expect(page.getByText('Select at least one tool, resource or prompt to publish.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Republish' })).toBeDisabled();
    await selectAll.check();

    // Landing page: empty until created from the listing's details; then own Markdown, with
    // HTML that is removed on save; the preview beside the editor renders it.
    await page.getByRole('tab', { name: 'Landing page' }).click();
    await expect(page.getByText('No landing page')).toBeVisible();
    await page.getByRole('button', { name: 'Create from MCP proxy details' }).click();
    const markdown = page.getByLabel('Landing page (Markdown)');
    await expect(markdown).toHaveValue(/^# UI e2e DeepWiki\n/);
    await expect(page.getByText(/Copied from the MCP proxy details when created/)).toBeVisible();
    const { gatewayUrl } = await (await api.ctx.get(`${hub}/mcp-proxies/${proxyId}/publications`)).json();
    expect(gatewayUrl, 'the proxy must be deployed').toBeTruthy();
    const escapedUrl = gatewayUrl.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    await expect(markdown).toHaveValue(
      new RegExp(`## Connect[\\s\\S]*${escapedUrl}[\\s\\S]*## Tools\\n\\n- \\*\\*`),
    );
    await expect(page.getByRole('button', { name: 'Create from MCP proxy details' })).toBeHidden();
    await markdown.fill('# E2E landing\n<script>alert(1)</script>Connect with any MCP client.');
    await expect(page.getByRole('heading', { name: 'E2E landing' })).toBeVisible();

    await page.getByRole('button', { name: 'Republish' }).click();
    await expect(page.getByText(`Published to ${portalName}.`)).toBeVisible();
    await expect
      .poll(async () => (await (await api.ctx.get(`${listing}/publication`)).json()).hasThumbnail)
      .toBe(true);
    const live = await (await api.ctx.get(`${listing}/publication`)).json();
    expect(live).toMatchObject({ agentVisibility: 'HIDDEN', hasThumbnail: true, hasLandingPage: true });
    const stored = await (await api.ctx.get(`${listing}/publication/landing-page`)).text();
    expect(stored).toBe('# E2E landing\nConnect with any MCP client.');

    // The portal has the listing's details and its content.
    expect(await onPortal()).toMatchObject({ agentVisibility: 'HIDDEN', status: 'PUBLISHED' });
    const icon = await portalApi.get(
      `/api-portal/api/v0.9/mcp-servers/${proxyId}/assets?type=IMAGE&fileName=api-icon.png`,
    );
    expect(icon.status()).toBe(200);
    expect(Buffer.from(await icon.body()).subarray(0, 8)).toEqual(PNG.subarray(0, 8));

    // Draft / Published: Published is read-only and shows the portal's version and page.
    await openDraft();
    const version = page.getByLabel('Version', { exact: true });
    const liveVersion = await version.inputValue();
    await version.fill('v-next');
    await page.getByRole('button', { name: 'Published', exact: true }).click();
    await expect(page.getByLabel('Version', { exact: true })).toHaveValue(liveVersion);
    await expect(page.getByLabel('Version', { exact: true })).toBeDisabled();
    await expect(page.getByRole('button', { name: 'Save draft' })).toBeHidden();
    await page.getByRole('tab', { name: 'Landing page' }).click();
    await expect(page.getByRole('region', { name: 'Published page' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'E2E landing' })).toBeVisible();
    await page.getByRole('button', { name: 'Draft', exact: true }).click();
    await page.getByRole('tab', { name: 'Details' }).click();
    await expect(page.getByLabel('Version', { exact: true })).toHaveValue('v-next');
    await page.getByLabel('Version', { exact: true }).fill(liveVersion);
    await expect(page.getByText('Unsaved changes')).toBeHidden();

    // Deprecate: picked from the split button's menu, then run. It stays listed, marked as
    // deprecated. As Unpublish (and AI Workspace), it asks for the listing's name first.
    const liveName = (await (await api.ctx.get(`${listing}/publication`)).json()).displayName;
    await page.getByRole('button', { name: 'More publish actions' }).click();
    await page.getByRole('menuitem', { name: 'Deprecate' }).click();
    await page.getByRole('button', { name: 'Deprecate', exact: true }).click();
    const deprecateDialog = page.getByRole('dialog');
    await expect(deprecateDialog.getByRole('button', { name: 'Deprecate' })).toBeDisabled();
    await deprecateDialog.getByLabel(`Type "${liveName}" to confirm`).fill(liveName);
    await deprecateDialog.getByRole('button', { name: 'Deprecate' }).click();
    await expect(page.getByText(`Deprecated on ${portalName}.`)).toBeVisible();
    expect((await (await api.ctx.get(`${listing}/publication`)).json()).status).toBe('DEPRECATED');
    expect(await onPortal()).toMatchObject({ status: 'DEPRECATED', agentVisibility: 'HIDDEN' });
    const deprecateAgain = await api.ctx.post(`${listing}/deprecate`);
    expect(deprecateAgain.status()).toBe(409);
    expect((await deprecateAgain.json()).code).toBe('PUBLICATION_STATE_CONFLICT');

    // The Publish tab shows it as deprecated, still counted as listed.
    await page.goto(`/org/${orgName}/mcp-proxies/view/${proxyId}?tab=publish`);
    const { list } = await (await api.ctx.get(`${hub}/mcp-proxies/${proxyId}/publications`)).json();
    const listedOn = list.filter((p: { state: string }) => p.state !== 'DRAFT').length;
    await expect(page.getByText(new RegExp(`^Published to ${listedOn} of \\d+ AI Hubs?$`))).toBeVisible();
    await expect(portalCard(page).getByText('Deprecated', { exact: true })).toBeVisible();

    // Publishing again lifts the deprecation and keeps the content.
    await page.goto(listingPage);
    await expect(page.getByText(/^Deprecated /)).toBeVisible();
    await page.getByRole('button', { name: 'Draft', exact: true }).click();
    await page.getByRole('button', { name: 'Publish', exact: true }).click();
    await expect.poll(async () => (await onPortal()).status).toBe('PUBLISHED');
    await expect(portalCard(page).getByText('Published', { exact: true })).toBeVisible();
    expect(await onPortal()).toMatchObject({ status: 'PUBLISHED', agentVisibility: 'HIDDEN' });
    const again = await (await api.ctx.get(`${listing}/publication`)).json();
    expect(again).toMatchObject({ status: 'PUBLISHED', hasThumbnail: true, hasLandingPage: true });
    // The content went out again with the new draft: the portal still serves the icon.
    const iconAgain = await portalApi.get(
      `/api-portal/api/v0.9/mcp-servers/${proxyId}/assets?type=IMAGE&fileName=api-icon.png`,
    );
    expect(iconAgain.status()).toBe(200);

    // Editing a live listing that has a landing page: once published, the page shows the new
    // text, not what it had cached for the live listing before the draft existed.
    await openDraft();
    await page.getByRole('tab', { name: 'Landing page' }).click();
    const newPage = '# E2E landing v2\nNow with more tools.';
    await page.getByLabel('Landing page (Markdown)').fill(newPage);
    await page.getByRole('button', { name: 'Republish' }).click();
    await expect
      .poll(async () => (await api.ctx.get(`${listing}/publication/landing-page`)).text())
      .toBe(newPage);
    // Reopened from the card, not reloaded: a reload would hide a stale cache.
    await expect(page).toHaveURL(/[?&]tab=publish/);
    await portalCard(page).getByRole('button', { name: /^Configure & publish/ }).click();
    await page.getByRole('tab', { name: 'Landing page' }).click();
    await expect(page.getByRole('heading', { name: 'E2E landing v2' })).toBeVisible();
    await page.getByRole('button', { name: 'Draft', exact: true }).click();
    await expect(page.getByLabel('Landing page (Markdown)')).toHaveValue(newPage);
    await expect(page.getByRole('button', { name: 'Save draft' })).toBeDisabled();

    // An image that is refused (it isn't really a PNG) doesn't keep the rest from being saved.
    const editedPage = '# E2E landing v3\nSaved all the same.';
    await page.getByLabel('Landing page (Markdown)').fill(editedPage);
    await page.getByRole('tab', { name: 'Details' }).click();
    await page.getByLabel('Version', { exact: true }).fill('v3');
    await page
      .getByLabel('Thumbnail image')
      .setInputFiles({ name: 'fake.png', mimeType: 'image/png', buffer: Buffer.from('GIF89a-not-a-png') });
    await page.getByRole('button', { name: 'Save draft' }).click();
    await expect(page.getByRole('alert').filter({ hasText: /PNG or JPEG/ }).first()).toBeVisible();
    // Editable again only once the page has refreshed and settled (refill done or skipped).
    await expect(page.getByLabel('Version', { exact: true })).toBeEnabled();
    await expect(page.getByLabel('Version', { exact: true })).toHaveValue('v3');
    await page.getByRole('tab', { name: 'Landing page' }).click();
    await expect(page.getByLabel('Landing page (Markdown)')).toHaveValue(editedPage);
    await expect(page.getByText('Unsaved changes')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Save draft' })).toBeDisabled();
    expect((await (await api.ctx.get(`${listing}/draft`)).json()).version).toBe('v3');
    expect(await (await api.ctx.get(`${listing}/draft/landing-page`)).text()).toBe(editedPage);
    // The new draft keeps the published image.
    expect((await api.ctx.get(`${listing}/draft/thumbnail`)).status()).toBe(200);
    await portalApi.dispose();
  });
});

// A 1x1 transparent PNG.
const PNG = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==',
  'base64',
);
