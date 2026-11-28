import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  vaultBase: vi.fn(),
  execute: vi.fn(),
  openPath: vi.fn(),
}));

vi.mock("@tauri-apps/api/path", () => ({
  homeDir: async () => "/Users/test",
  dirname: async (path: string) => path.slice(0, path.lastIndexOf("/")),
}));
vi.mock("@anlg/plugin-settings", () => ({
  commands: { vaultBase: mocks.vaultBase },
}));
vi.mock("@anlg/plugin-opener2", () => ({
  commands: { openPath: mocks.openPath },
}));
vi.mock("~/db", () => ({
  liveQueryClient: { execute: mocks.execute },
}));

import { DataLocationRow } from "./data-location";

function renderRow() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>
      <DataLocationRow />
    </QueryClientProvider>,
  );
}

describe("DataLocationRow", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    mocks.vaultBase.mockResolvedValue({
      status: "ok",
      data: "/Users/test/Library/Application Support/anarlog",
    });
    mocks.execute.mockResolvedValue([
      { file: "/Users/test/Library/Application Support/anarlog/app.db" },
    ]);
    mocks.openPath.mockResolvedValue({ status: "ok", data: null });
  });
  afterEach(cleanup);

  it("shows the tildified data directory and opens it on click", async () => {
    renderRow();
    await screen.findByText("~/Library/Application Support/anarlog");
    expect(screen.queryByText("Notes database")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Open folder" }));
    await waitFor(() =>
      expect(mocks.openPath).toHaveBeenCalledWith(
        "/Users/test/Library/Application Support/anarlog",
        null,
      ),
    );
  });

  it("shows the active notes database directory separately on legacy bundle fallback", async () => {
    mocks.execute.mockResolvedValue([
      {
        file: "/Users/test/Library/Application Support/com.hyprnote.stable/app.db",
      },
    ]);
    renderRow();
    await screen.findByText("~/Library/Application Support/anarlog");
    await screen.findByText(
      "\u2026/Library/Application Support/com.hyprnote.stable",
    );

    const buttons = screen.getAllByRole("button", { name: "Open folder" });
    expect(buttons).toHaveLength(2);
    fireEvent.click(buttons[0]);
    fireEvent.click(buttons[1]);

    await waitFor(() => {
      expect(mocks.openPath).toHaveBeenCalledWith(
        "/Users/test/Library/Application Support/anarlog",
        null,
      );
      expect(mocks.openPath).toHaveBeenCalledWith(
        "/Users/test/Library/Application Support/com.hyprnote.stable",
        null,
      );
    });
  });

  it("reports a recoverable error when the data directory cannot load", async () => {
    mocks.vaultBase.mockResolvedValue({
      status: "error",
      error: "Settings unavailable",
    });
    renderRow();
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(
      screen
        .getByRole("button", { name: "Open folder" })
        .hasAttribute("disabled"),
    ).toBe(true);
  });
  it("reports database lookup and folder opening failures", async () => {
    mocks.execute.mockRejectedValue(new Error("database unavailable"));
    mocks.openPath.mockResolvedValue({ status: "error", error: "denied" });
    renderRow();
    expect(
      await screen.findByText("Could not load the notes database folder"),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Open folder" }));
    expect(await screen.findByText("Could not open the folder")).toBeTruthy();
  });
});
