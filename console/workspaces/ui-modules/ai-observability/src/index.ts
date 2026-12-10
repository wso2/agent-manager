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
// modules and runs a module's pages while its server module is on
// (GET /api/v1/config lists the modules that are on).
//
// Import only each page package's `/plugin` entry: the package root pulls in
// its page components and would put them in the shell's main chunk.
import {
  PLUGIN_API_VERSION,
  type UIModuleManifest,
} from "@agent-management-platform/types";
import { tracesPlugin } from "@agent-management-platform/traces/plugin";
import { evalPlugin } from "@agent-management-platform/eval/plugin";

export const aiObservabilityModule: UIModuleManifest = {
  id: "ai-observability",
  name: "AI Observability",
  serverModule: "observability",
  description: "Traces of your agents, and monitors that score them.",
  apiVersion: PLUGIN_API_VERSION,
  installation: {
    steps: [
      {
        title: "Turn the observability module on",
        description:
          "In the release bundle's compose folder, add observability to COMPOSE_PROFILES in " +
          ".env (comma-separated, beside any other optional module) and restart. It starts the " +
          "collector, observability-query and a bundled ClickHouse, and turns the module on.",
        command: ["echo COMPOSE_PROFILES=observability >> .env", "docker compose up -d --wait"].join(
          "\n",
        ),
      },
      {
        title: "Use your own ClickHouse (optional)",
        description:
          "Set clickhouse.url in observability.yaml to your ClickHouse (an https:// URL), leave " +
          "the bundled one out, and apply the store's setup SQL once as your ClickHouse's admin. " +
          "Each login connects only from a private network: if your ClickHouse sees the stack " +
          "from a public address, change each CREATE USER's HOST list in observability-setup.sql " +
          "first (Your own ClickHouse in docs/platform/observability.md).",
        command: [
          "echo BUNDLED_CLICKHOUSE=0 >> .env",
          "docker compose run --rm observability-init",
          "docker compose run --rm --entrypoint cat observability-init /out/store/setup.sql > observability-setup.sql",
          "clickhouse-client --host clickhouse.example.com --secure --user <admin> --ask-password " +
            "--multiquery < observability-setup.sql",
          "docker compose down",
          "docker compose up -d --wait",
        ].join("\n"),
      },
    ],
  },
  plugins: [tracesPlugin, evalPlugin],
};
