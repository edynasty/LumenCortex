// @timeout 30000
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
return { native: [{ action: "key", key: "2", modifiers: ["ctrl", "cmd"] }], pass: true };
