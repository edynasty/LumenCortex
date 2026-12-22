// @reload
// D4-2 packaged acceptance (docs/desktop-2.0/module-4-debug/DESIGN.md §3.15, AC-D-04 – AC-D-10) over the
// real Core and the real lldb-dap of this Mac (xcrun --find lldb-dap), debugging the C program setup.mjs
// compiled into the fixture (build/app from src/main.c). English copy, so the steps read the same words
// as the Playwright suite. "Find this Mac's debuggers" is on before the project opens: Core builds a
// project's debugger configuration at open (DESIGN §3.1), from the value lib/bridge.ts hands it then.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
localStorage.setItem("lcx-locale", "en");
localStorage.setItem("lcx-debug-discover", "1");
setTimeout(() => location.reload(), 50);
return { reloading: true };
