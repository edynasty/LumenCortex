// @reload
// C2 (module-3-ide/DESIGN.md §2.5): the WebContent RSS the editor adds once a file is open in the IDE.
// Each state is held 8 s and stamped with the wall clock, so an outside sampler (ps, every 250 ms, see
// ACCEPTANCE.md AC-I-47) can be read at steady points: IDE in front with no file open, then util.ts open
// and coloured, then a second file.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
localStorage.setItem("lcx-theme", "dark");
setTimeout(() => location.reload(), 50);
return { reloading: true };
