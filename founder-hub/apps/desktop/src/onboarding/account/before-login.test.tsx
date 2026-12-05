import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  signIn: vi.fn(() => Promise.resolve()),
  toastError: vi.fn(),
}));

vi.mock("@anlg/ui/components/ui/toast", () => ({
  toast: { error: mocks.toastError },
}));

vi.mock("~/auth", () => ({
  useAuth: () => ({ signIn: mocks.signIn }),
}));

import { BeforeLogin } from "./before-login";

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

it("offers one account action, guards rapid double-clicks, and re-enables after settlement", async () => {
  let resolveSignIn!: () => void;
  mocks.signIn.mockImplementationOnce(
    () =>
      new Promise<void>((resolve) => {
        resolveSignIn = resolve;
      }),
  );

  render(<BeforeLogin />);

  const button = screen.getByRole("button", {
    name: "Get started",
  }) as HTMLButtonElement;
  fireEvent.click(button);
  fireEvent.click(button);

  expect(mocks.signIn).toHaveBeenCalledTimes(1);
  expect(button.disabled).toBe(true);

  await act(async () => {
    resolveSignIn();
  });

  await waitFor(() => {
    expect(button.disabled).toBe(false);
  });
  expect(mocks.toastError).not.toHaveBeenCalled();
});

it("shows an error toast and re-enables retry when browser sign-in fails to open", async () => {
  mocks.signIn.mockRejectedValueOnce(new Error("opener failed"));

  render(<BeforeLogin />);

  const button = screen.getByRole("button", {
    name: "Get started",
  }) as HTMLButtonElement;
  fireEvent.click(button);

  await waitFor(() => {
    expect(mocks.toastError).toHaveBeenCalledWith(
      "Couldn't open sign-in. Try again.",
    );
    expect(button.disabled).toBe(false);
  });

  mocks.signIn.mockResolvedValueOnce(undefined);
  fireEvent.click(button);

  await waitFor(() => {
    expect(button.disabled).toBe(false);
  });
  expect(mocks.signIn).toHaveBeenCalledTimes(2);
});
