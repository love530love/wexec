package winquote

import (
	"encoding/json"
	"os"
	"testing"
)

type vector struct {
	Argv         []string `json:"argv"`
	List2Cmdline string   `json:"list2cmdline"`
}

type fixture struct {
	Source  string   `json:"source"`
	Vectors []vector `json:"vectors"`
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/list2cmdline.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return f
}

// TestGoldenAgainstCPython checks that for every known argv, our command line parses
// back to the same argv. It also reports where CPython's list2cmdline output does NOT
// round-trip (the newline class of bugs) — those must be failures, not regressions.
func TestGoldenAgainstCPython(t *testing.T) {
	f := loadFixture(t)
	cpythonLossy := 0
	for _, v := range f.Vectors {
		got, err := Quote(v.Argv)
		if err != nil {
			t.Fatalf("Quote(%q): %v", v.Argv, err)
		}
		back, err := Parse(got)
		if err != nil {
			t.Fatalf("Parse(%q): %v", got, err)
		}
		if !eq(back, v.Argv) {
			t.Errorf("round-trip broken\n argv:    %#v\n cmdline: %q\n parsed:  %#v", v.Argv, got, back)
		}
		pyBack, _ := Parse(v.List2Cmdline)
		if !eq(pyBack, v.Argv) {
			cpythonLossy++
		}
	}
	if cpythonLossy == 0 {
		t.Log("note: no lossy list2cmdline vectors found; newline cases expected")
	}
	if cpythonLossy < 2 {
		t.Errorf("expected the fixture to contain known list2cmdline lossy cases (newline args), got %d", cpythonLossy)
	}
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestExactQuoting(t *testing.T) {
	cases := []struct {
		name       string
		in, want   string
		wantUnsafe string
	}{
		{"empty", "", `""`, ""},
		{"plain", "a", "a", ""},
		{"space", "a b", `"a b"`, ""},
		{"quote", `a"b`, `"a\"b"`, ""},
		{"trailing backslash needs no quotes", `a\`, `a\`, ""},
		{"backslash before quote", `a\"b`, `"a\\\"b"`, ""}, // 2n+1 rule: 1 backslash -> 3
		{"newline", "a\nb", "\"a\nb\"", ""},
		{"path with spaces", `C:\Program Files\x`, `"C:\Program Files\x"`, ""},
		{"cmd metachar", "a&b", `"a&b"`, ""},
		{"percent", "%PATH%", "%PATH%", "%%"}, // two unfixable chars: quoting cannot help
	}
	for _, c := range cases {
		got, unsafe := QuoteArg(c.in)
		if got != c.want {
			t.Errorf("%s: QuoteArg(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
		if unsafe != c.wantUnsafe {
			t.Errorf("%s: Unsafe(%q) = %q, want %q", c.name, c.in, unsafe, c.wantUnsafe)
		}
		// Quoting must always be reversible.
		if back, err := Parse(got); err != nil || len(back) != 1 || back[0] != c.in {
			t.Errorf("%s: Parse(Quote(%q)) = %#v, err %v", c.name, c.in, back, err)
		}
	}
}

func TestEmptyArgvRejected(t *testing.T) {
	if _, err := Quote(nil); err == nil {
		t.Fatal("expected error for empty argv")
	}
}

func TestParseDocumentedExamples(t *testing.T) {
	// Rules from the CommandLineToArgvW remarks:
	//   2n   backslashes + "  ->  n backslashes, toggles in-quotes mode
	//   2n+1 backslashes + "  ->  n backslashes + literal ", no toggle
	//   n    backslashes      ->  n backslashes
	cases := []struct {
		in   string
		want []string
	}{
		{`a\"b`, []string{`a"b`}},           // odd run: quote becomes literal
		{`a\\"b`, []string{`a\b`}},          // even run: toggles quoting, one token
		{`a\\\"b`, []string{`a\"b`}},        // 3 backslashes -> 1 + literal quote
		{`"a b"`, []string{"a b"}},          // quoted whitespace
		{`""`, []string{""}},                // explicit empty argument
		{`"a""b"`, []string{"ab"}},          // adjacent quoted runs splice together
		{`a""b`, []string{"ab"}},            // empty quotes do not split the token
		{`a b  c`, []string{"a", "b", "c"}}, // runs of whitespace collapse
		{`a\ b`, []string{`a\`, "b"}},       // backslash is not an escape outside quotes
		{`"C:\Program Files\x.exe" /c`, []string{`C:\Program Files\x.exe`, "/c"}},
		{`git commit -m "fix: \"x\" & y"`, []string{"git", "commit", "-m", `fix: "x" & y`}},
	}
	for _, c := range cases {
		got, err := Parse(c.in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.in, err)
		}
		if !eq(got, c.want) {
			t.Errorf("Parse(%q) = %#v, want %#v", c.in, got, c.want)
		}
	}
}

func TestRandomRoundTrip(t *testing.T) {
	state := uint64(0x1234567890abcdef)
	next := func(n int) int {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		return int(state % uint64(n))
	}
	for i := 0; i < 20000; i++ {
		argv := RandomArgv(uint64(i), 4, 8, next)
		if err := RoundTrip(argv); err != nil {
			t.Fatalf("iter %d: %v", i, err)
		}
	}
}
