import { execFileSync } from 'node:child_process';

// Where the stack serves the API and the console. ACP_BASE_URL wins; else
// ACP_API_PORT, the same setting deployments/compose/.env uses.
export const baseURL =
  process.env.ACP_BASE_URL ?? `http://localhost:${process.env.ACP_API_PORT ?? '9000'}`;

export const orgName = process.env.ACP_ORG ?? 'default';

// How the stack signs people in: file (the Compose stack's default), idp
// (ThunderID) or oidc (the mock OpenID Connect provider, also idp sign-in). Users,
// groups and roles live in the identity provider, so their journeys need idp.
export const authMode = process.env.ACP_AUTH_MODE ?? 'file';
export const adminUser = process.env.ACP_ADMIN_USER ?? 'admin';

// The admin password: ACP_ADMIN_PASSWORD if set, else the one acp-init
// generated, read from the running acp-api container the way
// deployments/compose/scripts/smoke.sh does.
export function resolveAdminPassword(): string {
  if (process.env.ACP_ADMIN_PASSWORD) return process.env.ACP_ADMIN_PASSWORD;
  const projects = [process.env.COMPOSE_PROJECT_NAME, 'acp'].filter(Boolean) as string[];
  for (const project of projects) {
    try {
      const id = execFileSync('docker', [
        'ps', '-q',
        '--filter', `label=com.docker.compose.project=${project}`,
        '--filter', 'label=com.docker.compose.service=acp-api',
      ], { encoding: 'utf8' }).split('\n')[0].trim();
      if (!id) continue;
      const pw = execFileSync('docker', [
        'exec', id, 'cat', '/var/lib/agent-manager/secrets/admin-password',
      ], { encoding: 'utf8' }).trim();
      if (pw) return pw;
    } catch {
      // try the next project
    }
  }
  throw new Error('ACP_ADMIN_PASSWORD is not set and the generated one could not be read from acp-api');
}

export function adminPassword(): string {
  const pw = process.env.ACP_ADMIN_PASSWORD;
  if (!pw) throw new Error('ACP_ADMIN_PASSWORD is not set; global setup resolves it');
  return pw;
}

// ThunderID as the browser and the suite reach it, and the API's machine
// client, for idp mode. The defaults are the CI settings
// (.github/scripts/compose-ci-settings.sh) and the Go e2e suite's.
export const thunderURL = process.env.ACP_THUNDER_URL ?? 'http://thunder.acp.localhost:8080';
export const idpClientId = process.env.ACP_IDP_CLIENT_ID ?? 'acp-api-client';
export const idpClientSecret = process.env.ACP_IDP_CLIENT_SECRET ?? 'acp-api-client-secret';

// The mock OpenID Connect provider's issuer, for oidc mode
// (.github/compose/oidc.yml, OIDC_PORT 8090).
export const oidcURL = process.env.ACP_OIDC_URL ?? 'http://oidc.acp.localhost:8090/acp';

// Names every resource the suite creates, so leftovers are easy to find.
export const PREFIX = 'uie2e';
export function uniqueName(kind: string): string {
  const rand = Math.random().toString(36).slice(2, 7);
  return `${PREFIX}-${kind}-${Date.now().toString(36).slice(-4)}${rand}`;
}
