/** Values for the `{name}` slots of a copy template. */
export type FillValues = Readonly<Record<string, string | number | undefined>>;

const SLOT = /\{(\w+)\}/g;

/**
 * Fills every `{name}` slot of a copy template in one pass (I18N-FILL-001).
 *
 * Values are inserted verbatim through a replacer function, so `$&`, `$$`, `` $` ``, `$'` and `$1`
 * in a session title, path, search query or error message are never read as replacement patterns,
 * and an inserted value is never scanned again for slots: a title containing `{count}` stays as is.
 * A slot the template names but `values` does not own is left as written; an owned `undefined`
 * value fills the slot with nothing.
 */
export function fill(template: string, values: FillValues): string {
  return template.replace(SLOT, (slot, name: string) => {
    if (!Object.hasOwn(values, name)) return slot;
    const value = values[name];
    return value === undefined ? "" : String(value);
  });
}
