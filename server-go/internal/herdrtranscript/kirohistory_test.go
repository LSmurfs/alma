package herdrtranscript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKiroBucketIsKirosWorkspaceHash(t *testing.T) {
	// A bucket name Kiro CLI 3.14 wrote for that folder.
	if got := KiroBucket("/tmp/kiro-acp-ws-test", false); got != "82d2db79d1438e2e" {
		t.Fatalf("KiroBucket = %q", got)
	}
	if KiroBucket("/tmp/kiro-acp-ws-test/", false) != KiroBucket("/tmp//kiro-acp-ws-test", false) {
		t.Fatal("a trailing or doubled slash changed the bucket")
	}
	if KiroBucket(`C:\Users\A\proj`, true) != KiroBucket("c:/users/a/proj", true) {
		t.Fatal("a Windows folder's case or slashes changed the bucket")
	}
}

func TestKiroPaneSessionFromItsProcess(t *testing.T) {
	id := "sess_5c93621a-b48c-4ed0-9d5a-1ba11be3d3c0"
	for _, argv := range [][]string{
		{"kiro-cli", "chat", "--agent-engine=v3", "--resume-id", id},
		{"kiro-cli", "chat", "--resume-id=" + id},
	} {
		if got := KiroResumeID(argv); got != id {
			t.Fatalf("KiroResumeID(%q) = %q", argv, got)
		}
	}
	if got := KiroResumeID([]string{"kiro-cli", "chat", "--resume-id", "../x"}); got != "" {
		t.Fatalf("a bad id was taken: %q", got)
	}

	tmp := t.TempDir()
	sessions := filepath.Join(tmp, "sessions")
	cwd := filepath.Join(tmp, "proj")
	mine := writeKiroSession(t, sessions, cwd, "sess_aee561b5-58f2-4958-9b73-26bfc5f4d42f", `{}`, "")
	other := writeKiroSession(t, sessions, cwd, "sess_d785c0a7-d047-42a4-910e-05a45e56859d", `{}`, "")
	if err := os.WriteFile(filepath.Join(mine, ".lock"), []byte(`{"pid":78249,"started_at":"2026-12-23T13:16:28.471Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, ".lock"), []byte(`{"pid":37316,"started_at":"2026-12-17T15:27:35.841Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// kiro-cli, its runtime, the agent server holding the lock.
	if got := KiroSessionLockedBy(cwd, sessions, []int{78179, 78230, 78249}, false); got != filepath.Base(mine) {
		t.Fatalf("KiroSessionLockedBy = %q", got)
	}
	if got := KiroSessionLockedBy(cwd, sessions, []int{1, 2}, false); got != "" {
		t.Fatalf("a lock of another process was taken: %q", got)
	}
}

func TestKiroToolCallOfItsOwnTool(t *testing.T) {
	name, input := KiroTool("tool_call", obj("tool_id", "tool::remote_web_search", "arguments", obj("query", "kiro cli")))
	if name != "WebSearch" || input.Val("query") != "kiro cli" {
		t.Fatalf("tool::remote_web_search = %q %v", name, input)
	}
	if name, _ := KiroTool("tool_call", obj("tool_id", "tool::tool_call")); name != "tool_call" {
		t.Fatalf("tool::tool_call = %q", name)
	}
}

func writeKiroSession(t *testing.T, sessions, cwd, id, info, msgs string) string {
	t.Helper()
	dir := filepath.Join(sessions, KiroBucket(cwd, false), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(info), 0o644); err != nil {
		t.Fatal(err)
	}
	if msgs != "" {
		if err := os.WriteFile(filepath.Join(dir, "messages.jsonl"), []byte(msgs), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestKiroSessionReadsAsAChat(t *testing.T) {
	tmp := t.TempDir()
	cwd := filepath.Join(tmp, "proj")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	sessions := filepath.Join(tmp, "sessions")
	id := "sess_12fa4572-2304-4d5a-8be7-0e3b2dcc8b89"
	ev := func(id, payload string) string {
		return `{"id":"` + id + `","timestamp":"2026-12-24T10:00:00.000Z","payload":` + payload + "}\n"
	}
	msgs := ev("h1", `{"type":"ContextualHookInvoked","name":"x"}`) +
		ev("n1", `{"type":"agent_note","content":"<session_context>\nmodel</session_context>"}`) +
		ev("u1", `{"type":"user","content":"fix the bug","documents":[],"images":[],"_meta":{"kiro":{"userMessageTag":"prompt_1"}}}`) +
		ev("u2", `{"type":"user","content":"[JOB NOTIFICATION]\n\ndone","_meta":{"kiro":{"notification":{"kind":"job"}}}}`) +
		ev("u3", `{"type":"user","content":"and add a test, expanded","source":"steer","_meta":{"kiro":{"displayText":"and add a test"}}}`) +
		ev("u4", `{"type":"user","content":"[LIVE STEERING - New message from user]","_meta":{"kiro":{"syntheticUserMessageReason":"steering-injection"}}}`) +
		ev("a1", `{"type":"assistant","content":"Looking at the test first.","operationType":"Reasoning","reasoningModelId":"qdev::claude-opus-5.5"}`) +
		ev("c1", `{"type":"tool_call","toolCallId":"toolu_1","toolName":"execute_bash","args":{"command":"go test ./...","description":"Run the tests","timeout":null},"status":"pending"}`) +
		ev("pi1", `{"type":"pending_interaction","interactionType":"tool_approval","toolCallId":"run_command_toolu_1"}`) +
		ev("r1", `{"type":"tool_result","toolCallId":"toolu_1","content":"Output:\nok\n\nExit Code: 0","success":true,"status":"completed"}`) +
		ev("c2", `{"type":"tool_call","toolCallId":"toolu_2","toolName":"str_replace","args":{"path":"a.go","oldStr":"x","newStr":"y"},"status":"pending"}`) +
		ev("r2", `{"type":"tool_result","toolCallId":"toolu_2","content":"no match for oldStr","success":false,"status":"failed"}`) +
		ev("c3", `{"type":"tool_call","toolCallId":"toolu_3","toolName":"tool_call","args":{"tool_id":"tool::codegraph::codegraph_explore","arguments":{"query":"Bucket"}},"status":"pending"}`) +
		ev("s1", `{"type":"assistant","content":"Done: the test passes.","operationType":"Say"}`) +
		`{"id":"s2","timestamp":"2026-12-24T10:01:00.000Z","payload":{"type":"assistant","content":"Still wri`
	info := `{"id":"` + id + `","title":"New Session","workspacePaths":["` + cwd + `"],"modelId":"claude-opus-5.5","effortLevel":"high"}`
	writeKiroSession(t, sessions, cwd, id, info, msgs)

	// A workflow's own session, written later in the same folder, isn't the pane's.
	child := "sess_856ee75a-40b9-43d6-9c3a-2b7e7d1d9e10"
	childDir := writeKiroSession(t, sessions, cwd, child, `{"id":"`+child+`","rootConversationId":"`+id+`","workspacePaths":["`+cwd+`"]}`, ev("x1", `{"type":"user","content":"## Objective"}`))
	later := time.Now().Add(time.Minute)
	for _, f := range []string{"session.json", "messages.jsonl"} {
		if err := os.Chtimes(filepath.Join(childDir, f), later, later); err != nil {
			t.Fatal(err)
		}
	}

	if got, ok := KiroSessionIn(cwd, 0, sessions, false); !ok || got != id {
		t.Fatalf("KiroSessionIn = (%q, %v), want %q", got, ok, id)
	}
	if got, ok := KiroSessionIn(cwd, float64(later.Add(time.Hour).UnixMilli()), sessions, false); ok {
		t.Fatalf("a session last written before the fence was found: %q", got)
	}
	if _, ok := KiroHistoryCopy("../"+id, sessions, filepath.Join(tmp, "copies")); ok {
		t.Fatal("a session id with a path in it was read")
	}

	copies := filepath.Join(tmp, "copies")
	file, ok := KiroHistoryCopy(id, sessions, copies)
	if !ok {
		t.Fatal("KiroHistoryCopy failed")
	}
	tr := &Transcript{Path: file, Format: Kiro}
	page, err := tr.ReadBefore(-1, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range page.Items {
		s := it.Kind + ":" + it.Text
		if it.Tool != nil {
			s = it.Kind + ":" + it.Tool.Name()
			if it.Tool.Done() {
				s += ":done"
			}
			if it.Tool.IsError() {
				s += ":error"
			}
		}
		got = append(got, s)
	}
	want := []string{
		"user:fix the bug",
		"user:and add a test",
		"thinking:Looking at the test first.",
		"tool:Bash:done",
		"tool:Edit:done:error",
		"tool:mcp__codegraph__codegraph_explore",
		"assistant:Done: the test passes.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("items:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if cmd := page.Items[3].Tool.Command(); cmd != "go test ./..." {
		t.Fatalf("Bash command = %q", cmd)
	}

	s, err := tr.AgentSettings()
	if err != nil {
		t.Fatal(err)
	}
	if s.Model == nil || *s.Model != "claude-opus-5.5" || s.Effort == nil || *s.Effort != "high" || s.Cwd == nil || *s.Cwd != cwd {
		t.Fatalf("settings = model %v effort %v cwd %v", s.Model, s.Effort, s.Cwd)
	}

	// The line being written goes in once it is whole, and nothing twice.
	before, _ := os.ReadFile(file)
	f, err := os.OpenFile(filepath.Join(sessions, KiroBucket(cwd, false), id, "messages.jsonl"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`ting.","operationType":"Say"}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, ok := KiroHistoryCopy(id, sessions, copies); !ok {
		t.Fatal("KiroHistoryCopy failed on the second read")
	}
	after, _ := os.ReadFile(file)
	if !strings.HasPrefix(string(after), string(before)) || strings.Count(string(after), "Still writing.") != 1 || strings.Count(string(after), "Done: the test passes.") != 1 {
		t.Fatalf("copy after the append:\n%s", after)
	}
}
