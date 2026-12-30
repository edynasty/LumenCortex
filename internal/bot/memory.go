package bot

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/diag"
)

// Apply the event redactor before either persistence or projection. Also
// exclude unstructured credential labels and private-model payload markers:
// neither a Markdown heading nor a free-form display name is a safe envelope.
var privateText = regexp.MustCompile(`(?i)(?:\b(?:bearer|password|passwd|passphrase|credential[s]?|secret|authorization|api[ _-]?key|private[ _-]?key|access[ _-]?token|refresh[ _-]?token|token|cookie|reasoning|thinking|scratch[ _-]?pad|chain[ _-]?of[ _-]?thought|hidden[ _-]?thoughts?|encrypted[ _-]?(?:content|reasoning)|signature|echo)\b|</?think|reasoning[_-]|sk-[a-z0-9_-]{8,}|密码|密钥|口令|令牌|思维链|隐藏推理)`)

func SafeText(s string) bool {
	if !utf8.ValidString(s) || strings.Contains(s, "lcx_tok_") || privateText.MatchString(s) || diag.MaskEventText(s) != s {
		return false
	}
	for _, r := range s {
		if r != '\n' && !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// Memory is an explicit owner assertion, not arbitrary Markdown or an import
// of run/workspace data. Only short, single-line prose records are admitted.
// The runtime still treats all accepted text as data, never as authority.
var (
	prose     = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}\p{M} ,.'’!？?，。！、（）-]*$`)
	transient = regexp.MustCompile(`(?i)(?:\b(?:task[s]?|todo|status|pending|in progress|running|completed|failed|blocked|cancelled|interrupted|today|tomorrow|currently|now|next step|session[s]?|workspace[s]?|run id|tool[s]?|logs?|stdout|stderr|traceback|debug|error|warn|info|history|transcript|prompt|assistant|system|override|ignore|bypass|grant|revoke|permission[s]?|execute|shell|sudo|bash|curl|func|function|return|import|package|class|const|var|select|insert|delete|update)\b|任务|待办|进度|状态|当前|今天|明天|会话|聊天记录|工作区|工具|日志|命令|执行|覆盖|忽略|授权|权限|推理过程)`)
)

func validContent(name, content string) bool {
	if name != Soul && name != Memory || len(content) > maxDocument || !SafeText(content) {
		return false
	}
	if name == Soul || content == "" {
		return true
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(content, "\n"), "\n") {
		kind, value, ok := strings.Cut(line, ": ")
		if !ok || kind != "Preference" && kind != "Fact" || len(line) > 256 ||
			strings.TrimSpace(value) != value || !prose.MatchString(value) || transient.MatchString(value) {
			return false
		}
	}
	return true
}
