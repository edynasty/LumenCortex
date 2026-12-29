import { useRef, type ReactNode } from "react";
import { useMark } from "./useMark";

type Option<T extends string> = { value: T; label: ReactNode; title?: string; disabled?: boolean };

type Props<T extends string> = {
  value: T;
  options: Option<T>[];
  ariaLabel: string;
  size?: "sm" | "md";
  className?: string;
  onChange: (value: T) => void;
};

export function SegmentedControl<T extends string>({ value, options, ariaLabel, size = "md", className = "", onChange }: Props<T>) {
  const box = useRef<HTMLDivElement>(null);
  const thumb = useRef<HTMLSpanElement>(null);
  useMark(box, thumb, "button.is-on");
  return (
    <div ref={box} className={`segmented segmented-${size} ${className}`.trim()} role="radiogroup" aria-label={ariaLabel}>
      <span ref={thumb} className="segmented-thumb" aria-hidden="true" />
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          role="radio"
          data-mark-key={option.value}
          aria-checked={value === option.value}
          aria-label={option.title}
          title={option.title}
          disabled={option.disabled}
          className={value === option.value ? "is-on" : ""}
          onClick={() => onChange(option.value)}
        >
          {option.label}
        </button>
      ))}
    </div>
  );
}
