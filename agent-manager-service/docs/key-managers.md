# Key managers and OAuth2 keys: operator guide

A key manager is an OAuth2 authorization server an organization registers. On the Credentials
page, members register OAuth2 clients on it (OAuth2 keys), import clients made at the server, and
get tokens with them. This guide covers what an operator sets up and the rules the feature relies
on.

## Settings

The `agentManagerService.config.keyManagers` Helm values:

| Value | Variable | Default | Effect |
|---|---|---|---|
| `allowPrivateEndpoints` | `KEY_MANAGER_ALLOW_PRIVATE_ENDPOINTS` | `false` | Allows key manager endpoints on private and loopback addresses, such as an identity server inside the cluster. https is still required. |
| `allowHttpEndpoints` | `KEY_MANAGER_ALLOW_HTTP_ENDPOINTS` | `false` | Allows plain http, which sends credentials in the clear. Local development only. |
| `maxOAuth2KeysPerOrg` | `OAUTH2_KEY_MAX_PER_ORG` | `100` | The most OAuth2 keys an organization may have. |

Keep `AUDIT_ENABLED` on (the default) in production: every key manager and key change, and every
token request, is refused when its audit record cannot be written. Keep `ENCRYPTION_KEY`, which
encrypts the provisioning credentials and registration access tokens, in a secret store, and back
it up apart from the database.

An installation upgraded from a version without key managers needs the step in the README,
"Key manager and OAuth2 key permissions on an existing installation".

## The provisioning credential

A key manager that registers clients holds a provisioning credential. Give it the least the type
allows:

| Type | Credential |
|---|---|
| WSO2 Identity Server, Asgardeo | A machine-to-machine application, client credentials grant, authorized for only `internal_dcr_create`, `internal_dcr_view`, `internal_dcr_update` and `internal_dcr_delete`. The server ties each client to the identity that registered it: keep the same application while keys exist. |
| Custom (RFC 7591) | An RFC 7591 initial access token, as an API key with the `Bearer` scheme, where the server issues one. |
| ThunderID | A client used for nothing else. ThunderID's application API reaches every application on the server. |
| Provision | None. The platform does not call the server. |

## Permissions

Admin and Platform Engineer manage key managers. Every predefined role but Developer also manages
the API keys of LLM providers. All four predefined roles register, edit and delete every OAuth2 key
in the organization, and get tokens with them: OAuth2 keys belong to the organization, like the
platform's other resources. To limit who may change or delete clients, assign a custom role
without `amp:oauth2-key:update` and `amp:oauth2-key:delete` in place of Developer.

## Operating rules

- **Production clients.** The Credentials page is for development. Keep a client that serves
  real users under a provision key manager: it is made and changed at the identity server, and the
  platform only records it.
- **Registered clients are managed here.** An edit replaces the settings the form shows. Settings
  made at the identity server that the form does not show are kept.
- **Consumer secrets.** A secret is shown once, when the client is registered. Rotate a secret at
  the identity server. An identity server that issues a new secret on a read or an update
  (RFC 7592 allows it) is not supported: the new secret is neither kept nor shown. WSO2 Identity
  Server, Asgardeo and ThunderID do not.

## Clients the platform cannot account for

- **Unconfirmed deletes.** A key is deleted only when the identity server confirms the delete. When
  it does not (a 401, a 202, no answer), the key is kept, and a key manager administrator can delete
  only the record (`keepClient=true`). The client may still exist: delete it at the identity server.
- **Orphaned clients.** When a key cannot be saved after its client was registered, the platform
  deletes the client again. A failed delete is logged ("Orphaned OAuth2 client") and recorded on the
  `oauth2-key:create` outcome record (`rollback: failed`). A registration whose answer never
  arrived leaves a client nothing names.

To find these clients, search the audit records for `oauth2-key:delete` with `deletion: detached`
or `unconfirmed`, and `oauth2-key:create` with `rollback: failed`. Periodically compare the
identity server's clients with the organization's OAuth2 keys, and delete the clients no key names.

- **Lost management access.** If the platform can no longer manage a client (its registration
  access token was refused and the provisioning credential may not manage it, for example after the
  credential was replaced on WSO2 Identity Server or Asgardeo), manage the client at the identity
  server, and remove the key with `keepClient=true`.
