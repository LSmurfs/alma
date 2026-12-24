package herdr

import "testing"

// A Kiro CLI pane opens as a chat, read from its messages.jsonl (server-go
// herdrtranscript/kirohistory.go); its slash commands stay on its terminal,
// and Alma can't restart it.
func TestKiroPaneOpensAsChat(t *testing.T) {
	p := Pane{Agent: "kiro", SessionAgent: "kiro", SessionKind: "id", SessionID: "sess_12fa4572-2304-4d5a-8be7-0e3b2dcc8b89"}
	c := ChatPane{Agent: "kiro", SessionAgent: "kiro", SessionKind: "id", SessionID: p.SessionID}
	if !PaneHasChat(p) || !c.HasChat() {
		t.Error("a Kiro pane with its session shows no chat")
	}
	if !PaneOpensAsChat(Pane{Agent: "kiro"}) || !(ChatPane{Agent: "kiro"}).OpensAsChat() {
		t.Error("a new Kiro pane opens as its terminal")
	}
	if PaneCanRestart(p) || c.CanRestart() {
		t.Error("Kiro offers Restart")
	}
	if !(ChatPane{Agent: "kiro"}).CommandShowsOnScreen("/model") {
		t.Error("a Kiro slash command is sent as a chat message")
	}
	if got := PaneAgentName(Pane{Agent: "kiro"}); got != "Kiro" {
		t.Errorf("PaneAgentName = %q", got)
	}
}
