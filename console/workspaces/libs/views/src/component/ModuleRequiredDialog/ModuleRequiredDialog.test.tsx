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

import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { globalConfig } from "@agent-management-platform/types";
import { ModuleRequiredDialog } from "./ModuleRequiredDialog";
import { ModuleRequiredPage } from "./ModuleRequiredPage";

const chip = (label: string) =>
  screen.getByText(label, { selector: ".MuiChip-label" }).closest(".MuiChip-root")!;

describe("ModuleRequiredDialog", () => {
  it("says a module is not enabled in the server configuration by default", () => {
    render(
      <MemoryRouter>
        <ModuleRequiredDialog itemLabel="Logs" module="Obs" adds={["Logs", "Traces"]} onClose={() => {}} />
      </MemoryRouter>,
    );
    expect(screen.getByRole("dialog", { name: "Logs requires the Obs module" })).toBeInTheDocument();
    expect(screen.getByText(/enable it in the server configuration/)).toBeInTheDocument();
    // The chosen item stands out among what the module brings.
    expect(chip("Logs")).toHaveClass("MuiChip-colorPrimary");
    expect(chip("Traces")).not.toHaveClass("MuiChip-colorPrimary");
  });

  it("says when a module is not installed", () => {
    render(
      <MemoryRouter>
        <ModuleRequiredDialog
          itemLabel="Logs"
          module="Obs"
          adds={[]}
          reason="not-installed"
          onClose={() => {}}
        />
      </MemoryRouter>,
    );
    expect(screen.getByText(/is not installed for this deployment/)).toBeInTheDocument();
  });

  it("does not ask for a module that is already on to be enabled", () => {
    const { docsUrl } = globalConfig;
    globalConfig.docsUrl = "https://docs.example.com";
    try {
      render(
        <MemoryRouter>
          <ModuleRequiredDialog
            itemLabel="Evaluators"
            module="Obs"
            adds={[]}
            reason="page-unavailable"
            onClose={() => {}}
          />
        </MemoryRouter>,
      );
      expect(screen.getByRole("dialog", { name: "Evaluators is not available" })).toBeInTheDocument();
      expect(
        screen.getByText(/The Obs module is enabled, but Evaluators is not available/),
      ).toBeInTheDocument();
      expect(screen.getByText(/your account may not have access/)).toBeInTheDocument();
      expect(screen.queryByRole("link", { name: /How to enable/ })).toBeNull();
    } finally {
      globalConfig.docsUrl = docsUrl;
    }
  });

  it("links to the docs page on enabling the module", () => {
    const { docsUrl } = globalConfig;
    globalConfig.docsUrl = "https://docs.example.com/";
    try {
      render(
        <MemoryRouter>
          <ModuleRequiredDialog
            itemLabel="Logs"
            module="Obs"
            adds={[]}
            docsPath="/obs/enable/"
            onClose={() => {}}
          />
        </MemoryRouter>,
      );
      expect(screen.getByRole("link", { name: "How to enable Obs" })).toHaveAttribute(
        "href",
        "https://docs.example.com/obs/enable/",
      );
    } finally {
      globalConfig.docsUrl = docsUrl;
    }
  });

  it("highlights the chip named by `highlight` when it differs from the item", () => {
    render(
      <MemoryRouter>
        <ModuleRequiredDialog
          itemLabel="Hosted agent"
          module="Runtime"
          adds={["Hosted agents", "Scaling"]}
          highlight="Hosted agents"
          onClose={() => {}}
        />
      </MemoryRouter>,
    );
    expect(chip("Hosted agents")).toHaveClass("MuiChip-colorPrimary");
  });
});

describe("ModuleRequiredPage", () => {
  it("says the same as the dialog for a module that is not installed", () => {
    render(
      <MemoryRouter>
        <ModuleRequiredPage
          title="Logs"
          module="Obs"
          reason="not-installed"
        />
      </MemoryRouter>,
    );
    expect(screen.getByText("Logs requires the Obs module")).toBeInTheDocument();
    expect(screen.getByText(/is not installed for this deployment/)).toBeInTheDocument();
  });

  it("says a module's own reason in place of the generic sentence, on the page and in the dialog", () => {
    render(
      <MemoryRouter>
        <ModuleRequiredPage title="Logs" module="Obs" reason="not-installed" text="Obs needs a log store." />
        <ModuleRequiredDialog
          itemLabel="Logs"
          module="Obs"
          adds={[]}
          reason="not-installed"
          text="Obs needs a log store."
          onClose={() => {}}
        />
      </MemoryRouter>,
    );
    expect(screen.getAllByText("Obs needs a log store.")).toHaveLength(2);
    expect(screen.queryByText(/is not installed for this deployment/)).not.toBeInTheDocument();
  });

  it("offers no docs link for a module that is not installed", () => {
    const { docsUrl } = globalConfig;
    globalConfig.docsUrl = "https://docs.example.com";
    try {
      render(
        <MemoryRouter>
          <ModuleRequiredPage title="Logs" module="Obs" reason="not-installed" />
          <ModuleRequiredDialog
            itemLabel="Logs"
            module="Obs"
            adds={[]}
            reason="not-installed"
            onClose={() => {}}
          />
        </MemoryRouter>,
      );
      expect(screen.queryByRole("link", { name: /How to enable/, hidden: true })).toBeNull();
      expect(screen.getByRole("button", { name: "Got it" })).toBeInTheDocument();
    } finally {
      globalConfig.docsUrl = docsUrl;
    }
  });
});
