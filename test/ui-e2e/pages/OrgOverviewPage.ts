import { type Locator, type Page } from '@playwright/test';
import { orgName } from '../support/env';

export class OrgOverviewPage {
  readonly greeting: Locator;
  readonly startHere: Locator;
  readonly addAgent: Locator;

  constructor(readonly page: Page) {
    this.greeting = page.getByRole('heading', { level: 1, name: /^Hello/ });
    this.startHere = page.getByRole('heading', { name: /^Govern every agent and/ });
    this.addAgent = page.getByRole('button', { name: 'Add agent', exact: true });
  }

  async goto(): Promise<void> {
    await this.page.goto(`/org/${orgName}`);
  }
}
