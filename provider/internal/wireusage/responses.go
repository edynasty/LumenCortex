package wireusage

// Responses uses different wire keys from Chat Completions. Its counters have
// the same inclusive semantics: cached input and reasoning output are subsets.
type Responses struct {
	Input             counter                 `json:"input_tokens"`
	Output            counter                 `json:"output_tokens"`
	Total             counter                 `json:"total_tokens"`
	Details           openAIDetails           `json:"input_tokens_details"`
	CompletionDetails openAICompletionDetails `json:"output_tokens_details"`
	Cost              costHint                `json:"cost"`
}

// OpenAI projects a snapshot before merging, retaining null, invalid and absent
// counters for the shared cumulative accounting and conflict checks.
func (u Responses) OpenAI() OpenAI {
	return OpenAI{
		Input: u.Input, Output: u.Output, Total: u.Total, Details: u.Details,
		CompletionDetails: u.CompletionDetails, Cost: u.Cost,
	}
}
