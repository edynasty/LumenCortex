import type { PickerOption } from "./ComposerPickers";

/** Search by name, route, executor and the metadata line (upstream model id). */
export function filterPickerOptions(options: PickerOption[], query: string, nativeLabel = ""): PickerOption[] {
  const q = query.trim().toLowerCase();
  if (!q) return options;
  return options.filter((option) =>
    `${option.label} ${option.value} ${option.group ?? ""} ${option.description ?? ""} ${option.source?.harness ?? nativeLabel}`.toLowerCase().includes(q),
  );
}

/** Only consecutive rows from the same source may share a heading. */
export function groupPickerOptions(options: PickerOption[]) {
  const groups: { group?: string; options: PickerOption[] }[] = [];
  for (const option of options) {
    const last = groups.at(-1);
    if (last && last.group === option.group && last.options[0].source?.harness === option.source?.harness) last.options.push(option);
    else groups.push({ group: option.group, options: [option] });
  }
  return groups;
}

type PickerGroup = { key: string; label?: string; options: PickerOption[] };

export function pickerGroups(filtered: PickerOption[], recentRefs: string[], recentLabel: string): PickerGroup[] {
  const recent = recentRefs
    .map((ref) => filtered.find((option) => !option.source && option.value === ref))
    .filter((option): option is PickerOption => Boolean(option));
  const groups: PickerGroup[] = recent.length ? [{ key: "recent", label: recentLabel, options: recent }] : [];
  // Catalog order can split a provider into multiple runs; the ordinal precedes the untrusted label.
  const runs = new Map<string, number>();
  for (const { group, options } of groupPickerOptions(filtered)) {
    const label = group ?? "";
    const repeat = runs.get(label) ?? 0;
    runs.set(label, repeat + 1);
    groups.push({ key: `group:${repeat}:${label}`, label: group, options });
  }
  return groups;
}

/** The same model in Recent, in the catalog, or on a peer has distinct keyboard positions. */
export function pickerEntries(groups: PickerGroup[], listId: string) {
  const entries: { id: string; option: PickerOption; key: string }[] = [];
  const groupStarts = groups.map((group, groupIndex) => {
    const start = entries.length;
    group.options.forEach((option, optionIndex) => entries.push({
      id: `${listId}-${groupIndex}-${optionIndex}`, option,
      key: JSON.stringify([group.key === "recent", option.source?.harness, option.source?.selector, option.value]),
    }));
    return start;
  });
  return { entries, groupStarts };
}
