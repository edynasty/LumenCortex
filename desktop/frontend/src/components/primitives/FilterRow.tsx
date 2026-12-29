import { GlideList } from "./GlideList";

export type Filter<T extends string> = {
  value: T;
  label: string;
  /** How much is in it, said where there is any. */
  count?: number;
  /** Something in it waits for the user. */
  urgent?: boolean;
};

type Props<T extends string> = {
  label: string;
  filters: readonly Filter<T>[];
  value: T;
  onChange: (value: T) => void;
};

/** The parts of a page's list in a row, each with how much is in it. Too many for the page, they scroll sideways. */
export function FilterRow<T extends string>({ label, filters, value, onChange }: Props<T>) {
  return (
    <nav className="filter-row" aria-label={label}>
      <GlideList className="filter-list" row=".filter" current=".filter.is-on">
        {filters.map((filter) => {
          const on = filter.value === value;
          return (
            <button
              key={filter.value}
              type="button"
              className={`filter${on ? " is-on" : ""}`}
              data-filter={filter.value}
              data-mark-key={filter.value}
              aria-current={on ? "page" : undefined}
              onClick={(event) => {
                event.currentTarget.scrollIntoView?.({ block: "nearest", inline: "nearest" });
                onChange(filter.value);
              }}
            >
              <span>{filter.label}</span>
              {Boolean(filter.count) && <span className={`filter-count${filter.urgent ? " is-urgent" : ""}`}>{filter.count}</span>}
            </button>
          );
        })}
      </GlideList>
    </nav>
  );
}
