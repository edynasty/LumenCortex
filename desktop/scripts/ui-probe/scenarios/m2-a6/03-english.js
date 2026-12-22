// @reload
// The rest runs in English, the language whose Inspector labels are widest.
localStorage.setItem("lcx-locale", "en");
setTimeout(() => location.reload(), 50);
return { reloading: true };
