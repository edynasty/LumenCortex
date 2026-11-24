// @reload
// The welcome screen is left for the fixture project: it becomes the most recent project and the app reopens it.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };
