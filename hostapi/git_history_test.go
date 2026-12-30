package hostapi_test

import (
	"reflect"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v114DTOs = map[string]bool{}

func init() {
	for _, dto := range []any{
		hostapi.GitHistoryRequest{}, hostapi.GitHistory{}, hostapi.GitBranch{}, hostapi.GitCommitSummary{},
		hostapi.GitCommitDetailRequest{}, hostapi.GitCommitDetail{}, hostapi.GitCommitFile{},
	} {
		register(dto)
		v114DTOs[reflect.TypeOf(dto).Name()] = true
	}
}

var v114WireSamples = map[string]string{
	"GitHistoryRequest":      `{"scope":{"workspaceId":"ws","sessionId":"s"},"ref":"refs/heads/main","limit":20}`,
	"GitBranch":              `{"name":"main","hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","current":true,"remote":false}`,
	"GitCommitSummary":       `{"hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","parents":["bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"],"subject":"Change","author":"Ada","timestamp":1700000000000}`,
	"GitHistory":             `{"branches":[{"name":"main","hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","current":true,"remote":false}],"commits":[{"hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","parents":[],"subject":"Initial","author":"Ada","timestamp":1700000000000}],"truncated":false}`,
	"GitCommitDetailRequest": `{"scope":{"workspaceId":"ws"},"hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`,
	"GitCommitFile":          `{"path":"readme.txt","status":"A"}`,
	"GitCommitDetail":        `{"hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","body":"More information","files":[{"path":"readme.txt","status":"A"}],"truncated":false}`,
}
