// @screenshot too-large
// @timeout 20000
// The real ⌘P opened LC's Go to File (not anything of the editor's); the 5 MB file opened from it shows
// Core's reason instead of text. The Host's PAYLOAD_TOO_LARGE carries no size and the adapter lists nothing
// after the Host answered (DT04-CR-07), so the note gives no size. Then a real ⌘P again.
await probe.wait(() => document.activeElement?.getAttribute("role") === "combobox", { timeout: 5000, label: "Go to File" });
const title = document.activeElement.getAttribute("aria-label");
probe.type(document.activeElement, "big.txt");
await probe.wait(() => probe.qa('[role="option"]').some((el) => el.textContent.includes("big.txt")), { timeout: 5000, label: "big.txt found" });
probe.key("Enter", document.activeElement);
await probe.wait(() => probe.text(".ide-group .ide-blocked h3") === "文件太大，不在编辑器中显示", { timeout: 10000, label: "too-large note" });
const note = probe.text(".ide-group .ide-blocked");
return {
  palette: title, nativeResults: __NATIVE__, note,
  native: [{ action: "key", key: "p", modifiers: ["cmd"] }],
  pass: note.includes("超过 4 MiB") && !note.includes("大小"),
};
