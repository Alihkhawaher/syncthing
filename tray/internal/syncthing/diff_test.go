package syncthing

import (
	"strings"
	"testing"
)

func render(ops []DiffOp) string {
	var b strings.Builder
	for _, op := range ops {
		b.WriteByte(op.Kind)
		b.WriteString(op.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestLineDiff(t *testing.T) {
	cases := []struct{ a, b, want string }{
		{"a\nb\nc", "a\nb\nc", " a\n b\n c\n"},
		{"a\nb\nc", "a\nx\nc", " a\n-b\n+x\n c\n"},
		{"", "x", "+x\n"},
		{"x", "", "-x\n"},
		{"a\nb\nc\nd", "a\nc\nd\ne", " a\n-b\n c\n d\n+e\n"},
		{"a\r\nb\r\n", "a\nb\n", " a\n b\n"},
	}
	for _, c := range cases {
		ops, ok := LineDiff(SplitLines(c.a), SplitLines(c.b))
		if !ok {
			t.Fatalf("%q vs %q: not diffed", c.a, c.b)
		}
		if got := render(ops); got != c.want {
			t.Errorf("%q vs %q:\n got %q\nwant %q", c.a, c.b, got, c.want)
		}
	}
}

func TestLineDiffLineNumbers(t *testing.T) {
	ops, _ := LineDiff(SplitLines("1\n2\n3\n4\n5"), SplitLines("1\n2\nX\n4\n5\n6"))
	for _, op := range ops {
		if op.Kind == '-' && (op.Text != "3" || op.LineA != 3) {
			t.Errorf("bad removed line %+v", op)
		}
		if op.Kind == '+' && op.Text == "X" && op.LineB != 3 {
			t.Errorf("bad added line %+v", op)
		}
		if op.Kind == '+' && op.Text == "6" && op.LineB != 6 {
			t.Errorf("bad added line %+v", op)
		}
	}
}

func TestCollapse(t *testing.T) {
	a := strings.Repeat("same\n", 50) + "old\n" + strings.Repeat("same\n", 50)
	b := strings.Repeat("same\n", 50) + "new\n" + strings.Repeat("same\n", 50)
	ops, _ := LineDiff(SplitLines(a), SplitLines(b))
	c := Collapse(ops, 3)
	if len(c) != 1+3+2+3+1 {
		t.Fatalf("collapsed to %d ops: %s", len(c), render(c))
	}
	if c[0].Kind != '~' || c[0].LineA != 47 {
		t.Errorf("first marker %+v", c[0])
	}
	if r, a := DiffStats(ops); r != 1 || a != 1 {
		t.Errorf("stats %d/%d", r, a)
	}
}

func TestIsText(t *testing.T) {
	if !IsText([]byte("hello\nمرحبا\n")) {
		t.Error("utf-8 text rejected")
	}
	if IsText([]byte{0x50, 0x4b, 0x03, 0x04, 0x00, 0x00}) {
		t.Error("zip accepted")
	}
}
