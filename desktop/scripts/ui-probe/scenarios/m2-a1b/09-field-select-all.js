// The real ⌘A in the search field selected the field's text (the page let it pass, and the Edit menu's
// Select All ran in the field) and selected no session: the list takes ⌘A only while the focus is in
// the list or the batch bar (DESIGN §3.8).
const [activate, press, key] = __NATIVE__;
await probe.settle();
const field = probe.q(".sessions-search input");
const whole = field.selectionStart === 0 && field.selectionEnd === field.value.length && field.value.length > 0;
return {
  activate, press, key, whole, value: field.value, selection: [field.selectionStart, field.selectionEnd],
  bar: probe.exists(".sessions-batch"),
  pass: whole && !probe.exists(".sessions-batch") && document.activeElement === field,
};
