import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ProviderPackage } from "../../types";
import { DesktopSelect } from "../primitives/Select";
import { tierChoices } from "./catalog-draft";

export function ServiceTierField({ labels, pkg, value, disabled, onChange }: {
  labels: AppCopy;
  pkg?: ProviderPackage;
  value?: string;
  disabled?: boolean;
  onChange: (value: string | undefined) => void;
}) {
  return (
    <div className="field">
      <span className="field-label">{labels.serviceTier}</span>
      <DesktopSelect
        ariaLabel={labels.serviceTier}
        value={value ?? ""}
        placeholder={value || labels.serviceTierInherit}
        options={tierChoices(pkg).map((tier) => ({
          value: tier,
          label: !tier ? labels.serviceTierInherit : tier === "none" ? labels.serviceTierNone : tier === "priority" ? labels.serviceTierFast : tier,
        }))}
        disabled={disabled}
        onChange={(tier) => onChange(tier || undefined)}
      />
    </div>
  );
}
