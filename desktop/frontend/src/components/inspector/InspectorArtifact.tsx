import { useCallback, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { NotebookOutputExtension } from "../../types";
import { NotebookOutputView } from "../notebook/NotebookOutputView";
import "../notebook/notebook.css";

// One selected artifact at a time; no growing preview cache or filesystem path reads.
export function InspectorArtifact({ sessionId, artifactId, evalSessionId, labels }: {
  sessionId: string; artifactId: string; evalSessionId?: string; labels: AppCopy;
}) {
  const [reference, setReference] = useState<NotebookOutputExtension>({ artifactId });
  const [url, setUrl] = useState("");
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    setError("");
    try {
      const artifact = evalSessionId
        ? await bridge.executionArtifact(sessionId, evalSessionId, artifactId)
        : await bridge.storedExecutionArtifact(sessionId, artifactId);
      setReference({ artifactId, sessionId: artifact.sessionId, mime: artifact.mime, size: artifact.size, sha256: artifact.sha256, notDurable: Boolean(evalSessionId) });
      if (artifact.size > 2 * 1024 * 1024) { setError(labels.notebookCellTruncated); return; }
      setUrl(`data:${artifact.mime};base64,${artifact.data}`);
    } catch (cause) { setError(String(cause)); }
  }, [sessionId, evalSessionId, artifactId, labels.notebookCellTruncated]);
  return <NotebookOutputView output={{ output_type: "display_data", metadata: { lc: reference } }} labels={labels}
    artifactUrls={url ? { [artifactId]: url } : {}} artifactErrors={error ? { [artifactId]: error } : {}}
    onLoadArtifact={load} onRetryArtifact={load} />;
}
