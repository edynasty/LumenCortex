// @reload
// The app opens the most recent project on start: set it, then reload so the app starts over with it.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };
