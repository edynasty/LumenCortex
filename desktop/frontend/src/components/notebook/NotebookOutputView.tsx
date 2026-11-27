import { useEffect, useRef } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { NotebookOutput, NotebookOutputExtension } from "../../types";
import { Icon } from "../primitives/Icon";

type Props = {
  output: NotebookOutput;
  labels: AppCopy;
  /** Artifact previews already loaded, keyed by artifact id (data URLs). */
  artifactUrls: Record<string, string>;
  /** Artifact reads that failed for good, keyed by artifact id. */
  artifactErrors: Record<string, string>;
  onLoadArtifact: (reference: NotebookOutputExtension) => void;
  onRetryArtifact: (reference: NotebookOutputExtension) => void;
};

/**
 * One cell output. Text is shown as text: an HTML payload is never mounted, so importing a notebook
 * from elsewhere cannot run a script in this window. An image artifact is loaded on demand from Core
 * and shown as a data URL; a large one stays a reference with its size and digest.
 *
 * The load effect is keyed on the artifact id and the preview's presence, never on the output object:
 * a page re-render must not ask Core for the same bytes again, and a reference whose read is final is
 * not asked for again at all until the user retries.
 */
export function NotebookOutputView({
  output, labels, artifactUrls, artifactErrors, onLoadArtifact, onRetryArtifact,
}: Props) {
  const reference = output.metadata?.lc;
  const artifactId = reference?.artifactId ?? "";
  const artifactUrl = artifactId ? artifactUrls[artifactId] : undefined;
  const artifactError = artifactId ? artifactErrors[artifactId] : undefined;
  const artifactMime = reference?.mime ?? "";

  const inlinePayload = Boolean(
    output.data && Object.keys(output.data).some((mime) => mime.startsWith("image/")),
  );
  // The reference is a new object on every render (it is parsed from Core's JSON); the effect reads it
  // through a ref so its dependencies stay the values that decide whether a read is needed.
  const referenceRef = useRef(reference);
  referenceRef.current = reference;
  useEffect(() => {
    // An inline payload is already the content; only a reference without bytes needs a fetch, and a
    // failed read waits for the user's retry.
    if (!artifactId || artifactUrl || inlinePayload || artifactError) return;
    const current = referenceRef.current;
    if (current) onLoadArtifact(current);
  }, [artifactId, artifactUrl, inlinePayload, artifactError, onLoadArtifact]);

  if (output.output_type === "stream") {
    return (
      <pre className={`nb-output-stream ${output.name === "stderr" ? "is-stderr" : ""}`}>{output.text ?? ""}</pre>
    );
  }

  if (output.output_type === "error") {
    return (
      <div className="nb-output-error">
        <div className="nb-output-error-head">
          <Icon name="failed" size={13} />
          <strong>{output.ename || labels.notebookCellError}</strong>
          {output.evalue && <span>{output.evalue}</span>}
        </div>
        {output.traceback && output.traceback.length > 0 && <pre>{output.traceback.join("\n")}</pre>}
      </div>
    );
  }

  const data = output.data ?? {};
  const inlineImage = Object.entries(data).find(([mime]) => mime.startsWith("image/"));
  const text = mimeText(data["text/plain"]) || mimeText(data["text/markdown"]);
  const html = mimeText(data["text/html"]);

  return (
    <div className="nb-output-rich">
      {inlineImage && (
        <img
          className="nb-output-image"
          src={dataUrl(inlineImage[0], mimeText(inlineImage[1]))}
          alt={labels.notebookImage}
        />
      )}
      {reference?.artifactId && (
        <ArtifactView
          reference={reference}
          mime={artifactMime}
          url={artifactUrl}
          error={artifactError}
          labels={labels}
          size={reference.size ?? 0}
          // The same picture can be both an inline display and an artifact: one image, and the
          // reference still carries its size and digest for the download metadata.
          inline={Boolean(inlineImage)}
          onRetry={() => onRetryArtifact(reference)}
        />
      )}
      {text && <pre className="nb-output-text">{text}</pre>}
      {!text && !inlineImage && !reference?.artifactId && html && (
        <div className="nb-output-inert">
          <span className="nb-output-inert-note">
            <Icon name="about" size={12} />
            {labels.notebookHTMLInert}
          </span>
          <pre className="nb-output-text">{html}</pre>
        </div>
      )}
      {reference?.truncated && (
        <span className="nb-output-truncated">{labels.notebookCellTruncated}</span>
      )}
      {reference?.notDurable && (
        <span className="nb-output-volatile">
          <Icon name="about" size={12} />
          {labels.notebookArtifactVolatile}
        </span>
      )}
    </div>
  );
}

/** One artifact output: an image preview, text, the reference with its size and digest, or its failure. */
function ArtifactView({
  reference,
  mime,
  url,
  error,
  labels,
  size,
  inline,
  onRetry,
}: {
  reference: NotebookOutputExtension;
  mime: string;
  url?: string;
  error?: string;
  labels: AppCopy;
  size: number;
  /** The payload is already rendered above; show the metadata only. */
  inline: boolean;
  onRetry: () => void;
}) {
  const isImage = mime.startsWith("image/");
  const isText = mime.startsWith("text/") || mime === "application/json";
  return (
    <div className="nb-artifact">
      <div className="nb-artifact-head">
        <Icon name={isImage ? "vision" : "file"} size={13} />
        <span className="nb-artifact-mime">{mime || labels.notebookArtifact}</span>
        {size > 0 && <span className="nb-artifact-size">{formatBytes(size)}</span>}
        {reference.sha256 && <code className="nb-artifact-digest">{reference.sha256.slice(0, 12)}</code>}
      </div>
      {error ? (
        <div className="nb-artifact-error" role="status">
          <span className="nb-artifact-error-note">{labels.notebookArtifactError}</span>
          <span className="nb-artifact-error-detail">{error}</span>
          <button type="button" className="nb-artifact-retry" onClick={onRetry}>
            {labels.notebookArtifactRetry}
          </button>
        </div>
      ) : (
        <>
          {isImage && !inline && url && <img className="nb-output-image" src={url} alt={labels.notebookImage} />}
          {isImage && !inline && !url && <span className="nb-artifact-loading">{labels.notebookArtifactLoading}</span>}
          {isText && !inline && url && <pre className="nb-output-text">{dataUrlText(url)}</pre>}
          {!isImage && !isText && (
            <span className="nb-artifact-loading">
              {reference.artifactId} · {labels.notebookArtifactHint}
            </span>
          )}
        </>
      )}
    </div>
  );
}

/** The text of one mime bundle value: a string as it is, any other JSON value as its JSON. */
function mimeText(value: string | Record<string, unknown> | undefined): string {
  if (value === undefined) return "";
  return typeof value === "string" ? value : JSON.stringify(value);
}

/**
 * A data URL for one mime bundle entry. A binary payload is base64; SVG is XML text, as nbformat
 * stores it, so it is encoded as text — base64-decoding it as if it were an image produced a broken
 * image.
 */
function dataUrl(mime: string, value: string): string {
  if (mime === "image/svg+xml") return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(value)}`;
  return `data:${mime};base64,${value}`;
}

/** The text of a text/* data URL. */
function dataUrlText(url: string): string {
  const comma = url.indexOf(",");
  if (comma < 0) return "";
  try {
    const binary = atob(url.slice(comma + 1));
    const bytes = new Uint8Array(binary.length);
    for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i);
    return new TextDecoder().decode(bytes);
  } catch {
    return "";
  }
}

function formatBytes(size: number): string {
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  return `${(size / (1024 * 1024)).toFixed(1)} MB`;
}
