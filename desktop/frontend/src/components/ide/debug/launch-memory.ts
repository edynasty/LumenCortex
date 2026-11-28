/*
 * The last launch of each checkout (module-4-debug DESIGN §3.4): its debugger, program and argument
 * line, kept on this Mac so F5 can start the same program again.
 */
export type LaunchForm = { adapter: string; program: string; args: string };

const KEY = "lcx-debug-launch";
const MAX_CHECKOUTS = 32;
/** The form's ceilings (DebugLaunch maxLength): what it accepts is what is remembered. */
export const MAX_PROGRAM = 4096;
export const MAX_ARGS = 16384;

type Stored = Record<string, LaunchForm & { usedAt: number }>;

function read(): Stored {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(KEY) ?? "{}");
    return value && typeof value === "object" && !Array.isArray(value) ? (value as Stored) : {};
  } catch {
    return {};
  }
}

const text = (value: unknown, max: number) => (typeof value === "string" && value.length <= max ? value : "");

export function lastLaunch(root: string): LaunchForm {
  const entry = read()[root];
  return { adapter: text(entry?.adapter, MAX_PROGRAM), program: text(entry?.program, MAX_PROGRAM), args: text(entry?.args, MAX_ARGS) };
}

export function rememberLaunch(root: string, form: LaunchForm): void {
  if (!root) return;
  const next = Object.entries({ ...read(), [root]: { ...form, usedAt: Date.now() } })
    .sort((a, b) => (Number(b[1]?.usedAt) || 0) - (Number(a[1]?.usedAt) || 0))
    .slice(0, MAX_CHECKOUTS);
  try {
    localStorage.setItem(KEY, JSON.stringify(Object.fromEntries(next)));
  } catch {
    // Not remembered; the form keeps what was typed.
  }
}
