import { AddDestinationPage, EventSubscriptionsPage, NewSubscriptionPage } from '../pages/EventPages';
import { uniqueName } from '../support/env';
import { expect, test } from '../support/fixtures';

const destinations = '/api/v2/events/destinations';
const subscriptions = '/api/v2/events/subscriptions';

test.describe('event subscriptions', () => {
  const destinationName = uniqueName('dest');
  const subscriptionName = uniqueName('sub');
  let destinationId: string | undefined;
  let subscriptionId: string | undefined;

  test.afterAll(async ({ api }) => {
    // A step that failed after creating something left its id unrecorded: find it by the
    // name this test gave it.
    if (!subscriptionId) {
      const listed = await api.get(subscriptions);
      subscriptionId = listed.body?.subscriptions?.find((s: any) => s.name === subscriptionName)?.id;
    }
    if (!destinationId) {
      const listed = await api.get(destinations);
      destinationId = listed.body?.destinations?.find((d: any) => d.name === destinationName)?.id;
    }
    // The subscription first: a destination a subscription uses can't be deleted.
    if (subscriptionId) {
      expect(await api.delete(`${subscriptions}/${subscriptionId}`), 'delete the subscription').toBe(204);
    }
    if (destinationId) {
      expect(await api.delete(`${destinations}/${destinationId}`), 'delete the destination').toBe(204);
    }
  });

  test('add a Slack destination and subscribe events to it', async ({ page, api }) => {
    await test.step('add a destination', async () => {
      const add = new AddDestinationPage(page);
      await add.goto();
      await add.type('Slack').click();
      // A well-formed webhook URL with a made-up token: nothing is sent to Slack.
      await add.url.fill('slack://hook:T0000E2E0-B0000E2E0-uie2etokenuie2etokenuie2@webhook');
      await add.name.fill(destinationName);
      await add.add.click();
      await expect(page.getByText('Destination created successfully')).toBeVisible();
      const listed = await api.get(destinations);
      expect(listed.status).toBe(200);
      destinationId = listed.body.destinations.find((d: any) => d.name === destinationName)?.id;
      expect(destinationId, 'the new destination is listed').toBeTruthy();
    });

    await test.step('pick events from the list and create the subscription', async () => {
      const form = new NewSubscriptionPage(page);
      await form.goto();
      await form.name.fill(subscriptionName);
      await form.pickEvent('project.created');
      await form.pickEvent('project.deleted');
      await expect(form.chosen('project.created')).toBeVisible();
      await expect(form.chosen('project.deleted')).toBeVisible();
      await form.pickDestination(destinationName);
      await form.create.click();

      const list = new EventSubscriptionsPage(page);
      await expect(list.row(subscriptionName)).toBeVisible();
    });

    await test.step('read it back', async () => {
      const res = await api.get(subscriptions);
      expect(res.status).toBe(200);
      const sub = res.body.subscriptions.find((s: any) => s.name === subscriptionName);
      expect(sub, 'the new subscription is listed').toBeTruthy();
      subscriptionId = sub.id;
      expect(sub.eventTypes).toEqual(['project.created', 'project.deleted']);
      expect(sub.destination?.id ?? sub.destinationId).toBe(destinationId);
    });
  });
});
