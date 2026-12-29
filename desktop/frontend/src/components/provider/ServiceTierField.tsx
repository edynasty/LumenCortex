import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ProviderPackage } from "../../types";
import { DesktopSelect } from "../primitives/Select";
import { tierChoices } from "./catalog-draft";

type Props = {
  labels: AppCopy;
  pkg?: ProviderPackage;
  value?: string;
  disabled?: boolean;
  onChange: (value: string | undefined) => void;
};

export function ServiceTierField(props: Props) {
  return (
    <div className="field">
      <span className="field-label">{props.labels.serviceTier}</span>
      <ServiceTierSelect {...props} />
    </div>
  );
}

export function ServiceTierSelect({ labels, pkg, value, disabled, onChange }: Props) {
  return (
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
  );
}
