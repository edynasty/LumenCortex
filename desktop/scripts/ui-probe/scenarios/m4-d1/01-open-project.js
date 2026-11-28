// @reload
// D4-1 (docs/desktop-2.0/module-4-debug/DESIGN.md §2) in the packaged app over the real Core and the local
// fake model: pause points saved on this machine ride into a run Desktop starts and stop it there; the
// pause bar says where and why; Continue and the steps are Hub commands (a step chosen from the "单步到"
// menu with a real mouse); a stale revision is said and re-read; a disabled point does not stop a run;
// "pause when the next turn starts" stops the next run once; a point added while the run is held reaches
// Core at once and stops it later; the saved points survive a restart.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
localStorage.setItem("lcx-locale", "zh-CN");
setTimeout(() => location.reload(), 50);
return { reloading: true };
