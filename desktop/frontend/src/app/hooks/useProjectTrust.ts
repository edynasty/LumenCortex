import type { WorkspaceViewProps } from "../workspace-view-props";

type Options = {
  /** Answers "" once the project is trusted, else why it is not. */
  trustWorkspace: () => Promise<string>;
  reloadAgents: () => Promise<unknown>;
  setError: (message: string) => void;
};

/** The two entries to trusting the project: one that reports a failure to the app, one that shows it in place. */
export function useProjectTrust({ trustWorkspace, reloadAgents, setError }: Options): Pick<WorkspaceViewProps, "onTrustWorkspace" | "onTrustFromTerminal"> {
  // A trusted project's own agents join the catalog.
  const trust = async () => {
    const failure = await trustWorkspace();
    void reloadAgents().catch(() => undefined);
    return failure;
  };
  return {
    onTrustWorkspace: () => void trust().then((failure) => { if (failure) setError(failure); }),
    onTrustFromTerminal: trust,
  };
}
