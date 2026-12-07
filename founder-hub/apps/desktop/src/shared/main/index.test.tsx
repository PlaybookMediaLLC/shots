import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { StandardContentWrapper } from "./index";

describe("StandardContentWrapper", () => {
  afterEach(() => {
    cleanup();
  });

  it("renders the main area and floating button inside the bordered workspace surface", () => {
    const { container } = render(
      <StandardContentWrapper
        floatingButton={<button type="button">Record</button>}
      >
        <div data-testid="main-area" />
      </StandardContentWrapper>,
    );

    const surface = container.querySelector("[data-workspace-surface]");
    expect(surface?.className).toContain("rounded-2xl");
    expect(surface?.className).toContain("border");
    expect(screen.getByTestId("main-area")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Record" })).toBeTruthy();
  });

  it("omits border and radius when noBorder is set", () => {
    const { container } = render(
      <StandardContentWrapper noBorder>
        <div data-testid="main-area" />
      </StandardContentWrapper>,
    );

    const surface = container.querySelector("[data-workspace-surface]");
    expect(surface?.className).not.toContain("rounded-2xl");
  });
});
