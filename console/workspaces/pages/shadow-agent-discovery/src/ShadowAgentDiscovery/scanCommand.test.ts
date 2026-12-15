/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { describe, expect, it } from "vitest";
import { buildScanCommand, localHostToMap, MASKED_TOKEN, shellQuote } from "./scanCommand";

const github = {
  provider: "github" as const,
  endpoints: [{ key: "api", label: "GitHub API URL", default: "https://api.github.com", placeholders: [] }],
};
const off = { aiReview: false, directUpload: false };
const direct = { ...off, directUpload: true };
// The connection's options: the lines after --scan-id, one option per line.
const lastLine = (cmd: string) => {
  const lines = cmd.split("\n").map((l) => l.trim().replace(/ \\$/, ""));
  return lines.slice(lines.findIndex((l) => l.startsWith("--scan-id")) + 1).join(" ");
};

describe("buildScanCommand", () => {
  it("has no Agent Manager address or token without direct upload", () => {
    expect(buildScanCommand(github, { settings: {}, endpoints: {} }, off)).toBe(
      [
        "docker run --rm -it \\",
        `  --user "$(id -u):$(id -g)" \\`,
        `  -v "$PWD:/out" \\`,
        "  <scanner-image> scan \\",
        "  --scan-id <scan-id> \\",
        "  --github-org <organization> \\",
        "  --repos=<repositories>",
      ].join("\n"),
    );
    const issued = buildScanCommand(
      github,
      { settings: { organization: "acme", allRepositories: true }, endpoints: {} },
      off,
      { ampUrl: "https://amp.example.com", scanId: "s9", image: "ghcr.io/wso2/scanner:1.0" },
    );
    expect(issued).not.toMatch(/AMP_URL|AMP_SCAN_TOKEN|scan-token/);
    expect(issued).toContain("ghcr.io/wso2/scanner:1.0 scan \\");
    expect(issued).toContain("--scan-id s9 \\");
  });

  it("keeps the preview and the issued command alike, line for line", () => {
    const input = { settings: { organization: "acme", allRepositories: true }, endpoints: {} };
    const parts = { ampUrl: "https://amp", token: "t", scanId: "s9", image: "img" };
    for (const o of [off, direct]) {
      // Each line's option, or "value" for the image line.
      const flags = (c: string) =>
        c.split("\n").map((l) => (l.trim().startsWith("-") ? l.trim().split(/[ =]/)[0] : "value"));
      expect(flags(buildScanCommand(github, input, o, parts))).toEqual(
        flags(buildScanCommand(github, input, o)),
      );
    }
  });

  describe("a local Agent Manager address", () => {
    const input = { settings: { organization: "acme", allRepositories: true }, endpoints: {} };
    const local = {
      ampUrl: "http://api.amp.localhost:8080",
      token: "t",
      scanId: "s9",
      image: "img",
    };

    it("is mapped to the Docker host, so the upload reaches it", () => {
      const cmd = buildScanCommand(github, input, direct, local);
      expect(cmd).toContain("--add-host=api.amp.localhost:host-gateway \\");
      expect(cmd.indexOf("--add-host")).toBeLessThan(cmd.indexOf("-e AMP_URL"));
      expect(cmd).toContain("-e AMP_URL=http://api.amp.localhost:8080 \\");
    });

    it("is not mapped without direct upload, which has no address", () => {
      expect(buildScanCommand(github, input, off, local)).not.toContain("--add-host");
    });

    it("is not mapped before the scan is issued", () => {
      expect(buildScanCommand(github, input, direct)).not.toContain("--add-host");
    });

    it("leaves every other address alone", () => {
      for (const ampUrl of [
        "https://amp.example.com",
        "http://localhost:9000",
        "http://127.0.0.1:8080",
        "http://host.docker.internal:9000",
        "https://localhost.example.com",
        "not a url",
      ]) {
        expect(localHostToMap(ampUrl)).toBe("");
        expect(buildScanCommand(github, input, direct, { ...local, ampUrl })).not.toContain(
          "--add-host",
        );
      }
    });

    it("maps any .localhost name, in lowercase", () => {
      expect(localHostToMap("https://AMP.Example.LOCALHOST")).toBe("amp.example.localhost");
    });
  });

  it("uses placeholders until a scan is issued", () => {
    expect(buildScanCommand(github, { settings: {}, endpoints: {} }, direct)).toBe(
      [
        "docker run --rm -it \\",
        `  --user "$(id -u):$(id -g)" \\`,
        `  -v "$PWD:/out" \\`,
        "  -e AMP_URL=<amp-url> \\",
        "  -e AMP_SCAN_TOKEN=<scan-token> \\",
        "  <scanner-image> scan \\",
        "  --scan-id <scan-id> \\",
        "  --github-org <organization> \\",
        "  --repos=<repositories>",
      ].join("\n"),
    );
  });

  it("scans every repository or the listed ones, even one named all", () => {
    const all = { organization: "acme", allRepositories: true, repositories: ["x"] };
    expect(lastLine(buildScanCommand(github, { settings: all, endpoints: {} }, off))).toBe(
      "--github-org acme --all-repos",
    );
    const listed = { organization: "acme", allRepositories: false, repositories: ["a", "b"] };
    expect(lastLine(buildScanCommand(github, { settings: listed, endpoints: {} }, off))).toBe(
      "--github-org acme --repos=a,b",
    );
    const named = { organization: "acme", repositories: ["all"] };
    expect(lastLine(buildScanCommand(github, { settings: named, endpoints: {} }, off))).toBe(
      "--github-org acme --repos=all",
    );
  });

  it("joins the list to its flag, so a name starting with - is not read as an option", () => {
    const dash = { organization: "acme", repositories: ["-foo", "bar"] };
    expect(lastLine(buildScanCommand(github, { settings: dash, endpoints: {} }, off))).toBe(
      "--github-org acme --repos=-foo,bar",
    );
    const spaced = { organization: "acme", repositories: ["my repo"] };
    expect(lastLine(buildScanCommand(github, { settings: spaced, endpoints: {} }, off))).toBe(
      "--github-org acme --repos='my repo'",
    );
  });

  it("adds the private, CI and AI flags", () => {
    const settings = {
      organization: "acme",
      allRepositories: true,
      privateRepositories: true,
      readCiFiles: true,
    };
    const input = { settings, endpoints: {} };
    const ai = { ...off, aiReview: true };
    expect(lastLine(buildScanCommand(github, input, ai))).toBe(
      "--github-org acme --all-repos --include-private --read-ci --ai-review",
    );
  });

  it("never passes a GitHub API URL: github.com only", () => {
    const settings = { organization: "acme", allRepositories: true };
    expect(
      lastLine(buildScanCommand(github, { settings, endpoints: { api: "https://api.github.com/" } }, off)),
    ).toBe("--github-org acme --all-repos");
    // A source saved with a self-hosted server before they were removed.
    const cmd = buildScanCommand(
      github,
      { settings, endpoints: { api: "https://ghe.acme.com/api/v3" } },
      off,
    );
    expect(lastLine(cmd)).toBe("--github-org acme --all-repos");
    expect(cmd).not.toContain("--github-api-url");
  });

  it("has no Azure DevOps options", () => {
    const cmd = buildScanCommand(github, { settings: { organization: "acme" }, endpoints: {} }, off);
    expect(cmd).not.toMatch(/azure|--projects|--all-projects/i);
  });

  it("quotes values a shell would split or expand", () => {
    expect(shellQuote("my-org")).toBe("my-org");
    expect(shellQuote("My Project")).toBe("'My Project'");
    expect(shellQuote("it's")).toBe(`'it'\\''s'`);
    expect(shellQuote("$(rm -rf /)")).toBe("'$(rm -rf /)'");
    const settings = { organization: "Acme Ltd", repositories: ["my repo", "web"] };
    expect(lastLine(buildScanCommand(github, { settings, endpoints: {} }, off))).toBe(
      "--github-org 'Acme Ltd' --repos='my repo,web'",
    );
  });

  describe("the scan token", () => {
    const input = { settings: { organization: "acme", allRepositories: true }, endpoints: {} };
    // The service's response, token included, as the panel passes it.
    const issued = {
      ampUrl: "https://amp.example.com",
      token: "tok.en-1",
      scanId: "s9",
      image: "ghcr.io/wso2/scanner:1.0",
    };

    it("is shown as a fixed number of dots", () => {
      const shown = buildScanCommand(github, input, direct, issued);
      expect(MASKED_TOKEN).toBe("••••••••");
      expect(shown).toContain(`-e AMP_SCAN_TOKEN=${MASKED_TOKEN} \\`);
      expect(shown).not.toContain("tok.en-1");
      const long = buildScanCommand(github, input, direct, { ...issued, token: "x".repeat(900) });
      expect(long).toContain(`-e AMP_SCAN_TOKEN=${MASKED_TOKEN} \\`);
      expect(shown).toContain("-e AMP_URL=https://amp.example.com \\");
      expect(shown).toContain("ghcr.io/wso2/scanner:1.0 scan \\");
      expect(shown).toContain("--scan-id s9 \\");
      expect(shown).not.toMatch(/<[a-z-]+>/);
    });

    it("is in the copied command, which differs from the shown one only there", () => {
      const shown = buildScanCommand(github, input, direct, issued);
      const copied = buildScanCommand(github, input, direct, issued, true);
      expect(copied).toContain("-e AMP_SCAN_TOKEN=tok.en-1 \\");
      expect(copied).not.toContain(MASKED_TOKEN);
      expect(copied.replace("tok.en-1", MASKED_TOKEN)).toBe(shown);
    });

    it("is shell-quoted in the copied command", () => {
      const odd = { ...issued, token: "a b'$(c)" };
      expect(buildScanCommand(github, input, direct, odd, true)).toContain(
        `-e AMP_SCAN_TOKEN='a b'\\''$(c)' \\`,
      );
    });

    it("falls back to a bare variable when the issued scan has none", () => {
      const noToken = { ...issued, token: undefined };
      for (const reveal of [false, true]) {
        const cmd = buildScanCommand(github, input, direct, noToken, reveal);
        expect(cmd).toContain("-e AMP_SCAN_TOKEN \\");
        expect(cmd).not.toMatch(/AMP_SCAN_TOKEN=/);
      }
    });

    it("is never in a command without direct upload", () => {
      for (const reveal of [false, true]) {
        const cmd = buildScanCommand(github, input, off, issued, reveal);
        expect(cmd).not.toMatch(/AMP_URL|AMP_SCAN_TOKEN|tok\.en-1/);
        expect(cmd).not.toContain(MASKED_TOKEN);
      }
    });
  });
});
