/*
 * Settings renders into one element per window (WorkspaceLayers portals there). The workspace that
 * shows Settings adopts that element: the Agents settings tab's host in the main pane
 * (#workbench-settings-host, AppShell), or the IDE's settings editor while the IDE is in front and that
 * editor is active (DESIGN_DECISIONS.md RC-KEEP-02: one resource, shown once, in the current workspace's
 * host). Moving the element moves the same view with its unsaved edits; nothing remounts.
 */
const AGENTS_HOST_ID = "workbench-settings-host";

let mount: HTMLDivElement | null = null;
let ideSlot: HTMLElement | null = null;
let ideWanted = false;

/** The element Settings renders into. */
export function settingsMount(): HTMLDivElement {
  if (!mount) {
    mount = document.createElement("div");
    mount.className = "settings-mount";
  }
  return mount;
}

function place() {
  const target = ideWanted && ideSlot ? ideSlot : document.getElementById(AGENTS_HOST_ID);
  const node = settingsMount();
  if (target && node.parentElement !== target) target.appendChild(node);
}

/** The IDE settings editor's slot while it is on screen; null when it goes. */
export function setIdeSettingsSlot(slot: HTMLElement | null): void {
  if (ideSlot === slot) return;
  ideSlot = slot;
  place();
}

/** Whether the IDE should host Settings now: the IDE is in front and its settings editor is active. */
export function setIdeSettingsWanted(wanted: boolean): void {
  ideWanted = wanted;
  place();
}
