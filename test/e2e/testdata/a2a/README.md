# Static A2A agent card

`.well-known/agent-card.json` is a fixed A2A 1.0 agent card for e2e suites that
need a card source, such as an agent's `spec.a2a.cardUrl` and `spec.a2aProxy`.

Agent Manager fetches a user-supplied card URL server-side and accepts only
public addresses, so a card served next to the e2e stack is refused. Suites read
this file from GitHub instead:

```text
https://raw.githubusercontent.com/wso2/agent-manager/amp-2.x/test/e2e/testdata/a2a/.well-known/agent-card.json
```

The card is tied to that URL. The server takes the proxy upstream from the card
URL without `/.well-known/agent-card.json`, and every `supportedInterfaces[].url`
must sit under it, so moving the file or reading it from another branch or fork
means changing the interface URLs too. Nothing serves the interfaces: a suite
can register the card and create the proxy, but not send it messages.
