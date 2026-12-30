package hostapi

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	MethodGitHistory      = "git.history"
	MethodGitCommitDetail = "git.commitDetail"
	CapGitHistory         = "git.history.read.v1"
)

var v114Catalog = []Method{
	{MethodGitHistory, KindQuery, CapGitHistory, "GitHistoryRequest", "GitHistory", true, "1.14"},
	{MethodGitCommitDetail, KindQuery, CapGitHistory, "GitCommitDetailRequest", "GitCommitDetail", true, "1.14"},
}

// Ref is empty for HEAD, otherwise a fully qualified local or remote branch
// from the visible inventory. It is never interpreted as a Git revision.
type GitHistoryRequest struct {
	Scope Scope  `json:"scope"`
	Ref   string `json:"ref,omitempty"`
	Limit int    `json:"limit"`
}

func (r GitHistoryRequest) Validate() error {
	if r.Limit < 1 || r.Limit > MaxPageItems {
		return wp8FilesInvalid()
	}
	if r.Ref != "" {
		if !strings.HasPrefix(r.Ref, "refs/heads/") && !strings.HasPrefix(r.Ref, "refs/remotes/") ||
			len(r.Ref) > 1024 || !utf8.ValidString(r.Ref) || strings.ContainsAny(r.Ref, " \t\r\n\x00~^:?*[\\") ||
			strings.Contains(r.Ref, "..") || strings.Contains(r.Ref, "@{") || strings.HasSuffix(r.Ref, "/") {
			return wp8FilesInvalid()
		}
	}
	return nil
}

type GitBranch struct {
	Name    string `json:"name"`
	Hash    string `json:"hash"`
	Current bool   `json:"current"`
	Remote  bool   `json:"remote"`
}

type GitCommitSummary struct {
	Hash      string   `json:"hash"`
	Parents   []string `json:"parents"`
	Subject   string   `json:"subject"`
	Author    string   `json:"author"`
	Timestamp int64    `json:"timestamp"` // Unix milliseconds
}

type GitHistory struct {
	Branches  []GitBranch        `json:"branches"`
	Commits   []GitCommitSummary `json:"commits"`
	Truncated bool               `json:"truncated"`
}

type GitCommitDetailRequest struct {
	Scope Scope  `json:"scope"`
	Hash  string `json:"hash"`
}

var gitCommitHash = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func (r GitCommitDetailRequest) Validate() error {
	if !gitCommitHash.MatchString(r.Hash) {
		return wp8FilesInvalid()
	}
	return nil
}

type GitCommitFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type GitCommitDetail struct {
	Hash      string          `json:"hash"`
	Body      string          `json:"body"`
	Files     []GitCommitFile `json:"files"`
	Truncated bool            `json:"truncated"`
}
