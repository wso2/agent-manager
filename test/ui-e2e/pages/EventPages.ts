import { type Locator, type Page } from '@playwright/test';
import { orgName } from '../support/env';

// The organization's Add destination page.
export class AddDestinationPage {
  readonly url: Locator;
  readonly name: Locator;
  readonly add: Locator;

  constructor(readonly page: Page) {
    this.url = page.getByRole('textbox', { name: 'Slack URL' });
    this.name = page.getByRole('textbox', { name: 'Name', exact: true });
    this.add = page.getByRole('button', { name: 'Add destination' });
  }

  async goto(): Promise<void> {
    await this.page.goto(`/org/${orgName}/events/destinations/new`);
  }

  type(service: string): Locator {
    return this.page.getByRole('button', { name: service, exact: true });
  }
}

// The organization's New subscription page.
export class NewSubscriptionPage {
  readonly name: Locator;
  readonly events: Locator;
  readonly selectDestination: Locator;
  readonly create: Locator;

  constructor(readonly page: Page) {
    this.name = page.getByRole('textbox', { name: 'Name', exact: true });
    this.events = page.getByRole('combobox', { name: 'Events' });
    this.selectDestination = page.getByRole('button', { name: 'Select destination' });
    this.create = page.getByRole('button', { name: 'Create subscription' });
  }

  async goto(): Promise<void> {
    await this.page.goto(`/org/${orgName}/events/subscriptions/new`);
  }

  /** Opens the events list and picks one event type in it. */
  async pickEvent(type: string): Promise<void> {
    await this.events.click();
    await this.page.getByRole('listbox').getByRole('option', { name: new RegExp(`^${type.replace(/\./g, '\\.')}`) }).click();
    await this.page.keyboard.press('Escape');
  }

  /** The chip of a chosen event type. */
  chosen(type: string): Locator {
    return this.page.getByRole('button', { name: type, exact: true });
  }

  async pickDestination(name: string): Promise<void> {
    await this.selectDestination.click();
    await this.page.getByRole('button', { name: `${name}. Click to select` }).click();
  }
}

// The organization's Events page, Subscriptions tab.
export class EventSubscriptionsPage {
  constructor(readonly page: Page) {}

  async goto(): Promise<void> {
    await this.page.goto(`/org/${orgName}/events?tab=subscriptions`);
  }

  row(name: string): Locator {
    return this.page.getByRole('row').filter({ hasText: name });
  }
}
