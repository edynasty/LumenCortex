import type { Locale } from "../../lib/i18n/app-copy";

type ShellCopy = {
  resizeChanges: string;
};

export const shellCopy: Record<Locale, ShellCopy> = {
  "zh-CN": {
    resizeChanges: "调整变更面板宽度",
  },
  en: {
    resizeChanges: "Resize the changes panel",
  },
};
