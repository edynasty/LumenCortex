// @reload
// DT-07 Batch 1 in the packaged app over the real Core and the local fake model (CP-F01 + INN-06, CP-F11):
// a completed run's final answer, already on screen as the reply, is not printed a second time; the
// thread ends with the one-line delivery tail; code blocks carry line numbers and a Copy button in the
// window's language (zh-CN here). DOM-level steps only: nothing here needs the Accessibility permission.
await probe.resize(1440, 900);
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
localStorage.setItem("lcx-locale", "zh-CN");
setTimeout(() => location.reload(), 50);
return { reloading: true };
