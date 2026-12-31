import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { ModelMark, ProviderMark } from "./ServiceMark";

it("uses the model's own mark before the executor and uses a known executor for opaque peer IDs", () => {
  render(<>
    <button><ModelMark modelRef="gateway/claude-sonnet" harness="omp" size={16} />Sonnet</button>
    <button><ModelMark modelRef="demo/opaque" harness="omp" size={16} />Alias</button>
    <button><ProviderMark provider="junie-cli" size={16} />Junie</button>
  </>);
  for (const [name, brand] of [["Sonnet", "claude"], ["Alias", "omp"], ["Junie", "junie"]]) {
    expect(screen.getByRole("button", { name }).querySelector("svg")).toHaveAttribute("data-brand", brand);
  }
});

it("keeps the native source decorative without branding lookalikes or overriding a routed model", () => {
  render(<>
    <button><ProviderMark provider="lcx" size={17} fallback="?" />Native</button>
    <button aria-label="Gateway"><ProviderMark provider="LCX Relay" size={17} fallback="G" /></button>
    <button><ModelMark modelRef="lcx/combo/deepseek-v4.1-flash" size={14} />Flash</button>
  </>);
  const native = screen.getByRole("button", { name: "Native" });
  expect(native.querySelector('[data-brand="lcx"]')).toHaveAttribute("aria-hidden", "true");
  expect(screen.getByRole("button", { name: "Gateway" })).toHaveTextContent("G");
  expect(screen.getByRole("button", { name: "Flash" }).querySelector('[data-brand="deepseek"]')).toBeInTheDocument();
});
