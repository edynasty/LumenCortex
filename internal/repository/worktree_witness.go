package repository

import "context"

// WorktreeWitnessDigest uses the confined workspace inspection (HEAD, index,
// tracked, untracked and ignored files). Neither paths nor bodies leave the
// reader. Two bounded samples must agree on the root and the bound branch.
func (s *Service) WorktreeWitnessDigest(ctx context.Context, branch string) (string, error) {
	var first string
	for range 2 {
		root, id, err := s.workspaceRoot()
		if err != nil {
			return "", err
		}
		budget := int64(MaxInspectionTotal)
		st, err := s.workspaceState(ctx, root, id, &budget)
		if err != nil {
			return "", err
		}
		if st.branch != "refs/heads/"+branch {
			return "", refuse("branch")
		}
		d, err := digestOf(workspaceWitness("", "", id, st))
		if err != nil {
			return "", err
		}
		if first != "" && first != d {
			return "", refuse("unstable")
		}
		first = d
	}
	return first, nil
}
