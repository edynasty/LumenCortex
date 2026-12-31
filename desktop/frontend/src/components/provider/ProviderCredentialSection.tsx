import { useEffect, useId, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { fill } from "../../lib/i18n/fill";
import type { CredentialStatus, ProviderCatalogScope } from "../../types";
import { Button } from "../primitives/Button";
import { ContextMenu } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { InfoTip } from "../settings/SettingRow";
import { providerCopy, type ProviderLocale } from "./provider-copy";

/** Matches a value that names an environment variable rather than a literal key. */
const ENV_VALUE_PATTERN = /^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$|^\{env:([A-Za-z_][A-Za-z0-9_]*)\}$/;

type Props = {
  locale: ProviderLocale;
  scope: ProviderCatalogScope;
  providerId: string;
  testing: boolean;
  /** draftApiKey is the literal typed but not saved, or "" to test the saved credential. */
  onTestConnection: (draftApiKey: string) => void;
  onCatalogChanged: () => void;
};

/**
 * Per-provider API key management for an existing provider: ONE field that accepts either a
 * literal key or an environment placeholder (`${NAME}` / `{env:NAME}`); the backend classifies
 * the value inside SaveProviderCredential (literal → stored in the local credentials file with
 * a {secret:NAME} reference; placeholder → an {env:NAME} reference in config, stored key
 * removed). A literal lives only in this component's input state, travels to Go only as the
 * argument of a save or a connection test, and is cleared after every save attempt; nothing here
 * ever renders, returns or logs a key value. A stored literal is never read back — the field shows
 * only a dot-mask placeholder while status.source is "stored".
 */
export function ProviderCredentialSection({
  locale,
  scope,
  providerId,
  testing,
  onTestConnection,
  onCatalogChanged,
}: Props) {
  const t = providerCopy[locale];
  const [status, setStatus] = useState<CredentialStatus | null>(null);
  const [loadFailed, setLoadFailed] = useState(false);
  const [keyInput, setKeyInput] = useState("");
  const [busy, setBusy] = useState<"save" | "remove" | null>(null);
  const [actionError, setActionError] = useState("");
  const [confirmingRemove, setConfirmingRemove] = useState(false);
  const [menuAt, setMenuAt] = useState<{ x: number; y: number; endX: number; endY: number } | null>(null);
  const actionsId = useId();

  // Guards a response landing after the user switched provider or scope mid-flight.
  const target = `${scope}:${providerId}`;
  const targetRef = useRef(target);

  // While status.source is "env" the field holds the visible, non-secret reference text.
  const envRefText = status?.source === "env" && status.ref?.startsWith("{env:")
    ? "$" + "{" + status.ref.slice(5, -1) + "}"
    : "";
  const [edited, setEdited] = useState(false);
  const value = edited ? keyInput : envRefText;

  useEffect(() => {
    targetRef.current = target;
    let cancelled = false;
    setStatus(null);
    setLoadFailed(false);
    setKeyInput("");
    setEdited(false);
    setActionError("");
    setConfirmingRemove(false);
    setMenuAt(null);
    bridge.providerCredentialStatus(scope, providerId)
      .then((next) => {
        if (cancelled || targetRef.current !== target) return;
        setStatus(next);
      })
      .catch(() => {
        if (!cancelled) setLoadFailed(true);
      });
    return () => {
      cancelled = true;
    };
  }, [scope, providerId, target]);

  const hasStoredRef = status?.source === "stored";

  async function saveKey() {
    const raw = value.trim();
    if (!raw || busy) return;
    setBusy("save");
    setActionError("");
    try {
      const next = await bridge.saveProviderCredential(scope, providerId, raw);
      if (targetRef.current === target) {
        setStatus(next);
        setConfirmingRemove(false);
        onCatalogChanged();
      }
    } catch {
      // Deliberately generic: the backend's error text is dropped, never surfaced.
      if (targetRef.current === target) setActionError(t.keySaveFailed);
    } finally {
      // The value leaves with the call — success or failure, the input is emptied.
      if (targetRef.current === target) {
        setKeyInput("");
        setEdited(false);
      }
      setBusy(null);
    }
  }

  async function removeKey() {
    if (busy) return;
    setBusy("remove");
    setActionError("");
    try {
      const next = await bridge.removeProviderCredential(scope, providerId);
      if (targetRef.current === target) {
        setStatus(next);
        setConfirmingRemove(false);
        onCatalogChanged();
      }
    } catch {
      if (targetRef.current === target) setActionError(t.keyRemoveFailed);
    } finally {
      setBusy(null);
    }
  }

  const envName = status?.ref?.startsWith("{env:") ? status.ref.slice(5, -1) : "";
  const statusText = loadFailed
    ? t.statusLoadFailed
    : status === null
      ? ""
      : status.source === "stored"
        ? t.keySaved
        : status.source === "env"
          ? fill(status.set ? t.keyEnvSet : t.keyEnvUnset, { name: envName })
          : t.keyNone;

  // A placeholder names a variable (plain text); anything else may be a literal (masked).
  const looksLikePlaceholder = ENV_VALUE_PATTERN.test(value.trim());
  const inputType = looksLikePlaceholder ? "text" : "password";
  const placeholder = hasStoredRef ? t.keyMasked : t.keyInputPlaceholder;

  // A typed key is tested before it is saved. A typed reference is resolved only from the saved
  // configuration, so testing it would silently try the previous credential.
  const draftKey = edited ? value.trim() : "";
  const unsavedReference = looksLikePlaceholder && draftKey !== "" && draftKey !== envRefText;

  function cancelRemove() {
    setConfirmingRemove(false);
    document.getElementById(actionsId)?.focus();
  }

  function onInputChange(next: string) {
    setKeyInput(next);
    setEdited(true);
  }

  return (
    <section className="provider-credential" aria-label={t.apiKeySection}>
      <header>
        <h5 className="subhead">{t.apiKeySection}</h5>
        <InfoTip label={t.aboutKey}>{t.storedHint}</InfoTip>
        <p className="provider-credential-status" aria-live="polite">{statusText}</p>
        {hasStoredRef && (
          <>
            <IconButton
              id={actionsId}
              icon={<Icon name="more" size={14} />}
              size="sm"
              label={t.keyActions}
              aria-haspopup="menu"
              aria-expanded={menuAt !== null}
              disabled={busy !== null}
              onClick={(event) => {
                const box = event.currentTarget.getBoundingClientRect();
                setMenuAt({ x: box.left, y: box.bottom + 4, endX: box.right, endY: box.top - 4 });
              }}
            />
            <ContextMenu
              open={menuAt !== null}
              at={menuAt ?? { x: 0, y: 0 }}
              label={t.keyActions}
              items={[{ id: "clear", label: t.removeKey, danger: true, run: () => setConfirmingRemove(true) }]}
              onClose={() => setMenuAt(null)}
            />
          </>
        )}
      </header>
      <div className="provider-credential-line">
        <input
          className="input mono"
          type={inputType}
          value={value}
          onChange={(event) => onInputChange(event.target.value)}
          placeholder={placeholder}
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          aria-label={t.apiKeySection}
          disabled={busy !== null}
        />
        <Button
          variant="secondary"
          disabled={testing || busy !== null || unsavedReference}
          title={unsavedReference ? t.testAfterSave : undefined}
          onClick={() => onTestConnection(looksLikePlaceholder ? "" : draftKey)}
        >
          {t.testConnection}
        </Button>
        <Button variant={draftKey ? "primary" : "secondary"} disabled={busy !== null || value.trim() === ""} onClick={() => void saveKey()}>
          {hasStoredRef ? t.replaceKey : t.save}
        </Button>
      </div>
      {actionError && <p className="field-help is-error" role="alert">{actionError}</p>}
      {hasStoredRef && confirmingRemove && (
        <div
          className="provider-credential-remove"
          role="group"
          aria-label={t.confirmRemoveKey}
          onKeyDown={(event) => {
            if (event.key !== "Escape" || busy) return;
            event.stopPropagation();
            cancelRemove();
          }}
        >
          <span>{t.confirmRemoveKey}</span>
          <Button autoFocus variant="ghost" size="sm" disabled={busy !== null} onClick={cancelRemove}>{t.cancel}</Button>
          <Button variant="danger" size="sm" disabled={busy !== null} onClick={() => void removeKey()}>{t.confirmRemoveKeyAction}</Button>
        </div>
      )}
    </section>
  );
}
