// @reload
// The light theme, through a reload: the open editors are restored from the project's saved layout.
localStorage.setItem("lcx-theme", "light");
setTimeout(() => location.reload(), 50);
return { reloading: true };
