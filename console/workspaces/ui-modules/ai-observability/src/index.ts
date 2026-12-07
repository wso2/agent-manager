/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

// AI Observability UI module. Lists the module's page plugins; the console registers
// modules, and the server turns a whole module or a single page on or
// off (GET /api/v1/ui-manifest).
//
// Import only each page package's `/plugin` entry: the package root pulls in
// its page components and would put them in the shell's main chunk.
import {
  PLUGIN_API_VERSION,
  type UIModuleManifest,
} from "@agent-management-platform/types";
import { tracesPlugin } from "@agent-management-platform/traces/plugin";

export const aiObservabilityModule: UIModuleManifest = {
  id: "ai-observability",
  name: "AI Observability",
  description: "Traces of your agents.",
  apiVersion: PLUGIN_API_VERSION,
  installation: {
    steps: [
      {
        title: "Declare the observability stack",
        description:
          "In the release bundle's standalone folder, point it at your ClickHouse " +
          "(an https:// URL) and add the observability services.",
        command: [
          "cat >> .env <<'EOF'",
          "MODULE_OBSERVABILITY_CLICKHOUSE_URL=https://clickhouse.example.com:8443",
          "COMPOSE_FILE=docker-compose.yml:docker-compose.observability.yml",
          "COMPOSE_PROFILES=observability",
          "EOF",
        ].join("\n"),
      },
      {
        title: "Install the observability module",
        command: [
          "docker compose up -d --wait amp-api",
          "docker compose exec amp-api amp module install observability",
        ].join("\n"),
      },
      {
        title: "Apply the store's setup SQL",
        description:
          "Once, as your ClickHouse's admin. It creates the logins and grants. Each login " +
          "connects only from a private network: if your ClickHouse sees the stack from a public " +
          "address, change each CREATE USER's HOST list in observability-setup.sql first " +
          "(Real installs in docs/amp-lite/observability.md).",
        command: [
          "docker compose run --rm observability-init",
          "docker compose run --rm --entrypoint cat observability-init /out/store/setup.sql > observability-setup.sql",
          "clickhouse-client --host clickhouse.example.com --secure --user <admin> --ask-password " +
            "--multiquery < observability-setup.sql",
        ].join("\n"),
      },
      {
        title: "Start the stack",
        description:
          "Starts the collector, observability-query and the key refresher (amp-observability).",
        command: "docker compose up -d --wait",
      },
    ],
  },
  plugins: [tracesPlugin],
};
