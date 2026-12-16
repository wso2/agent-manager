import { type Locator, type Page } from '@playwright/test';
import { orgName } from '../support/env';

export class RegisterAgentPage {
  readonly heading: Locator;
  readonly name: Locator;
  readonly handle: Locator;
  readonly editHandle: Locator;
  readonly submit: Locator;

  constructor(readonly page: Page) {
    this.heading = page.getByRole('heading', { name: 'Register an Externally-Hosted Agent' });
    this.name = page.getByLabel(/^Name/);
    this.handle = page.getByLabel(/^Agent handle/);
    this.editHandle = page.getByRole('button', { name: 'Edit agent handle' });
    this.submit = page.getByRole('button', { name: 'Register', exact: true });
  }

  /** The agent-type picker redirects here while external is the only type. */
  async goto(project: string): Promise<void> {
    await this.page.goto(`/org/${orgName}/project/${project}/newAgent`);
  }

  async register(displayName: string, handle: string): Promise<void> {
    await this.name.fill(displayName);
    await this.editHandle.click();
    await this.handle.fill(handle);
    await this.submit.click();
  }
}

export class AgentOverviewPage {
  // Reopens the setup drawer (?setup=true): in the setup checklist's title row while
  // nothing is configured, then in the agent map's header.
  readonly configureInstrumentation: Locator;

  constructor(readonly page: Page) {
    this.configureInstrumentation = page.getByRole('button', { name: 'Configure instrumentation' });
  }

  async goto(project: string, agent: string): Promise<void> {
    await this.page.goto(`/org/${orgName}/project/${project}/agents/${agent}`);
  }
}

// The drawer the agent page opens after registration (?setup=true).
export class SetupAgentDrawer {
  readonly root: Locator;
  readonly generate: Locator;
  readonly copyToken: Locator;
  readonly generated: Locator;
  readonly close: Locator;

  constructor(readonly page: Page) {
    // Titled like the button that opens it, so it is found by its key step instead.
    this.root = page.getByRole('dialog').filter({ hasText: 'Token Duration' })
      .or(page.getByRole('presentation').filter({ hasText: 'Token Duration' })).first();
    this.generate = this.root.getByRole('button', { name: /^(Generate|Regenerate)$/ });
    this.copyToken = this.root.getByRole('button', { name: 'Copy API key' });
    this.generated = this.root.getByText(/Token generated successfully/);
    this.close = this.root.getByRole('button', { name: 'Close' });
  }
}
