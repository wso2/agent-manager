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

// Adding an API portal with a portal access key created in the portal (Settings →
// Portal Access Keys), then replacing the key through Edit. Needs a reachable portal
// (PORTAL_URL) that accepts PORTAL_SHARED_KEY: a portal access key made there, or the
// portal's instance key. Skipped without PORTAL_SHARED_KEY.
const portalUrl = process.env.PORTAL_URL ?? 'https://host.docker.internal:19543';
const sharedKey = process.env.PORTAL_SHARED_KEY ?? '';
// A well-formed key the portal does not know.
const wrongKey = 'ab'.repeat(32);

const portalHandle = uniqueName('added');
const portalName = `UI e2e ${portalHandle}`;
// The organization comes from the token, not the path.
const hub = '/m/ai-hub';

test.describe.configure({ mode: 'serial' });

test.describe('Add an API portal', () => {
  test.skip(!sharedKey, 'set PORTAL_SHARED_KEY to a portal access key the portal accepts');

  test.afterAll(async ({ api }) => {
    const res = await api.ctx.delete(`${hub}/api-portals/${portalHandle}`);
    expect([204, 404], await res.text()).toContain(res.status());
  });

  test('add with a portal-made key, refuse a second registration, replace the key', async ({
    page,
    api,
  }) => {
    // One way to add a portal, visible on the list (header, or the empty state).
    await page.goto(`/org/${orgName}/api-portals`);
    await expect(page.getByRole('button', { name: 'More ways to add a portal' })).toHaveCount(0);
    await page.getByRole('button', { name: 'Add API Portal' }).first().click();
    await expect(page).toHaveURL(/\/api-portals\/create$/);
    await expect(page.getByRole('heading', { name: 'Add an API Portal' })).toBeVisible();

    await page.getByLabel('Name').fill(portalName);
    await page.getByLabel('Handle').fill(portalHandle);
    await page.getByLabel('Portal URL').fill(portalUrl);
    const key = page.getByLabel('Portal access key');
    await key.fill('not-a-key');
    await expect(page.getByText('A key is 64 hexadecimal characters')).toBeVisible();
    await key.fill(sharedKey);
    await page.getByRole('button', { name: 'Add API Portal' }).click();

    // The detail page checks the connection by itself: added, and the key works as typed.
    await expect(page).toHaveURL(new RegExp(`/api-portals/${portalHandle}$`));
    await expect(page.getByText('Connected', { exact: true })).toBeVisible();
    await expect(page.getByText(/created successfully/)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Check connection' })).toHaveCount(0);

    // The same portal can't be added again in this organization, however the URL is typed.
    const again = await api.ctx.post(`${hub}/api-portals`, {
      data: {
        apiVersion: 'ai-control-plane.choreolabs.com/v1',
        kind: 'ApiPortal',
        metadata: { name: uniqueName('again') },
        spec: {
          displayName: 'Again',
          url: `${portalUrl.replace('https://', 'HTTPS://')}/`,
          sharedKey: wrongKey,
        },
      },
    });
    expect(again.status(), await again.text()).toBe(409);
    expect((await again.json()).code ?? '').toContain('API_PORTAL_URL_TAKEN');
    await page.goto(`/org/${orgName}/api-portals/create`);
    await page.getByLabel('Name').fill('Again');
    await page.getByLabel('Handle').fill(uniqueName('again'));
    await page.getByLabel('Portal URL').fill(portalUrl);
    await page.getByLabel('Portal access key').fill(wrongKey);
    await page.getByRole('button', { name: 'Add API Portal' }).click();
    // The form says which registration has it (errors show inline, not as a toast).
    await expect(
      page.getByRole('alert').filter({ hasText: new RegExp(`already registered.*${portalHandle}`) }).first(),
    ).toBeVisible();

    // Replace the key through Edit: a key the portal doesn't know is refused, the right one works again.
    const replaceKey = async (value: string) => {
      await page.goto(`/org/${orgName}/api-portals/${portalHandle}/edit`);
      await page.getByLabel('New portal access key (optional)').fill(value);
      await page.getByRole('button', { name: 'Save' }).click();
      await expect(page).toHaveURL(new RegExp(`/api-portals/${portalHandle}$`));
    };
    await replaceKey(wrongKey);
    await expect(page.getByText('Not connected', { exact: true })).toBeVisible();
    await expect(page.getByText(/refused the key/)).toBeVisible();
    await replaceKey(sharedKey);
    await expect(page.getByText('Connected', { exact: true })).toBeVisible();
    await expect(page.getByText(/updated successfully/).first()).toBeVisible();
    // The refresh button checks again: wait for that check's own answer, not the badge
    // already on screen.
    const recheck = page.waitForResponse(
      (r) =>
        r.request().method() === 'POST' &&
        new URL(r.url()).pathname.endsWith(`/api-portals/${portalHandle}/check-connection`),
    );
    await page.getByRole('button', { name: 'Check the connection again' }).click();
    expect((await recheck).status()).toBe(200);
    await expect(page.getByText('Connected', { exact: true })).toBeVisible();
  });
});
