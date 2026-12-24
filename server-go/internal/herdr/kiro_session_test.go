package herdr

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestKiroTurn(t *testing.T) {
	ev := func(typ string) string { return `{"id":"x","payload":{"type":"` + typ + `"}}` }
	cases := []struct {
		lines []string
		want  string
	}{
		{[]string{ev("user"), ev("turn_start"), ev("assistant"), ev("turn_end"), ev("session_start"), ev("ContextualHookInvoked")}, "done"},
		{[]string{ev("turn_end"), ev("user"), ev("turn_start"), ev("session_metadata")}, "working"},
		{[]string{ev("turn_start"), ev("tool_call"), ev("pending_interaction")}, "working+tool"},
		{[]string{ev("turn_start"), ev("tool_call"), ev("pending_interaction"), ev("interaction_resolved"), ev("ContextualHookInvoked")}, "working"},
		{[]string{ev("session_start")}, "none"},
	}
	for i, c := range cases {
		got := "none"
		if tr := KiroTurn(c.lines); tr != nil {
			got = tr.State
			if tr.ToolPending {
				got += "+tool"
			}
		}
		if got != c.want {
			t.Errorf("case %d: %s, want %s", i, got, c.want)
		}
	}
}

// A Kiro herdr resumed (`--resume-id A`) is on A until its agent server
// locks a session; after `/chat new` that is another one, and the chat follows.
func TestKiroResumedPaneFollowsItsLock(t *testing.T) {
	home := t.TempDir()
	cwd := filepath.Join(home, "w")
	bucket := filepath.Join(home, ".kiro", "sessions", herdrtranscript.KiroBucket(cwd, false))
	const a, b = "sess_5c93621a-b48c-4ed0-9d5a-1ba11be3d3c0", "sess_66ae3fc7-d765-4033-a63e-fc14b732543e"
	lock := func(id, pid string) {
		os.MkdirAll(filepath.Join(bucket, id), 0o755)
		if err := os.WriteFile(filepath.Join(bucket, id, ".lock"), []byte(`{"pid":`+pid+`}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lock(a, "77") // left by the Kiro before herdr restarted
	t.Setenv("KIRO_HOME", "")
	cc := NewCoreClaude(CoreClaudeDeps{Home: home, AskProcesses: func() {}, Now: func() float64 { return 1 }})
	// kiro-cli → bun (the TUI) → node (the agent server)
	ps := &Processes{}
	ps.set(962, ProcessInfo{PPID: 930, Command: "kiro-cli"})
	ps.set(1012, ProcessInfo{PPID: 962, Command: "bun"})
	ps.set(1100, ProcessInfo{PPID: 1012, Command: "node"})
	cc.SetProcesses(ps)
	s := NewCoreSessions(CoreSessionsDeps{Home: home, Claude: cc, Now: func() float64 { return 1 }})
	term := obj("address", "hc:t1", "pid", 930.0, "foreground", obj("pid", 962.0, "cwd", cwd,
		"argv", []any{"kiro-cli", "chat", "--agent-engine=v3", "--resume-id", a}))
	if got := s.kiroSessionOf(term); got != a {
		t.Fatalf("before its server locks one (the trust prompt) = %q, want the resumed %s", got, a)
	}
	os.Remove(filepath.Join(bucket, a, ".lock"))
	lock(b, "1100")
	if got := s.kiroSessionOf(term); got != b {
		t.Fatalf("after /chat new = %q, want the locked %s", got, b)
	}
}

// Kiro CLI tells herdr no session: a local Kiro pane's is the one its folder
// was written to since the pane's Kiro began (kirohistory.go).
func TestKiroPaneGetsItsSessionByFolder(t *testing.T) {
	fenced := map[string]bool{}
	x := &PaneExtras{
		Asleep: NewHerdrSleep(filepath.Join(t.TempDir(), "sleeping.json"), nil),
		KiroSince: func(id string, agent any) float64 {
			fenced[id] = true
			return 5
		},
		KiroSession: func(cwd string, since float64) string {
			if cwd == "/w" && since == 5 {
				return "sess_12fa4572-2304-4d5a-8be7-0e3b2dcc8b89"
			}
			return ""
		},
	}
	session := func(o *jsonx.Object) string {
		v, _ := routeField(o, "agent_session", "value").(string)
		if a, _ := routeField(o, "agent_session", "agent").(string); a != "kiro" {
			return ""
		}
		return v
	}
	if got := session(x.Extras("p1", obj("pane_id", "p1", "agent", "kiro", "cwd", "/w"))); got != "sess_12fa4572-2304-4d5a-8be7-0e3b2dcc8b89" {
		t.Fatalf("a Kiro pane's session = %q", got)
	}
	if got := session(x.Extras("p2", obj("pane_id", "p2", "agent", "kiro", "cwd", "/w", "agent_session", obj("agent", "kiro", "kind", "id", "value", "sess_x")))); got != "" {
		t.Fatalf("a session herdr names was replaced with %q", got)
	}
	x.Extras("p3", obj("pane_id", "p3", "agent", nil, "cwd", "/w"))
	if !fenced["p3"] {
		t.Fatal("a pane without Kiro isn't told to the fence, so its next Kiro keeps an old one")
	}
	x.SharedFolderAgent = func(id, agent, cwd string) bool { return agent == "kiro" }
	if got := session(x.Extras("p1", obj("pane_id", "p1", "agent", "kiro", "cwd", "/w"))); got != "" {
		t.Fatalf("two Kiro panes in a folder: one was given %q", got)
	}
}
