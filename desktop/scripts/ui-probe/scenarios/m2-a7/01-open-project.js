// @reload
// A2-7 (docs/desktop-2.0/module-2-agents/DESIGN.md §14) in the packaged app over the real Core and the local
// fake model: a session tab's Timeline view lists a real run, by run, with its model requests and one
// paired tool call; the selected row's detail reads Core's event details (the tool's arguments and
// result); and the agent's Pause and Resume, pressed in the view, change Core's Hub state.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
localStorage.setItem("lcx-locale", "zh-CN");
setTimeout(() => location.reload(), 50);
return { reloading: true };
