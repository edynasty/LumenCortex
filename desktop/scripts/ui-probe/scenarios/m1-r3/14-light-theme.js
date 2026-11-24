// @reload
// The theme is a stored preference read at start.
await probe.resize(1440, 900);
localStorage.setItem("lcx-theme", "light");
setTimeout(() => location.reload(), 50);
return { reloading: true };
