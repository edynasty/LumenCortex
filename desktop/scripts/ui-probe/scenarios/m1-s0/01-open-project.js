// @reload
// Both fixture projects become recent projects; the app opens the first on start.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__, __PROJECT2__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };
