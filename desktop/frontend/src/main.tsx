import React from "react";
import ReactDOM from "react-dom/client";
import App from "./App";
import { ErrorBoundary } from "./components/app-shell/ErrorBoundary";
import { DesktopUpdateProvider } from "./components/settings/SoftwareUpdate";
import { isNativeMacWindow } from "./lib/bridge";
import { applyThemePreference, initialThemePreference } from "./lib/theme";
import { installTitleBarDoubleClick } from "./lib/titlebar";
import "./app-styles";

if (isNativeMacWindow()) {
  document.documentElement.dataset.chrome = "mac-inset";
  installTitleBarDoubleClick();
}

applyThemePreference(initialThemePreference());

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <ErrorBoundary>
      <DesktopUpdateProvider><App /></DesktopUpdateProvider>
    </ErrorBoundary>
  </React.StrictMode>
);
