import type { CheckoutEndpoint } from "../components/ide/checkout-endpoint";

/** A checkout endpoint for tests: every call fails unless the test provides it. */
export function fakeEndpoint(key: string, calls: Partial<Omit<CheckoutEndpoint, "key" | "git">> & { git?: Partial<CheckoutEndpoint["git"]> } = {}): CheckoutEndpoint {
  const unused = () => Promise.reject(new Error("not provided by the test"));
  const { git, ...rest } = calls;
  return {
    key,
    git: { status: unused, diff: unused, stage: unused, unstage: unused, revert: unused, commit: unused, push: unused, ...git },
    listDir: unused,
    readFile: unused,
    searchText: unused,
    findFiles: unused,
    reveal: unused,
    startTerminal: unused,
    ...rest,
  };
}
