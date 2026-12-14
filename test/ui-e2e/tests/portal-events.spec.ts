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

// Receiving portal events: the portal page's "Portal events" card issues the portal's
// webhook secret (the AI Hub's /webhook-secrets; id = the portal's handle, name = the
// portal's name), shows its value once, rotates it, lists the versions in a
// table with a delete icon per row (the last row deletes the whole secret), and shows
// how to add the webhook in the portal. It never writes to the portal. Needs a
// reachable portal (PORTAL_URL) that accepts PORTAL_SHARED_KEY, as portal-add.spec.ts
// does. Skipped without PORTAL_SHARED_KEY.
const portalUrl = process.env.PORTAL_URL ?? 'https://host.docker.internal:19543';
const sharedKey = process.env.PORTAL_SHARED_KEY ?? '';

const portalHandle = uniqueName('events');
const portalName = `UI e2e ${portalHandle}`;
const hub = '/api/v1';
const secretValue = /^whsec_[0-9a-f]{64}$/;
const copyNow = "Copy it now. It won't be shown again.";

test.describe.configure({ mode: 'serial' });

test.describe('Receive portal events', () => {
  test.skip(!sharedKey, 'set PORTAL_SHARED_KEY to a portal access key the portal accepts');

  test.beforeAll(async ({ api }) => {
    const res = await api.ctx.post(`${hub}/api-portals`, {
      data: {
        apiVersion: 'ai-control-plane.choreolabs.com/v1',
        kind: 'ApiPortal',
        metadata: { name: portalHandle },
        spec: { displayName: portalName, url: portalUrl, sharedKey },
      },
    });
    expect(res.status(), await res.text()).toBe(201);
  });

  test.afterAll(async ({ api }) => {
    // Both are tried before either is judged: a portal left behind fails the next run.
    const secret = await api.ctx.delete(`${hub}/webhook-secrets/${portalHandle}`);
    const portal = await api.ctx.delete(`${hub}/api-portals/${portalHandle}`);
    expect([204, 404], await secret.text()).toContain(secret.status());
    expect([204, 404], await portal.text()).toContain(portal.status());
  });

  test('issue the webhook secret once, rotate it, delete versions', async ({
    page,
    api,
  }) => {
    const card = page.locator('.MuiCard-root', { has: page.getByText('Portal events', { exact: true }) });
    const readSecret = () => api.ctx.get(`${hub}/webhook-secrets/${portalHandle}`);

    await page.goto(`/org/${orgName}/api-portals/${portalHandle}`);
    await expect(card).toBeVisible();

    // The instructions are there before any secret: the receiver URL.
    await expect(card.getByText(/^\S+\/m\/ai-hub\/webhooks\/events$/).first()).toBeVisible();

    // No portal reference to fill in. Generate: the value is shown once.
    await expect(card.getByLabel(/Portal reference/)).toHaveCount(0);
    await card.getByRole('button', { name: 'Generate webhook secret' }).click();
    await expect(card.getByText(copyNow)).toBeVisible();
    const first = (await card.getByText(secretValue).first().textContent())?.trim() ?? '';
    expect(first).toMatch(secretValue);

    // The API never returns the value again; the secret's id is the portal's handle and
    // its name the portal's name.
    const read = await readSecret();
    expect(read.status(), await read.text()).toBe(200);
    const stored = await read.json();
    expect(stored.secret).toBeUndefined();
    expect(stored.id).toBe(portalHandle);
    expect(stored.name).toBe(portalName);
    expect(stored.orgRef).toBeFalsy();
    expect(stored.versions).toHaveLength(1);
    const masked1: string = stored.versions[0].maskedSecret;
    expect(first.endsWith(masked1.slice(-4))).toBe(true);

    // After a reload the value is gone; the versions table shows v1 masked, and Rotate
    // replaces Generate.
    await page.reload();
    await expect(card.getByText(copyNow)).toHaveCount(0);
    const row1 = card.getByRole('row', { name: /^v1\b/ });
    await expect(row1.getByRole('cell', { name: 'v1', exact: true })).toBeVisible();
    await expect(row1.getByRole('cell', { name: masked1, exact: true })).toBeVisible();
    await expect(card.getByRole('button', { name: 'Generate webhook secret' })).toHaveCount(0);

    // Rotate: a new value, shown once; both versions are kept, newest first.
    await card.getByRole('button', { name: 'Rotate' }).click();
    await expect(card.getByText(copyNow)).toBeVisible();
    const second = (await card.getByText(secretValue).first().textContent())?.trim() ?? '';
    expect(second).toMatch(secretValue);
    expect(second).not.toBe(first);
    const rotated = await (await readSecret()).json();
    expect(rotated.versions.map((v: { version: number }) => v.version)).toEqual([2, 1]);
    await expect(card.getByRole('cell', { name: 'v2', exact: true })).toBeVisible();

    // Delete v2 (not the last): that version goes, and its value is no longer offered.
    await card.getByRole('button', { name: 'Delete version 2' }).click();
    const versionDialog = page.getByRole('dialog', { name: 'Delete version 2?' });
    await versionDialog.getByRole('button', { name: 'Delete' }).click();
    await expect(versionDialog).toHaveCount(0);
    await expect(card.getByText(copyNow)).toHaveCount(0);
    await expect(card.getByRole('cell', { name: 'v2', exact: true })).toHaveCount(0);
    const afterVersion = await (await readSecret()).json();
    expect(afterVersion.versions.map((v: { version: number }) => v.version)).toEqual([1]);

    // Delete v1, the last version: the whole secret goes, after a warning and typing the
    // portal's name. The card offers Generate again.
    await card.getByRole('button', { name: 'Delete version 1' }).click();
    const secretDialog = page.getByRole('dialog', { name: 'Delete the webhook secret?' });
    await expect(secretDialog.getByText(/It's the only version\. Events from .* will be refused/)).toBeVisible();
    await secretDialog.getByLabel(`Type "${portalName}" to confirm`).fill(portalName);
    await secretDialog.getByRole('button', { name: 'Delete' }).click();
    await expect(secretDialog).toHaveCount(0);
    // The dialog closes at once; the card offers Generate again once the delete is done.
    await expect(card.getByRole('button', { name: 'Generate webhook secret' })).toBeVisible();
    expect((await readSecret()).status()).toBe(404);
  });
});
