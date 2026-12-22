// @reload
// A2-8 (docs/desktop-2.0/module-2-agents/DESIGN.md §15) in the packaged app over the real Core and the
// local fake model, with Core's execution runtimes on: a session tab offers its Notebook view; a notebook
// created there runs a Python cell on a real kernel; unsaved cell text survives leaving the view and is
// not written; leaving the cell saves it with Core's compare-and-set version.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
localStorage.setItem("lcx-locale", "zh-CN");
setTimeout(() => location.reload(), 50);
return { reloading: true };
