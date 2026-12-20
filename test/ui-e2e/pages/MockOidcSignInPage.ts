import { expect, type Locator, type Page } from '@playwright/test';
import { oidcURL } from '../support/env';

// The mock OpenID Connect provider's login form (.github/compose/oidc.yml),
// where the console sends people with ACP_AUTH_MODE=oidc. It takes any user
// name and no password.
export class MockOidcSignInPage {
  readonly username: Locator;

  constructor(readonly page: Page) {
    this.username = page.locator('input[name="username"]');
  }

  async waitFor(): Promise<void> {
    // The console leaves /login for the provider before /login finishes
    // loading. waitForURL fails on that aborted load, and so does toHaveURL,
    // which calls it, so poll the URL.
    await expect.poll(() => this.page.url()).toContain(`${oidcURL}/authorize`);
    await this.username.waitFor();
  }

  async signInAs(username: string): Promise<void> {
    await this.username.fill(username);
    await this.username.press('Enter');
  }
}
