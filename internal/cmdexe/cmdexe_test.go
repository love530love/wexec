package cmdexe

import (
	"strings"
	"testing"
)

func TestCaretEscapeNeutralizesOperators(t *testing.T) {
	got := CaretEscape(`a & b | c > d (e) f^g "h" %i% !j!`)
	for _, op := range []string{"&", "|", ">", "(", ")", "^", `"`, "%", "!"} {
		if !strings.Contains(got, "^"+op) {
			t.Errorf("%s was not caret-escaped: %s", op, got)
		}
	}
	// Every operator is now preceded by a caret, so a top-level scan finds none unescaped.
	if idx := indexUnquoted(got, "&"); idx >= 0 {
		t.Errorf("escaped string still has an unquoted & at %d: %s", idx, got)
	}
}

func TestAnalyzeCmdCQuoteStripping(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		wantStrip bool
	}{
		{"compound with metachar inside", `"dir /b && echo done"`, false},
		{"single quoted program with spaces", `"C:\Program Files\x.exe" /c "a b"`, true},
		{"no leading quote", `dir /b && echo done`, false},
		{"only one pair of quotes", `"dir"`, false},
	}
	for _, c := range cases {
		v := AnalyzeCmdC(c.in)
		if v.WillStrip != c.wantStrip {
			t.Errorf("%s: AnalyzeCmdC(%q).WillStrip = %v, want %v (%s)", c.name, c.in, v.WillStrip, c.wantStrip, v.Reason)
		}
	}
}

func TestAnalyzeCmdCNotes(t *testing.T) {
	v := AnalyzeCmdC(`echo %PATH% & dir ^| more`)
	joined := strings.Join(v.Notes, " | ")
	for _, want := range []string{"%", "!", "^", "unquoted"} {
		if want == "!" {
			if strings.Contains(joined, "!") {
				t.Error("no ! present: should not warn about delayed expansion")
			}
			continue
		}
		if !strings.Contains(joined, want) {
			t.Errorf("expected a note mentioning %q, got %q", want, joined)
		}
	}
}

func TestIndexUnquotedRespectsQuotes(t *testing.T) {
	if i := indexUnquoted(`echo "a && b"`, "&&"); i >= 0 {
		t.Errorf("&& inside quotes reported as unquoted at %d", i)
	}
	if i := indexUnquoted(`echo a "&&" b && c`, "&&"); i != 14 {
		t.Errorf("real && offset = %d, want 14", i)
	}
	if i := indexUnquoted(`echo a ^&& b`, "&&"); i >= 0 {
		t.Errorf("caret-escaped && reported as unquoted at %d", i)
	}
}
