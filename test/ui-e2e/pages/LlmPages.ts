import { type Locator, type Page } from '@playwright/test';
import { orgName } from '../support/env';

export class AddLlmProviderPage {
  readonly heading: Locator;
  readonly name: Locator;
  readonly apiKey: Locator;
  readonly add: Locator;

  constructor(readonly page: Page) {
    this.heading = page.getByRole('heading', { name: 'Add LLM Service Provider' });
    this.name = page.getByLabel(/^Name/);
    this.apiKey = page.getByLabel(/^API key/);
    this.add = page.getByRole('button', { name: 'Add provider' });
  }

  async goto(): Promise<void> {
    await this.page.goto(`/org/${orgName}/llm-providers/add`);
  }

  template(name: string): Locator {
    return this.page.getByRole('button', { name: new RegExp(`^${name}\\b`) }).first();
  }
}

export class ConfigureAgentPage {
  // Configure is one of the agent's tabs; the page's heading is the agent's name.
  readonly tab: Locator;
  readonly addConfig: Locator;

  constructor(readonly page: Page) {
    this.tab = page
      .getByRole('tablist', { name: 'Agent pages' })
      .getByRole('tab', { name: 'Configure', selected: true });
    this.addConfig = page.getByRole('button', { name: 'Add model configuration' })
      .or(page.getByRole('link', { name: 'Add model configuration' })).first();
  }

  async goto(project: string, agent: string): Promise<void> {
    await this.page.goto(`/org/${orgName}/project/${project}/agents/${agent}/configure`);
  }

  config(name: string): Locator {
    return this.page.getByText(name, { exact: true });
  }
}

/** The Configure page's "Add model configuration" drawer. */
export class AddLlmConfigPage {
  readonly heading: Locator;
  readonly providerSearch: Locator;
  readonly name: Locator;
  readonly editName: Locator;
  readonly save: Locator;

  constructor(readonly page: Page) {
    this.heading = page.getByRole('heading', { name: 'Add model configuration' });
    this.providerSearch = page.getByRole('textbox', { name: 'Search providers' });
    this.name = page.getByLabel(/^Configuration name/);
    this.editName = page.getByRole('button', { name: 'Edit configuration name' });
    this.save = page.getByRole('button', { name: 'Save', exact: true });
  }

  async chooseProvider(displayName: string): Promise<void> {
    await this.providerSearch.fill(displayName);
    await this.page.getByRole('button', { name: `${displayName}. Click to select` }).click();
  }

  selected(displayName: string): Locator {
    return this.page.getByRole('button', { name: `Selected: ${displayName}. Click to change.` });
  }

  /** The generated name is read-only until unlocked with its edit icon. */
  async rename(value: string): Promise<void> {
    await this.editName.click();
    await this.name.fill(value);
  }
}
