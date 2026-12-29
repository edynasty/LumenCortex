/*
 * How the text of a live answer is given out. It arrives in bursts; it is shown evenly, no more than
 * LAG_MS behind, and whole words at a time. Pure: the clock is passed in.
 */

/** The longest a piece of text waits before it is shown. */
export const LAG_MS = 360;

export type Pace = {
  /** How far the text is shown, in UTF-16 units; between frames it holds a fraction of one. */
  at: number;
  /** When each piece that is not fully shown must be. */
  due: readonly { end: number; by: number }[];
  time: number;
};

export function startPace(shown: number, now: number): Pace {
  return { at: shown, due: [], time: now };
}

/** The text has grown to `length`. */
export function arrive(pace: Pace, length: number, now: number): Pace {
  const last = pace.due.at(-1)?.end ?? pace.at;
  if (length <= last) return pace;
  // After a pause the clock starts here, not where it stood when the text ran out.
  const time = pace.due.length ? pace.time : now;
  return { ...pace, time, due: [...pace.due, { end: length, by: now + LAG_MS }] };
}

/** Moves on to `now`: at the lowest even rate that shows every piece in time. */
export function advance(pace: Pace, now: number): Pace {
  if (!pace.due.length) return pace;
  const elapsed = Math.max(0, now - pace.time);
  let rate = 0;
  for (const { end, by } of pace.due) rate = Math.max(rate, (end - pace.at) / Math.max(1, by - pace.time));
  const at = Math.min(pace.due[pace.due.length - 1].end, pace.at + rate * elapsed);
  return { at, time: now, due: pace.due.filter((piece) => piece.end > at) };
}

// Scripts written without spaces: any place between two characters is a place to stop.
const UNSPACED = /[\u2e80-\u303f\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af\uf900-\ufaff\uff00-\uffef]/;
/** A run without a break that is longer than this (a URL, a hash) is given out in pieces. */
const LONGEST_WORD = 32;

function splitsCharacter(text: string, index: number): boolean {
  const code = text.charCodeAt(index);
  const before = text.charCodeAt(index - 1);
  // The low half of a pair, a joiner on either side, a variation selector or a combining mark.
  return (code >= 0xdc00 && code <= 0xdfff) || code === 0x200d || before === 0x200d
    || (code >= 0xfe00 && code <= 0xfe0f) || (code >= 0x300 && code <= 0x36f);
}

/** Where to cut `text` to show about `at` of it: after a whole word, never inside a character. */
export function cutAt(text: string, at: number): number {
  const target = Math.floor(at);
  if (target >= text.length) return text.length;
  if (target <= 0) return 0;
  const floor = Math.max(0, target - LONGEST_WORD);
  for (let index = target; index > floor; index -= 1) {
    if (splitsCharacter(text, index)) continue;
    const before = text[index - 1];
    if (/\s/.test(before) || UNSPACED.test(before) || UNSPACED.test(text[index])) return index;
  }
  if (floor === 0) return 0;
  let index = target;
  while (index > floor && splitsCharacter(text, index)) index -= 1;
  return index;
}

/** The pieces that fade in one by one: words with the space after them, and single unspaced characters. */
export function words(text: string): string[] {
  return text.match(/[\u2e80-\u303f\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af\uf900-\ufaff\uff00-\uffef]\s*|[^\s\u2e80-\u303f\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af\uf900-\ufaff\uff00-\uffef]+\s*|\s+/g) ?? [];
}
