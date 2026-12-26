package doctor

import (
	"testing"
)

func TestRecommendationOrder(t *testing.T) {
	cases := []struct {
		name   string
		shells []Shell
		want   string
	}{
		{"pwsh wins", []Shell{{ID: "pwsh", Available: true}, {ID: "powershell", Available: true}, {ID: "cmd", Available: true}}, "pwsh"},
		{"git bash before 5.1", []Shell{{ID: "gitbash", Available: true}, {ID: "powershell", Available: true}, {ID: "cmd", Available: true}}, "gitbash"},
		{"5.1 before cmd", []Shell{{ID: "powershell", Available: true}, {ID: "cmd", Available: true}}, "powershell"},
		{"cmd only", []Shell{{ID: "cmd", Available: true}}, "cmd"},
		{"nothing", nil, "direct"},
	}
	for _, c := range cases {
		got, reason := recommend(c.shells)
		if got != c.want {
			t.Errorf("%s: recommend = %s, want %s", c.name, got, c.want)
		}
		if reason == "" {
			t.Errorf("%s: recommendation must carry a reason", c.name)
		}
	}
}

// TestCapabilityFlags pins the capability matrix the contract is built on. If these flip,
// rules/antipatterns.json and snippets/AGENTS.md are wrong too.
func TestCapabilityFlags(t *testing.T) {
	if len(capabilities) != len(order) {
		t.Fatalf("capabilities table (%d) and order (%d) disagree", len(capabilities), len(order))
	}
	if capabilities["powershell"].ChainOps {
		t.Fatal("5.1 must not advertise && support")
	}
	if capabilities["cmd"].SafeArgv || capabilities["powershell"].SafeArgv {
		t.Fatal("neither cmd nor 5.1 preserves embedded quotes when calling native programs")
	}
	if !capabilities["pwsh"].SafeArgv || !capabilities["pwsh"].ChainOps {
		t.Fatal("pwsh 7.3+ must preserve embedded quotes and parse &&")
	}
	for _, id := range []string{"cmd", "powershell", "pwsh"} {
		if capabilities[id].POSIX {
			t.Errorf("%s is not POSIX: emitting bash syntax there is the root of most agent failures", id)
		}
		if capabilities[id].Notes == "" {
			t.Errorf("%s must ship a note explaining its limits", id)
		}
	}
	for _, id := range []string{"gitbash", "wsl"} {
		if !capabilities[id].POSIX {
			t.Errorf("%s must be modelled as POSIX", id)
		}
	}
}

func TestProbeShape(t *testing.T) {
	env := Probe()
	if len(env.Shells) != 5 {
		t.Fatalf("expected cmd, powershell, pwsh, gitbash, wsl models, got %d", len(env.Shells))
	}
	if env.Recommended == "" || env.Reason == "" {
		t.Fatal("probe must always produce a recommendation with a reason")
	}
	seen := map[string]bool{}
	for _, s := range env.Shells {
		if s.ID == "" || s.Notes == "" {
			t.Errorf("shell %+v must have an id and notes", s.ID)
		}
		if seen[s.ID] {
			t.Errorf("duplicate shell %s", s.ID)
		}
		seen[s.ID] = true
	}
	for _, id := range []string{"cmd", "powershell", "pwsh", "gitbash", "wsl"} {
		if !seen[id] {
			t.Errorf("probe missing %s", id)
		}
	}
}

func TestChoosePrefersArgv(t *testing.T) {
	d := Choose(false, 5, "anything\nmultiline")
	if d.Form != "argv" {
		t.Fatalf("without shell features the form must be argv, got %s", d.Form)
	}
	d = Choose(true, 1, "Get-ChildItem | Select-Object -First 1")
	if d.Form != "shell" {
		t.Errorf("short single pipeline should use -Command, got %s", d.Form)
	}
	d = Choose(true, 8, "a\nc\nd")
	if d.Form != "scriptfile" {
		t.Errorf("multi-line payload must become a script file, got %s", d.Form)
	}
	d = Choose(true, 4, "one;two;three;four")
	if d.Form != "scriptfile" {
		t.Errorf(">3 statements must become a script file, got %s", d.Form)
	}
}
