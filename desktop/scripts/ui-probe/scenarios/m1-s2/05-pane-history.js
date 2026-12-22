// @screenshot models-then-back
// @timeout 20000
// Switching panes inside the tab pushes history; Back returns to General.
const region = () => probe.q('[role="region"][aria-label="设置"], [role="region"][aria-label="Settings"]');
const selectedNav = () => probe.qa(".settings-page .settings-nav-item.is-selected").map((el) => el.textContent.trim())[0] || null;
probe.click(probe.qa(".settings-page .settings-nav-item").find((el) => /^(模型|Models)/.test(el.textContent.trim())));
await probe.wait(() => /^(模型|Models)/.test(selectedNav() || ""), { label: "models pane" });
const back = () => probe.q('button[aria-label="后退"], button[aria-label="Back"]');
const backEnabled = back().getAttribute("aria-disabled") !== "true";
probe.click(back());
await probe.wait(() => /^(通用|General)/.test(selectedNav() || ""), { label: "general pane after Back" });
await probe.settle();
return { afterBack: selectedNav(), backEnabled, region: Boolean(region()), pass: backEnabled && /^(通用|General)/.test(selectedNav() || "") };
