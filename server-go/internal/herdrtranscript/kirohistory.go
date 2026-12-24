package herdrtranscript

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodepath"
)

// Kiro CLI's sessions as a chat.
//
// Kiro CLI (`kiro-cli chat`) keeps each session in
// `~/.kiro/sessions/<bucket>/sess_<uuid>/`, the bucket being the first 16
// hex digits of the SHA-256 of the folder it runs in: `session.json` names
// the folder, the model and the effort, `messages.jsonl` holds the
// session's events, one `{id, timestamp, payload}` per line, only ever
// appended to. The prompts, replies, reasoning and tool calls are read into
// Claude Code's transcript lines, written to a copy the chat follows as it
// follows Claude Code's file (as Grok Build's are, grokhistory.go). Kiro
// tells herdr no session, so a pane's is found by its folder.

// KiroHome is where Kiro CLI keeps its data: $KIRO_HOME when absolute,
// else home/.kiro.
// shortcut: Kiro also ignores a KIRO_HOME that is a root or holds home; add its checks if someone sets one.
func KiroHome(env, home string) string {
	if k := jsonx.TrimJS(env); k != "" && nodepath.IsAbs(k) {
		return k
	}
	return filepath.Join(home, ".kiro")
}

// KiroSessionsDir is the folder of Kiro's session buckets.
func KiroSessionsDir(kiroHome string) string { return filepath.Join(kiroHome, "sessions") }

// KiroCopiesDir is where the copies are written.
func KiroCopiesDir() string { return filepath.Join(nodeTmpdir(), "alma-kiro-history") }

var reKiroSessionID = regexp.MustCompile(`^sess_[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// KiroBucket is the bucket of the sessions Kiro runs in folder: its
// computeWorkspaceHash of that one folder, normalized as its normalizePath
// does (forward slashes, no trailing one, lower case on Windows).
func KiroBucket(folder string, win bool) string {
	p := strings.ReplaceAll(folder, `\`, "/")
	n := path.Clean(p)
	if win && strings.HasPrefix(p, "//") && !strings.HasPrefix(n, "//") {
		n = "/" + n // a UNC path keeps its two slashes
	}
	if win && len(n) == 2 && n[1] == ':' && len(p) > 2 {
		n += "/" // so does a drive's root its one
	}
	if win {
		n = strings.ToLower(n)
	}
	sum := sha256.Sum256([]byte(n))
	return hex.EncodeToString(sum[:])[:16]
}

// KiroSessionDir is the folder of a session, found among all of Kiro's.
func KiroSessionDir(id, sessions string) (string, bool) {
	if !reKiroSessionID.MatchString(id) {
		return "", false
	}
	buckets, err := readdirNames(sessions)
	if err != nil {
		return "", false
	}
	for _, b := range buckets {
		dir := filepath.Join(sessions, b, id)
		if _, err := os.Stat(filepath.Join(dir, "session.json")); err == nil {
			return dir, true
		}
	}
	return "", false
}

// kiroInfo is what a session.json says; ok=false when it can't be read.
func kiroInfo(dir string) (*jsonx.Object, bool) {
	b, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		return nil, false
	}
	v, err := jsonx.Parse([]byte(decode(b)))
	if err != nil {
		return nil, false
	}
	o, ok := v.(*jsonx.Object)
	return o, ok && o != nil
}

// kiroWritten is when a session was last written (ms): its session.json or
// its messages.jsonl, whichever is newer; -1 for neither.
func kiroWritten(dir string) float64 {
	w := -1.0
	for _, f := range []string{"session.json", "messages.jsonl"} {
		if fi, err := os.Stat(filepath.Join(dir, f)); err == nil {
			w = max(w, mtimeMs(fi))
		}
	}
	return w
}

// KiroSessionIn is the session Kiro most recently wrote to in cwd, leaving
// out those last written before since (ms) and a workflow's own sessions
// (they name the one that started them).
func KiroSessionIn(cwd string, since float64, sessions string, win bool) (string, bool) {
	if cwd == "" {
		return "", false
	}
	buckets := []string{KiroBucket(cwd, win)}
	if !win {
		if r, err := filepath.EvalSymlinks(cwd); err == nil && r != "" {
			if b := KiroBucket(r, false); b != buckets[0] {
				buckets = append(buckets, b)
			}
		}
	}
	type cand struct {
		dir, id string
		at      float64
	}
	var cands []cand
	for _, b := range buckets {
		ids, err := readdirNames(filepath.Join(sessions, b))
		if err != nil {
			continue
		}
		for _, id := range ids {
			if !reKiroSessionID.MatchString(id) {
				continue
			}
			dir := filepath.Join(sessions, b, id)
			if at := kiroWritten(dir); at >= 0 && at >= since {
				cands = append(cands, cand{dir, id, at})
			}
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].at > cands[j].at })
	for _, c := range cands {
		if info, ok := kiroInfo(c.dir); ok && jsonx.Truthy(info.Val("rootConversationId")) {
			continue
		}
		return c.id, true
	}
	return "", false
}

// KiroResumeID is the session a `kiro-cli chat` command line resumes
// (`--resume-id <id>`, `--resume-id=<id>`), "" for none.
func KiroResumeID(argv []string) string {
	for i, w := range argv {
		if v, ok := strings.CutPrefix(w, "--resume-id="); ok {
			return kiroID(v)
		}
		if w == "--resume-id" && i+1 < len(argv) {
			return kiroID(argv[i+1])
		}
	}
	return ""
}

func kiroID(v string) string {
	if reKiroSessionID.MatchString(v) {
		return v
	}
	return ""
}

// KiroSessionLockedBy is the session in cwd whose `.lock` (`{"pid":…}`,
// written by Kiro's agent server as it opens the session) names one of
// pids, "" for none.
func KiroSessionLockedBy(cwd, sessions string, pids []int, win bool) string {
	if cwd == "" || len(pids) == 0 {
		return ""
	}
	mine := map[float64]bool{}
	for _, p := range pids {
		mine[float64(p)] = true
	}
	bucket := filepath.Join(sessions, KiroBucket(cwd, win))
	ids, _ := readdirNames(bucket)
	for _, id := range ids {
		if !reKiroSessionID.MatchString(id) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(bucket, id, ".lock"))
		if err != nil {
			continue
		}
		if v, err := jsonx.Parse(b); err == nil {
			if pid, ok := grokObj(v).Val("pid").(float64); ok && mine[pid] {
				return id
			}
		}
	}
	return ""
}

// KiroSessionFor is KiroSessionIn on this OS, looked up again at most every
// two seconds per folder.
func KiroSessionFor(cwd string, since float64, sessions string, now float64) (string, bool) {
	if cwd == "" {
		return "", false
	}
	key := sessions + "\x00" + cwd + "\x00" + jsonx.FormatNumber(since)
	kiroMu.Lock()
	known, ok := kiroInDir.get(key)
	kiroMu.Unlock()
	if ok && now-known.at < 2000 {
		return known.id, known.ok
	}
	id, found := KiroSessionIn(cwd, since, sessions, runtime.GOOS == "windows")
	kiroMu.Lock()
	kiroInDir.set(key, grokFound{at: now, id: id, ok: found})
	kiroInDir.trim()
	kiroMu.Unlock()
	return id, found
}

// KiroTool is a Kiro CLI tool call under the name and input of Claude
// Code's matching tool, an MCP tool (Kiro's tool_call) as
// mcp__server__tool. Keys whose value is undefined are left out.
func KiroTool(name string, a *jsonx.Object) (string, *jsonx.Object) {
	switch name {
	case "execute_bash":
		return "Bash", obj("command", getU(a, "command"), "description", getU(a, "description"), "timeout", orDefault(getU(a, "timeout"), undef), "run_in_background", getU(a, "run_in_background"))
	case "read_file", "read_files":
		return "Read", obj("file_path", getU(a, "path"), "offset", orDefault(getU(a, "offset"), undef), "limit", orDefault(getU(a, "limit"), undef))
	case "fs_write":
		return "Write", obj("file_path", getU(a, "path"), "content", getU(a, "text"))
	case "str_replace":
		return "Edit", obj("file_path", getU(a, "path"), "old_string", orDefault(getU(a, "oldStr"), ""), "new_string", orDefault(getU(a, "newStr"), ""), "replace_all", getU(a, "replace_all"))
	case "grep_search":
		return "Grep", obj("pattern", getU(a, "query"), "glob", orDefault(getU(a, "includePattern"), undef))
	case "file_search":
		return "Glob", obj("pattern", getU(a, "query"))
	case "list_directory":
		return "Bash", obj("command", jsonx.TrimJS("ls "+grokStr(a.Val("path"))))
	case "web_fetch":
		return "WebFetch", obj("url", getU(a, "url"))
	case "remote_web_search":
		return "WebSearch", obj("query", getU(a, "query"))
	case "tool_call":
		// Its tool_id is `tool::<server>::<tool>`, `<server>::<tool>`, or `tool::<a tool of Kiro's own>`.
		args := grokObj(a.Val("arguments"))
		parts := strings.Split(strings.TrimPrefix(grokStr(a.Val("tool_id")), "tool::"), "::")
		if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			return "mcp__" + parts[0] + "__" + parts[1], args
		}
		if len(parts) == 1 && parts[0] != "" && parts[0] != "tool_call" {
			return KiroTool(parts[0], args)
		}
	}
	return name, a
}

// kiroUserBlocks is what the person sent in a user event, nil for those
// Kiro adds itself (a continuation, a steering message's wrapper, a
// background job's notice): the text they typed (displayText when Kiro
// expanded it) and their pictures as Claude Code's image blocks.
func kiroUserBlocks(p *jsonx.Object) []any {
	k := grokObj(grokObj(p.Val("_meta")).Val("kiro"))
	if jsonx.Truthy(k.Val("syntheticUserMessageReason")) || jsonx.Truthy(k.Val("notification")) {
		return nil
	}
	text := grokStr(k.Val("displayText"))
	if jsonx.TrimJS(text) == "" {
		text = grokStr(p.Val("content"))
	}
	var blocks []any
	if jsonx.TrimJS(text) != "" {
		blocks = append(blocks, obj("type", "text", "text", text))
	}
	imgs, _ := p.Val("images").([]any)
	for _, raw := range imgs {
		im := grokObj(raw)
		data, mt := grokStr(im.Val("data")), grokStr(im.Val("mimeType"))
		if data != "" && mt != "" {
			blocks = append(blocks, obj("type", "image", "source", obj("type", "base64", "media_type", mt, "data", data)))
		}
	}
	return blocks
}

var kiroPayloadHead = []byte(`"payload":{"type":"`)

// kiroWanted tells, from its bytes, a line that can't give a chat line
// (hooks, metadata, notes), which make up most of a session.
func kiroWanted(line []byte) bool {
	i := bytes.Index(line, kiroPayloadHead)
	if i < 0 {
		return true // not as Kiro writes it: parsed to make sure
	}
	t := line[i+len(kiroPayloadHead):]
	for _, w := range []string{`user"`, `assistant"`, `tool_call"`, `tool_result"`} {
		if bytes.HasPrefix(t, []byte(w)) {
			return true
		}
	}
	return false
}

// KiroLines is Kiro's events in buf (whole lines) as transcript lines,
// oldest first, for session, run in cwd on model at effort ("" for none).
func KiroLines(buf []byte, session, cwd, model, effort string) []CopyLine {
	out := []CopyLine{}
	lines(buf, func(raw []byte) {
		if len(bytes.TrimSpace(raw)) == 0 || !kiroWanted(raw) {
			return
		}
		v, err := jsonx.Parse(raw)
		if err != nil {
			return
		}
		e := grokObj(v)
		id := grokStr(e.Val("id"))
		if id == "" {
			return
		}
		key := session + ":" + id
		at := orUndef(grokStr(e.Val("timestamp")))
		p := grokObj(e.Val("payload"))
		line := func(typ, k string, message *jsonx.Object) *jsonx.Object {
			return obj("type", typ, "uuid", k, "timestamp", at, "sessionId", session, "cwd", orUndef(cwd), "message", message)
		}
		assistant := func(block *jsonx.Object) {
			l := line("assistant", key, obj("role", "assistant", "model", orUndef(model), "content", []any{block}))
			if effort != "" {
				l.Set("effort", effort)
			}
			out = append(out, CopyLine{Key: key, Line: l})
		}
		switch grokStr(p.Val("type")) {
		case "user":
			if blocks := kiroUserBlocks(p); len(blocks) > 0 {
				out = append(out, CopyLine{Key: key, Line: line("user", key, obj("role", "user", "content", blocks))})
			}
		case "assistant":
			text := grokStr(p.Val("content"))
			if jsonx.TrimJS(text) == "" {
				return
			}
			switch grokStr(p.Val("operationType")) {
			case "Reasoning":
				assistant(obj("type", "thinking", "thinking", text))
			case "Say":
				assistant(obj("type", "text", "text", text))
			case "Summary":
				// The summary a compaction left: the chat says the context was compacted.
				l := line("user", key, obj("role", "user", "content", text))
				l.Set("isCompactSummary", true)
				out = append(out, CopyLine{Key: key, Line: l})
			}
		case "tool_call":
			call := grokStr(p.Val("toolCallId"))
			if call == "" {
				return
			}
			name, input := KiroTool(grokStr(p.Val("toolName")), grokArgs(p.Val("args")))
			assistant(obj("type", "tool_use", "id", call, "name", name, "input", input))
		case "tool_result":
			call := grokStr(p.Val("toolCallId"))
			if call == "" {
				return
			}
			block := obj("type", "tool_result", "tool_use_id", call, "content", grokStr(p.Val("content")))
			if p.Val("success") == false {
				block.Set("is_error", true)
			}
			out = append(out, CopyLine{Key: key, Line: line("user", key, obj("role", "user", "content", []any{block}))})
		}
	})
	return out
}

var (
	// kiroMu holds the caches below, and a copy while it is brought up to
	// date.
	kiroMu    sync.Mutex
	kiroRead  jsMapCache[int64]        // how much of each session's messages.jsonl its copy has, by copy
	kiroSeen  jsMapCache[*copyWritten] // what each copy has, by file
	kiroInDir jsMapCache[grokFound]    // KiroSessionFor's lookups
)

// KiroHistoryCopy is a transcript-shaped copy of a Kiro CLI session,
// brought up to date: the lines of messages.jsonl it has not read yet are
// added at its end (a session with none yet has an empty copy). ok=false
// when Kiro has no such session or the copy can't be written.
func KiroHistoryCopy(id, sessions, dir string) (string, bool) {
	src, ok := KiroSessionDir(id, sessions)
	if !ok || dir == "" {
		return "", false
	}
	kiroMu.Lock()
	defer kiroMu.Unlock()
	file := filepath.Join(dir, id+".jsonl")
	msgs := filepath.Join(src, "messages.jsonl")
	size := int64(0)
	if fi, err := os.Stat(msgs); err == nil {
		size = fi.Size()
	}
	from, had := kiroRead.get(file)
	if had && from == size && exists(file) {
		return file, true
	}
	// A copy not read into before (Alma started again), gone, or one of a
	// file that shrank is made again from the start; syncCopy keeps what it has.
	if !had || size < from || !exists(file) {
		from = 0
	}
	var buf []byte
	if size > from {
		f, err := os.Open(msgs)
		if err != nil {
			return "", false
		}
		buf, err = readAt(f, from, size-from)
		f.Close()
		if err != nil {
			return "", false
		}
		// The line still being written waits for its newline.
		buf = buf[:bytes.LastIndexByte(buf, '\n')+1]
	}
	info, _ := kiroInfo(src)
	if info == nil {
		info = jsonx.NewObject()
	}
	cwd := ""
	if ws, _ := info.Val("workspacePaths").([]any); len(ws) > 0 {
		cwd = grokStr(ws[0])
	}
	model := grokStr(info.Val("modelId"))
	got := KiroLines(buf, id, cwd, model, grokStr(info.Val("effortLevel")))
	if !syncCopy(file, dir, got, &kiroSeen) {
		return "", false
	}
	kiroRead.set(file, from+int64(len(buf)))
	kiroRead.trim()
	return file, true
}
