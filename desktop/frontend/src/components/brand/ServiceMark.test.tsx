import { render, screen, waitFor } from "@testing-library/react";
import { BrandMark } from "./A1Mark";
import { expect, it } from "vitest";
import { ModelMark, ProviderMark } from "./ServiceMark";

it("rebinds both gradient brushes on theme, palette and custom ink changes", async () => {
  const root = document.documentElement;
  const saved = ["data-theme", "data-palette", "style"].map(name => [name, root.getAttribute(name)] as const);
  root.dataset.theme = "dark";
  root.dataset.palette = "jade";
  const { container, unmount } = render(<BrandMark variant="glass" />);
  const brushes = () => Array.from(container.querySelectorAll("linearGradient"), el => el.id);
  try {
    for (const change of [() => root.dataset.theme = "light", () => root.dataset.palette = "custom",
      () => root.style.setProperty("--p-day", "#10796c")]) {
      const before = brushes();
      change();
      await waitFor(() => expect(brushes()).not.toEqual(before));
      expect(brushes()).toHaveLength(2);
      for (const id of brushes()) expect(container.querySelector(`path[fill="url(#${id})"]`)).not.toBeNull();
    }
  } finally {
    unmount();
    for (const [name, value] of saved) {
      if (value == null) root.removeAttribute(name);
      else root.setAttribute(name, value);
    }
  }
});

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
