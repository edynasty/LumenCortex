import {
  forwardRef,
  useCallback,
  useEffect,
  useId,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
} from "react";
import { ModelMark, ProviderMark } from "../brand/ServiceMark";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import "./composer.css";

/** One pickable value; `group` draws a provider label above its rows. */
export type PickerOption = {
  value: string;
  label: string;
  modelID?: string;
  description?: string;
  group?: string;
  /** Raw peer identity, never encoded in a model ref or persisted as an LCX recent. */
  source?: { harness: string; selector: string };
  badge?: string;
  badgeTone?: "default" | "warning";
  icon?: IconName;
  // A visible but unselectable row (missing provider key, no tool calling); `disabledReason` says why.
  disabled?: boolean;
  disabledReason?: string;
};

/** The search matches the name, the provider/model ref and the metadata line (upstream model id). */
export function filterPickerOptions(options: PickerOption[], query: string): PickerOption[] {
  const q = query.trim().toLowerCase();
  if (!q) return options;
  return options.filter((option) =>
    `${option.label} ${option.value} ${option.group ?? ""} ${option.description ?? ""} ${option.source?.harness ?? ""}`.toLowerCase().includes(q),
  );
}

/** Consecutive options sharing a `group` fold under one header, preserving the catalog's order. */
export function groupPickerOptions(options: PickerOption[]): { group?: string; options: PickerOption[] }[] {
  const byGroup: { group?: string; options: PickerOption[] }[] = [];
  for (const option of options) {
    const last = byGroup[byGroup.length - 1];
    if (last && last.group === option.group) last.options.push(option);
    else byGroup.push({ group: option.group, options: [option] });
  }
  return byGroup;
}

// The picker's flat, navigable rows: a Recent group first (bounded, most recent first, only options
// the filter still shows), then the provider groups.
export type PickerGroup = { key: string; label?: string; options: PickerOption[] };

export function pickerGroups(
  filtered: PickerOption[],
  recentRefs: string[],
  recentLabel: string,
): PickerGroup[] {
  const recent = recentRefs
    .map((ref) => filtered.find((option) => !option.source && option.value === ref))
    .filter((option): option is PickerOption => Boolean(option));
  const groups: PickerGroup[] = recent.length
    ? [{ key: "recent", label: recentLabel, options: recent }]
    : [];
  // A provider label can head more than one run (catalog order is kept), so the key carries the
  // label's run count; the digits end at the first ":", so no label can forge another run's key.
  const runs = new Map<string, number>();
  for (const { group, options } of groupPickerOptions(filtered)) {
    const label = group ?? "";
    const repeat = runs.get(label) ?? 0;
    runs.set(label, repeat + 1);
    groups.push({ key: `group:${repeat}:${label}`, label: group, options });
  }
  return groups;
}

type PickerProps = {
  ariaLabel: string;
  value: string;
  options: PickerOption[];
  disabled?: boolean;
  onChange: (value: string, source?: PickerOption["source"]) => void;
};

/** One row per group with a stable DOM id for aria-activedescendant and keyboard navigation. */
function pickerEntries(groups: PickerGroup[], listId: string) {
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

export type ModelPickerHandle = { open: () => void };

const PAGE_SIZE = 128;

function OptionMark({ option, size }: { option: PickerOption; size: number }) {
  // Long non-model harness settings share the searchable picker and supply their own icon.
  if (option.icon) return <Icon name={option.icon} size={size} />;
  return <ModelMark modelRef={option.value} modelID={option.modelID} harness={option.source?.harness} size={size} />;
}

/**
 * The model picker: a composer chip that opens a searchable, provider-grouped list. Type filters
 * (name, ref, provider, metadata), arrows + Enter pick, Esc closes and returns focus to the chip.
 * The chip carries the missing-key warning and a pending marker for a choice not yet sent; models
 * the app must refuse (no key, no tool calling) stay visible but disabled with their reason.
 */
export const ModelPicker = forwardRef<ModelPickerHandle, PickerProps & {
  placeholder: string;
  searchLabel: string;
  emptyLabel: string;
  recentLabel: string;
  recentRefs: string[];
  pagination?: { previous: string; next: string };
  pendingLabel?: string;
  route?: (close: () => void) => ReactNode;
  peer?: { harness: string; selector?: string; label: string };
  onOpen?: () => void;
  /** Optional footer row (e.g. "Manage providers"); rendered inside the popover. */
  footer?: { label: string; onSelect: () => void };
}>(function ModelPicker(
  {
    ariaLabel,
    value,
    options,
    placeholder,
    searchLabel,
    emptyLabel,
    recentLabel,
    recentRefs,
    pagination,
    pendingLabel,
    route,
    peer,
    onOpen,
    disabled,
    onChange,
    footer,
  },
  ref,
) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [page, setPage] = useState(0);
  // A refresh can insert rows above the keyboard cursor. Never move it to another executor.
  const [activeKey, setActiveKey] = useState<string>();
  const triggerRef = useRef<HTMLButtonElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const listId = useId();

  const selected = options.find((option) => option.value === value && option.source?.harness === peer?.harness &&
    option.source?.selector === peer?.selector);
  const filtered = useMemo(() => filterPickerOptions(options, query), [options, query]);
  // Keep the DOM and keyboard index bounded, but search the whole catalog, not just this page.
  const pages = pagination ? Math.ceil(filtered.length / PAGE_SIZE) : 1;
  const currentPage = Math.max(0, Math.min(page, pages - 1));
  const groups = useMemo(() => {
    const start = currentPage * PAGE_SIZE;
    const rows = pages > 1 ? filtered.slice(start, start + PAGE_SIZE) : filtered;
    return pickerGroups(rows, recentRefs, recentLabel);
  }, [filtered, recentRefs, recentLabel, currentPage, pages]);
  // A Recent row and its provider row share an option, but never a keyboard position.
  const { entries, groupStarts } = useMemo(() => pickerEntries(groups, listId), [groups, listId]);
  // Keyboard navigation skips disabled rows; they stay visible with their reason.
  const enabledIndexes = useMemo(
    () => entries.map((entry, index) => (entry.option.disabled ? -1 : index)).filter((index) => index >= 0),
    [entries],
  );

  const activeIndex = activeKey ? enabledIndexes.findIndex((index) => entries[index].key === activeKey) : -1;
  // The active row stays visible while arrows walk the list.
  useEffect(() => {
    const index = enabledIndexes[activeIndex];
    if (index === undefined) return;
    document.getElementById(entries[index].id)?.scrollIntoView?.({ block: "nearest" });
  }, [activeIndex, enabledIndexes, entries]);

  // Reset in the same update as opening, so focus never exposes a previous query or active row.
  const openPicker = useCallback(() => {
    if (disabled) return;
    setQuery("");
    setPage(0);
    setActiveKey(undefined);
    setOpen(true);
    onOpen?.();
  }, [disabled, onOpen]);
  useImperativeHandle(ref, () => ({ open: openPicker }), [openPicker]);

  // Escape and selection return to the chip. Tab or a press on another control keeps its new target.
  useEffect(() => {
    if (!open) return;
    const anchor = triggerRef.current?.parentElement;
    searchRef.current?.focus();
    return () => {
      if (document.activeElement === document.body || anchor?.contains(document.activeElement)) triggerRef.current?.focus();
    };
  }, [open]);

  const select = (option: PickerOption) => {
    if (disabled || option.disabled) return;
    setOpen(false);
    if (option.source) onChange(option.value, option.source);
    else onChange(option.value);
  };

  const movePage = (delta: number) => {
    setPage(currentPage + delta);
    setActiveKey(undefined);
    document.getElementById(listId)?.scrollTo?.(0, 0);
    searchRef.current?.focus();
  };

  const moveActive = (delta: number) => {
    if (!enabledIndexes.length) return;
    const count = enabledIndexes.length;
    const next = activeIndex < 0 ? 0 : (activeIndex + delta + count) % count;
    setActiveKey(entries[enabledIndexes[next]].key);
  };

  const onSearchKeyDown = (event: ReactKeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      // From the input (no active row) ArrowDown lands on the first enabled row.
      moveActive(event.key === "ArrowDown" ? 1 : -1);
    } else if (event.key === "Home") {
      event.preventDefault();
      if (enabledIndexes.length) setActiveKey(entries[enabledIndexes[0]].key);
    } else if (event.key === "End") {
      event.preventDefault();
      if (enabledIndexes.length) setActiveKey(entries[enabledIndexes[enabledIndexes.length - 1]].key);
    } else if (event.key === "Enter") {
      event.preventDefault();
      // Enter with no row walked to yet picks the first enabled match.
      const index = activeKey ? enabledIndexes[activeIndex] : enabledIndexes[0];
      if (index !== undefined) select(entries[index].option);
    }
  };

  return (
    <span className="popover-anchor model-anchor">
      <button
        ref={triggerRef}
        type="button"
        className={`chip model-chip ${selected?.badgeTone === "warning" ? "is-warn" : ""}`}
        disabled={disabled}
        onClick={() => open ? setOpen(false) : openPicker()}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={`${ariaLabel}: ${selected?.label ?? placeholder}`}
        aria-description={peer?.label}
        title={peer ? `${peer.label} · ${value}` : value}
      >
        {selected ? <OptionMark option={selected} size={14} /> : <Icon name={peer ? "shell" : "model"} size={14} />}
        {peer && selected && <bdi className="model-peer">{peer.label}</bdi>}
        <span className="chip-label">{selected?.label ?? placeholder}</span>
        {pendingLabel && <span className="tag is-pending">{pendingLabel}</span>}
        <Icon name="collapse" size={12} className="chip-caret" />
      </button>
      <AnchoredPopover open={open} onClose={() => setOpen(false)} placement="above-end" label={ariaLabel} className="model-popover">
        {open && route?.(() => setOpen(false))}
        <div className="search-field model-search">
          <Icon name="search" size={14} />
          <input
            ref={searchRef}
            value={query}
            onChange={(event) => {
              setQuery(event.target.value);
              setPage(0);
              setActiveKey(undefined);
            }}
            onKeyDown={onSearchKeyDown}
            placeholder={searchLabel}
            aria-label={searchLabel}
            aria-expanded="true"
            aria-controls={listId}
            aria-activedescendant={entries[enabledIndexes[activeIndex] ?? -1]?.id}
          />
        </div>
        <div className="model-list" role="listbox" aria-label={ariaLabel} id={listId}>
          {groups.length === 0 && <p className="popover-empty">{emptyLabel}</p>}
          {groups.map((group, groupIndex) => (
            <div key={group.key} className="model-group" role={group.label ? "group" : undefined} aria-label={group.label}>
              {group.label && (
                <div className="menu-label">
                  {group.key !== "recent" && <ProviderMark
                    provider={group.options[0].source?.harness ?? group.options[0].value.split("/", 1)[0]}
                    name={group.label} size={13}
                  />}
                  {group.label}
                </div>
              )}
              {group.options.map((option, optionIndex) => {
                const index = groupStarts[groupIndex] + optionIndex;
                const isActive = enabledIndexes[activeIndex] === index;
                return (
                  <button
                    key={entries[index].key}
                    id={entries[index]?.id}
                    type="button"
                    role="option"
                    aria-selected={option === selected}
                    aria-disabled={option.disabled || undefined}
                    className={`model-row ${option === selected ? "is-selected" : ""} ${isActive ? "is-active" : ""}`}
                    disabled={disabled || option.disabled}
                    title={option.disabled ? option.disabledReason : option.value}
                    onClick={() => select(option)}
                  >
                    <OptionMark option={option} size={16} />
                    <span className="model-row-main">
                      <span className="model-row-name">
                        {option.label}
                        {option.badge && <span className={`tag ${option.badgeTone === "warning" ? "is-warn" : ""}`}>{option.badge}</span>}
                      </span>
                      {(option.description || option.value) !== option.label && option.value !== "auto" && (
                        <span className="model-row-ref mono">{option.description || option.value}</span>
                      )}
                      {option.disabled && option.disabledReason && (
                        <span className="model-row-reason">{option.disabledReason}</span>
                      )}
                    </span>
                    {option === selected && <Icon name="checkmark" size={14} className="menu-check" />}
                  </button>
                );
              })}
            </div>
          ))}
        </div>
        {pagination && pages > 1 && <div className="model-pages">
          <button type="button" className="btn btn-sm btn-ghost" disabled={!currentPage} onClick={() => movePage(-1)}>{pagination.previous}</button>
          <span role="status">{currentPage + 1} / {pages}</span>
          <button type="button" className="btn btn-sm btn-ghost" disabled={currentPage + 1 === pages} onClick={() => movePage(1)}>{pagination.next}</button>
        </div>}
        {footer && (
          <button
            type="button"
            className="popover-footer-link"
            onClick={() => {
              setOpen(false);
              footer.onSelect();
            }}
          >
            <Icon name="tune" size={14} />
            {footer.label}
          </button>
        )}
      </AnchoredPopover>
    </span>
  );
});
