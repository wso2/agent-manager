import { expect, test } from '@playwright/test';
import { LoginPage } from '../pages/LoginPage';
import { OrgOverviewPage } from '../pages/OrgOverviewPage';
import { Shell } from '../pages/Shell';
import { MockOidcSignInPage } from '../pages/MockOidcSignInPage';
import { ThunderSignInPage } from '../pages/ThunderSignInPage';
import { adminPassword, adminUser, authMode, oidcURL, orgName } from '../support/env';

// Signs in through the console's form, so it starts signed out (no stored
// session). The form is file sign-in's; with an identity provider the console
// sends people to it instead (below).
test.describe('sign-in', () => {
  test.skip(authMode !== 'file', 'the sign-in form is file sign-in (ACP_AUTH_MODE=file)');

  test('a wrong password is refused and the form stays', async ({ page }) => {
    const login = new LoginPage(page);
    await login.goto();
    await login.signInAs(adminUser, 'not-the-password');
    await expect(login.error).toBeVisible();
    await expect(page).toHaveURL(/\/login/);
    await expect(login.heading).toBeVisible();
  });

  test('a deep link while signed out goes to sign-in', async ({ page }) => {
    await page.goto(`/org/${orgName}/projects`);
    await expect(new LoginPage(page).heading).toBeVisible();
  });

  test('the admin signs in and reaches the organization home', async ({ page }) => {
    const login = new LoginPage(page);
    await login.goto();
    await expect(login.signIn).toBeDisabled();
    await login.signInAs(adminUser, adminPassword());

    // Sign-in lands on the organization home.
    const overview = new OrgOverviewPage(page);
    await expect(page).toHaveURL(new RegExp(`/org/${orgName}$`));
    await expect(overview.greeting).toBeVisible();
    await expect(overview.startHere).toBeVisible();

    // The session survives a reload.
    await page.reload();
    await expect(overview.greeting).toBeVisible();
  });
});

// Signs in through ThunderID, the identity provider, starting signed out.
test.describe('sign-in through the identity provider', () => {
  test.skip(authMode !== 'idp', 'needs an identity provider (ACP_AUTH_MODE=idp)');

  test('a deep link while signed out goes to the identity provider and back', async ({ page }) => {
    await page.goto(`/org/${orgName}/projects`);
    const thunder = new ThunderSignInPage(page);
    await thunder.waitFor();
    await thunder.signInAs(adminUser, adminPassword());

    // Sign-in lands back in the console, signed in.
    const shell = new Shell(page);
    await expect(page).toHaveURL(new RegExp(`/org/${orgName}`));
    await expect(shell.org).toBeVisible();

    // The session survives a reload.
    await page.reload();
    await expect(shell.org).toBeVisible();
  });

  test('a wrong password is refused at the identity provider', async ({ page }) => {
    await page.goto('/login');
    const thunder = new ThunderSignInPage(page);
    await thunder.waitFor();
    await thunder.signInAs(adminUser, 'not-the-password');
    await expect(thunder.error).toBeVisible();
    await expect(page).toHaveURL(/\/gate\/signin/);
  });
});

// Signs in through the mock OpenID Connect provider, an identity provider that
// isn't ThunderID, starting signed out.
test.describe('sign-in through another OpenID Connect provider', () => {
  test.skip(authMode !== 'oidc', 'needs the mock OpenID Connect provider (ACP_AUTH_MODE=oidc)');

  test('deep link survives the provider round trip', async ({ page }) => {
    await page.goto(`/org/${orgName}/projects`);
    const provider = new MockOidcSignInPage(page);
    await provider.waitFor();
    await provider.signInAs(adminUser);

    // Back on the page that was asked for, signed in to the token's organization.
    const shell = new Shell(page);
    await expect(page).toHaveURL(new RegExp(`/org/${orgName}/projects$`));
    await expect(shell.org).toBeVisible();

    // The session survives a reload.
    await page.reload();
    await expect(shell.org).toBeVisible();
  });

  test('signing out ends the session at the provider', async ({ page }) => {
    await page.goto('/login');
    const provider = new MockOidcSignInPage(page);
    await provider.waitFor();
    await provider.signInAs(adminUser);
    await expect(new Shell(page).org).toBeVisible();

    // The user menu shows the name from the ID token ("Admin User").
    await page.getByText('AU', { exact: true }).first().click();
    const endSession = page.waitForRequest((request) => request.url().startsWith(`${oidcURL}/endsession`));
    await page.getByText('Sign out', { exact: true }).click();

    // The provider ends its session, then the console starts sign-in again.
    await endSession;
    await provider.waitFor();
  });
});
