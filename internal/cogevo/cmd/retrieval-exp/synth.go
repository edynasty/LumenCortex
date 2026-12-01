package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/protocol"
)

// The synthetic corpus isolates phenomena the real corpora cannot label: paraphrase, Chinese and
// cross-lingual queries, code identifiers written differently, and facts that changed. It is a
// mechanism test, not an estimate of real-task effectiveness (EXP-001 protocol §3.2).
//
// Gold labels follow from construction: a query's gold sessions are the sessions its fact was placed
// in. The queries were written before any method was run against the corpus and are not tuned.

// family is one failure fact with hand-written query forms. Evidence is an English log line placed in
// a tool result; ZhEvidence is a Chinese statement of the same fact placed in an assistant message;
// Para shares no content word with Evidence; ZhQuery is a Chinese question about the fact.
type family struct {
	Evidence   string
	Para       string
	ZhEvidence string
	ZhQuery    string
}

var families = []family{
	{"dial tcp 127.0.0.1:{port}: connect: connection refused", "client could not reach the local server, nothing was listening", "排查结论：本地服务没有监听，连接被拒绝", "连接本地服务被拒绝"},
	{"listen tcp :{port}: bind: address already in use", "service failed to start because another process held that socket", "排查结论：端口已被占用导致服务无法启动", "服务启动失败 端口占用"},
	{"error: database is locked (SQLITE_BUSY) while writing table {table}", "a concurrent writer blocked the embedded store", "排查结论：数据库被锁住，写入失败", "数据库锁住 写入失败"},
	{"fatal: refusing to merge unrelated histories", "git would not combine two branches lacking a shared ancestor", "排查结论：合并时提示两个分支历史无关", "合并分支 历史无关"},
	{"x509: certificate signed by unknown authority", "TLS verification rejected the peer because its issuer was untrusted", "排查结论：证书不受信任导致 HTTPS 请求失败", "HTTPS 证书不受信任"},
	{"OOMKilled: container {name} exceeded memory limit {mem}Mi", "the box ran out of RAM and the kernel terminated it", "排查结论：容器内存超限被杀掉", "容器内存超限 被杀"},
	{"context deadline exceeded after {n}s waiting for upstream response", "request timed out before the provider answered", "排查结论：等待上游响应超时", "上游响应超时"},
	{"panic: assignment to entry in nil map", "program crashed writing into a dictionary never initialized", "排查结论：向未初始化的 map 写入导致崩溃", "未初始化 map 写入 崩溃"},
	{"npm ERR! code ERESOLVE unable to resolve dependency tree", "the JavaScript package installer hit conflicting peer requirements", "排查结论：依赖树冲突导致安装失败", "安装失败 依赖冲突"},
	{"git@github.com: Permission denied (publickey) while pushing to origin", "the remote rejected our SSH credentials", "排查结论：推送时 SSH 密钥认证失败", "推送 SSH 密钥认证失败"},
	{"429 Too Many Requests: rate limit reached, retry after {n} seconds", "the API throttled us for sending too much", "排查结论：接口限流，请求过多", "接口限流 请求过多"},
	{"ModuleNotFoundError: No module named '{mod}'", "Python could not import a package that is not installed", "排查结论：Python 缺少模块，无法导入", "Python 缺少模块"},
	{"write /var/lib/docker/tmp: no space left on device", "the volume filled up completely", "排查结论：磁盘空间不足", "磁盘空间不足"},
	{"SSE stream ended unexpectedly: unexpected EOF before [DONE]", "the streaming reply was cut off before completion", "排查结论：流式响应提前中断", "流式响应 中断"},
	{"migration 0017 failed: duplicate column name: {col}", "a schema upgrade tried to add a field that already existed", "排查结论：数据库迁移重复添加列失败", "迁移 重复添加列"},
	{"segmentation fault (core dumped) in ./{bin}", "the native binary crashed with an invalid memory access", "排查结论：程序段错误崩溃", "程序段错误"},
}

// update is an attribute whose value changed between two sessions.
type update struct{ Service, Key string }

var updates = []update{
	{"billing-proxy", "listen_port"}, {"trace-collector", "max_retries"}, {"artifact-store", "timeout_seconds"},
	{"review-bot", "default_model"}, {"sync-daemon", "log_level"}, {"index-worker", "batch_size"},
	{"gateway-edge", "rate_limit_rps"}, {"render-farm", "worker_count"}, {"auth-relay", "token_ttl"},
	{"metrics-sink", "flush_interval"},
}

var (
	pkgs    = []string{"session", "toolset", "threadctx", "provider", "window", "jobs", "verify", "workflow", "repository", "knowledge", "cognition", "shell", "skills", "runlock", "safefs"}
	words   = []string{"flush", "pending", "note", "cache", "window", "budget", "probe", "ledger", "cursor", "fence", "anchor", "batch", "replay", "digest", "lease", "quota", "frame", "token", "shard", "route"}
	tables  = []string{"task_states", "session_messages", "cognition_edges", "journal", "eval_results"}
	mods    = []string{"yaml", "requests", "numpy", "torch", "pydantic", "mujoco"}
	bins    = []string{"a.out", "sim", "server", "cobol_run", "gcov_probe"}
	goals   = []string{"Fix the failing integration test in %s", "Add retry handling to the %s client", "Investigate slow startup of the %s service", "Refactor %s storage layer", "Make %s release build reproducible", "Review the %s change for races", "Port %s tests to the new harness", "Diagnose flaky %s benchmark"}
	plans   = []string{"Let me check the current state first.", "Running the tests to see what fails.", "I'll look at the relevant source file.", "Checking the service logs.", "Let me rebuild and rerun.", "Inspecting the configuration.", "Verifying the fix."}
	finals  = []string{"Done. The tests pass now.", "Fixed and verified with the package tests.", "Completed; see the diff for details.", "The change is in place and the build is green."}
	authors = []string{"alice", "bob", "carol", "dave"}
)

// SynthConfig sets the world: Sessions sessions, the first HeldOut families withheld (abstention),
// half of the placed families also stated in Chinese, Cover the chance that a placed English fact is
// also written into its session's final answer (what recall would see).
type SynthConfig struct {
	Seed     uint64
	Sessions int
	HeldOut  int
	Codes    int
	Cover    float64
}

type synthSession struct {
	s     *corpus.Session
	execs [][]string // per exchange: result lines
	asst  []string   // per exchange: assistant text
	cmds  []string
	final []string
}

// Synthetic builds one world and its queries.
func Synthetic(cfg SynthConfig) (*corpus.Corpus, []Query) {
	rng := rand.New(rand.NewPCG(cfg.Seed, cfg.Seed*0x9e3779b97f4a7c15+1))
	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	order := rng.Perm(cfg.Sessions)
	ss := make([]*synthSession, cfg.Sessions)
	for i := range ss {
		pkg := pick(rng, pkgs)
		s := &corpus.Session{ID: fmt.Sprintf("syn-%03d", i), Source: "synthetic"}
		s.Thread.ID = s.ID
		s.Thread.Goal = fmt.Sprintf(pick(rng, goals), pkg)
		s.Thread.Status = "completed"
		s.Thread.UpdatedAt = base.Add(time.Duration(order[i]) * time.Hour)
		ss[i] = &synthSession{s: s, final: []string{pick(rng, finals)}}
		n := 6 + rng.IntN(9)
		for range n {
			cmd, out := noiseExchange(rng, pkg)
			ss[i].cmds = append(ss[i].cmds, cmd)
			ss[i].execs = append(ss[i].execs, out)
			ss[i].asst = append(ss[i].asst, pick(rng, plans))
		}
	}
	placeResult := func(si int, line string) {
		x := ss[si]
		e := rng.IntN(len(x.execs))
		at := rng.IntN(len(x.execs[e]) + 1)
		x.execs[e] = append(x.execs[e][:at], append([]string{line}, x.execs[e][at:]...)...)
	}
	placeAsst := func(si int, text string) {
		x := ss[si]
		e := rng.IntN(len(x.asst))
		x.asst[e] = x.asst[e] + " " + text
	}
	var qs []Query
	add := func(typ, text string, gold []string, latest, atom string) {
		qs = append(qs, Query{ID: fmt.Sprintf("%s-%03d", typ, countType(qs, typ)+1), Type: typ, Text: text, Gold: gold, Latest: latest, Atom: atom})
	}
	free := rng.Perm(cfg.Sessions)
	next := func() int {
		v := free[0]
		free = free[1:]
		return v
	}
	for fi, f := range families {
		ev := fill(f.Evidence, rng)
		if fi < cfg.HeldOut {
			if q := sampleWords(ev, 6, rng); q != "" {
				add(TypeAbstain, q, nil, "", "")
			}
			add(TypeAbstain, f.Para, nil, "", "")
			add(TypeAbstain, f.ZhQuery, nil, "", "")
			continue
		}
		en := next()
		placeResult(en, ev)
		if rng.Float64() < cfg.Cover {
			ss[en].final = append(ss[en].final, "Root cause: "+ev)
		}
		gold := []string{ss[en].s.ID}
		if q := sampleWords(ev, 6, rng); q != "" {
			add(TypeErr, q, gold, "", corpus.Norm(ev))
		}
		add(TypePara, f.Para, gold, "", "")
		if (fi-cfg.HeldOut)%2 == 0 {
			zh := next()
			placeAsst(zh, f.ZhEvidence)
			add(TypeCJK, f.ZhQuery, []string{ss[zh].s.ID, ss[en].s.ID}, "", "")
		} else {
			add(TypeXLing, f.ZhQuery, gold, "", "")
		}
	}
	for _, u := range updates {
		older, newer := next(), next()
		if ss[older].s.Thread.UpdatedAt.After(ss[newer].s.Thread.UpdatedAt) {
			older, newer = newer, older
		}
		oldV, newV := value(u.Key, rng), value(u.Key, rng)
		for newV == oldV {
			newV = value(u.Key, rng)
		}
		placeResult(older, fmt.Sprintf("%s config: %s = %s", u.Service, u.Key, oldV))
		placeResult(newer, fmt.Sprintf("updated %s %s: %s -> %s", u.Service, u.Key, oldV, newV))
		add(TypeUpdate, fmt.Sprintf("current %s of %s", strings.ReplaceAll(u.Key, "_", " "), u.Service), []string{ss[older].s.ID, ss[newer].s.ID}, ss[newer].s.ID, "")
	}
	for range cfg.Codes {
		si := rng.IntN(cfg.Sessions)
		line, query := codeAtom(rng)
		placeResult(si, line)
		add(TypeCode, query, []string{ss[si].s.ID}, "", "")
	}
	var out []*corpus.Session
	for _, x := range ss {
		x.s.Thread.Final = strings.Join(x.final, " ")
		x.s.Msgs, x.s.Seqs = x.messages()
		x.s.Finish()
		out = append(out, x.s)
	}
	c, err := corpus.New(out)
	if err != nil {
		panic(err)
	}
	return c, qs
}

func (x *synthSession) messages() ([]protocol.Message, []int64) {
	msgs := []protocol.Message{{Role: "user", Content: x.s.Thread.Goal}}
	for i := range x.execs {
		id := fmt.Sprintf("call_%d", i)
		args, _ := json.Marshal(map[string]string{"command": x.cmds[i]})
		msgs = append(msgs,
			protocol.Message{Role: "assistant", Content: x.asst[i], ToolCalls: []protocol.ToolCall{{ID: id, Name: "shell", Arguments: args}}},
			protocol.Message{Role: "tool", ToolCallID: id, Name: "shell", Content: strings.Join(x.execs[i], "\n")})
	}
	msgs = append(msgs, protocol.Message{Role: "assistant", Content: x.s.Thread.Final})
	seqs := make([]int64, len(msgs))
	for i := range seqs {
		seqs[i] = int64(i)
	}
	return msgs, seqs
}

func noiseExchange(rng *rand.Rand, pkg string) (string, []string) {
	file := pick(rng, words) + "_" + pick(rng, words) + ".go"
	switch rng.IntN(8) {
	case 0:
		out := []string{}
		for range 2 + rng.IntN(6) {
			out = append(out, fmt.Sprintf("=== RUN   Test%s%s", title(pick(rng, words)), title(pick(rng, words))), "--- PASS")
		}
		return "go test ./internal/" + pkg + "/...", append(out, fmt.Sprintf("ok  \tgithub.com/acme/app/internal/%s\t%d.%03ds", pkg, rng.IntN(3), rng.IntN(1000)))
	case 1:
		return "git status --short", []string{" M internal/" + pkg + "/" + file, "?? internal/" + pkg + "/" + pick(rng, words) + "_test.go"}
	case 2:
		return "curl -s localhost:" + fmt.Sprint(port(rng)) + "/health", []string{`{"status":"ok","uptime":` + fmt.Sprint(rng.IntN(90000)) + `}`}
	case 3:
		return "tail -n 20 logs/" + pkg + ".log", []string{
			fmt.Sprintf("INFO server listening on :%d", port(rng)),
			fmt.Sprintf("INFO connected to 127.0.0.1:%d", port(rng)),
			fmt.Sprintf("DEBUG cache hit key=%08x", rng.Uint32()),
			fmt.Sprintf("INFO migration %04d applied", rng.IntN(30)),
			fmt.Sprintf("WARN slow request %s took %dms", pick(rng, words), 200+rng.IntN(800)),
		}
	case 4:
		return "rg -n " + pick(rng, words) + title(pick(rng, words)) + " internal/" + pkg, []string{
			fmt.Sprintf("internal/%s/%s:%d:\tfunc %s%s() error {", pkg, file, 10+rng.IntN(400), pick(rng, words), title(pick(rng, words))),
			fmt.Sprintf("internal/%s/%s:%d:\t// %s the %s before the %s", pkg, file, 10+rng.IntN(400), pick(rng, words), pick(rng, words), pick(rng, words)),
		}
	case 5:
		return "go build ./...", []string{}
	case 6:
		return "docker ps --format '{{.Names}} {{.Status}}'", []string{pkg + "-db Up 3 hours", pkg + "-api Up 3 hours (healthy)"}
	default:
		return "sed -n 1,40p internal/" + pkg + "/" + file, []string{"package " + pkg, "", "import (", "\t\"context\"", "\t\"fmt\"", ")", "", fmt.Sprintf("// %s keeps the %s %s.", title(pick(rng, words)), pick(rng, words), pick(rng, words))}
	}
}

// codeAtom places an identifier and queries it in another written form.
func codeAtom(rng *rand.Rand) (line, query string) {
	a, b, c := pick(rng, words), pick(rng, words), pick(rng, words)
	switch rng.IntN(5) {
	case 0: // full commit name, queried by its abbreviation
		sha := fmt.Sprintf("%016x%016x%08x", rng.Uint64(), rng.Uint64(), rng.Uint32())
		return "commit " + sha + " (" + a + ": " + b + " " + c + ")", sha[:7]
	case 1: // camelCase symbol, queried in snake_case
		return fmt.Sprintf("internal/%s/%s.go:%d: undefined: %s%s%s", pick(rng, pkgs), a, 10+rng.IntN(500), a, title(b), title(c)), a + "_" + b + "_" + c
	case 2: // path with line, queried as written
		p := fmt.Sprintf("internal/%s/%s_%s.go", pick(rng, pkgs), a, b)
		l := 10 + rng.IntN(500)
		return fmt.Sprintf("%s:%d:%d: %s declared and not used", p, l, 2+rng.IntN(30), c), fmt.Sprintf("%s_%s.go:%d", a, b, l)
	case 3: // error code
		code := fmt.Sprintf("E%04d", rng.IntN(10000))
		return fmt.Sprintf("error[%s]: cannot borrow `%s` as mutable more than once", code, a), code
	default: // flag
		flag := "--" + a + "-" + b
		return "unknown flag: " + flag + " (did you mean --" + c + "?)", flag
	}
}

func fill(s string, rng *rand.Rand) string {
	r := strings.NewReplacer(
		"{port}", fmt.Sprint(port(rng)), "{table}", pick(rng, tables), "{name}", pick(rng, pkgs)+"-worker",
		"{mem}", fmt.Sprint(256*(1+rng.IntN(8))), "{n}", fmt.Sprint(5+rng.IntN(115)), "{mod}", pick(rng, mods),
		"{col}", pick(rng, words)+"_"+pick(rng, words), "{bin}", pick(rng, bins))
	return r.Replace(s)
}

func value(key string, rng *rand.Rand) string {
	switch key {
	case "default_model":
		return pick(rng, []string{"gpt-6.1-mini", "deepseek-v4.1-flash", "claude-opus-5-5", "kimi-k3.1"})
	case "log_level":
		return pick(rng, []string{"debug", "info", "warn", "error"})
	default:
		return fmt.Sprint(1 + rng.IntN(9000))
	}
}

func port(rng *rand.Rand) int { return 1024 + rng.IntN(60000) }

func pick(rng *rand.Rand, xs []string) string { return xs[rng.IntN(len(xs))] }

func title(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
