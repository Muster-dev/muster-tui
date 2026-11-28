package engine

import (
	"reflect"
	"testing"
)

func TestWithAskHelpDetectsServer(t *testing.T) {
	newHelp := "Usage: muster ask [flags] [question]\n       muster ask --server <name> [flags] [question]\n\nFlags:\n  --server <name>   Ask about a fleet server (muster fleet list)\n  --yes, -y         Consent\n"
	oldHelp := "Usage: muster ask [flags] [question]\n\nFlags:\n  --yes, -y         Consent\n  --json            NDJSON events\n"
	if c := (Caps{}).WithAskHelp(newHelp); !c.AskHelpKnown || !c.AskServer {
		t.Fatalf("new help: %+v", c)
	}
	if c := (Caps{AskServer: true}).WithAskHelp(oldHelp); !c.AskHelpKnown || c.AskServer {
		t.Fatalf("old help: %+v", c)
	}
	// A mention in prose isn't a flag
	if c := (Caps{}).WithAskHelp("Flags:\n  --yes   also works with --server later\n"); c.AskServer {
		t.Fatalf("prose matched: %+v", c)
	}
	// Fleet detection keeps the ask caps
	c := (Caps{}).WithAskHelp(newHelp).WithFleetHelp("  logs <server> <svc>\n")
	if !c.AskServer || !c.FleetLogs {
		t.Fatalf("combined: %+v", c)
	}
}

func TestAskArgs(t *testing.T) {
	cases := []struct {
		opt  AskOptions
		want []string
	}{
		{AskOptions{Question: "why?", Consent: true}, []string{"ask", "--json", "--yes", "--", "why?"}},
		{AskOptions{Server: "byricky", Question: "is everything healthy?"},
			[]string{"ask", "--json", "--server", "byricky", "--", "is everything healthy?"}},
		{AskOptions{Server: "byricky", Consent: true, ReadOnly: true},
			[]string{"ask", "--json", "--server", "byricky", "--yes", "--read-only"}},
		// A question that looks like a flag stays after --
		{AskOptions{Server: "s1", Question: "--allow-actions"}, []string{"ask", "--json", "--server", "s1", "--", "--allow-actions"}},
	}
	for _, c := range cases {
		if got := AskArgs(c.opt); !reflect.DeepEqual(got, c.want) {
			t.Errorf("AskArgs(%+v) = %q, want %q", c.opt, got, c.want)
		}
	}
}
