package syncthing

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// DiffOp is one line of a line diff between the current file (A) and the
// conflict copy (B).
type DiffOp struct {
	Kind  byte // ' ' both, '-' only in current, '+' only in conflict copy
	Text  string
	LineA int // 1-based, 0 when not in A
	LineB int // 1-based, 0 when not in B
}

const maxDiffLines = 20000

// IsText guesses whether b is text worth diffing: valid UTF-8 (or UTF-16 with
// a BOM, converted by the caller) without NUL bytes in its first 8 KiB.
func IsText(b []byte) bool {
	head := b
	if len(head) > 8192 {
		head = head[:8192]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return false
	}
	// Allow a cut multi-byte rune at the end of the sample.
	for i := 0; i < 4 && len(head) > 0 && !utf8.Valid(head); i++ {
		head = head[:len(head)-1]
	}
	return utf8.Valid(head)
}

func SplitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// LineDiff is a Myers O(ND) diff. ok is false when the files are too large
// or too different to diff cheaply.
func LineDiff(a, b []string) (ops []DiffOp, ok bool) {
	if len(a) > maxDiffLines || len(b) > maxDiffLines {
		return nil, false
	}
	// Trim the common prefix and suffix first: conflicts usually differ in a
	// few places.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	for i := 0; i < pre; i++ {
		ops = append(ops, DiffOp{Kind: ' ', Text: a[i], LineA: i + 1, LineB: i + 1})
	}
	mid, ok := myers(a[pre:len(a)-suf], b[pre:len(b)-suf], pre)
	if !ok {
		return nil, false
	}
	ops = append(ops, mid...)
	for i := 0; i < suf; i++ {
		ia, ib := len(a)-suf+i, len(b)-suf+i
		ops = append(ops, DiffOp{Kind: ' ', Text: a[ia], LineA: ia + 1, LineB: ib + 1})
	}
	return ops, true
}

func myers(a, b []string, offset int) ([]DiffOp, bool) {
	n, m := len(a), len(b)
	maxD := n + m
	if maxD == 0 {
		return nil, true
	}
	const maxEdits = 4000
	if maxD > maxEdits {
		maxD = maxEdits
	}
	v := make([]int, 2*maxD+2)
	var trace [][]int
	found := false
	for d := 0; d <= maxD && !found; d++ {
		snap := make([]int, len(v))
		copy(snap, v)
		trace = append(trace, snap)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[maxD+k-1] < v[maxD+k+1]) {
				x = v[maxD+k+1]
			} else {
				x = v[maxD+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[maxD+k] = x
			if x >= n && y >= m {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, false
	}
	// Backtrack.
	var rev []DiffOp
	x, y := n, m
	for d := len(trace) - 1; d >= 0; d-- {
		vv := trace[d]
		k := x - y
		var prevK int
		if k == -d || (k != d && vv[maxD+k-1] < vv[maxD+k+1]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := vv[maxD+prevK]
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			rev = append(rev, DiffOp{Kind: ' ', Text: a[x-1], LineA: offset + x, LineB: offset + y})
			x--
			y--
		}
		if d > 0 {
			if x == prevX {
				rev = append(rev, DiffOp{Kind: '+', Text: b[y-1], LineB: offset + y})
			} else {
				rev = append(rev, DiffOp{Kind: '-', Text: a[x-1], LineA: offset + x})
			}
		}
		x, y = prevX, prevY
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev, true
}

// DiffStats counts changed lines.
func DiffStats(ops []DiffOp) (removed, added int) {
	for _, op := range ops {
		switch op.Kind {
		case '-':
			removed++
		case '+':
			added++
		}
	}
	return
}

// Collapse keeps changed lines with `ctx` lines around them and replaces long
// unchanged runs with a single marker (Kind '~', Text = number of lines).
func Collapse(ops []DiffOp, ctx int) []DiffOp {
	keep := make([]bool, len(ops))
	for i, op := range ops {
		if op.Kind != ' ' {
			for j := max(0, i-ctx); j <= min(len(ops)-1, i+ctx); j++ {
				keep[j] = true
			}
		}
	}
	var out []DiffOp
	skipped := 0
	for i, op := range ops {
		if keep[i] {
			if skipped > 0 {
				out = append(out, DiffOp{Kind: '~', LineA: skipped})
				skipped = 0
			}
			out = append(out, op)
		} else {
			skipped++
		}
	}
	if skipped > 0 {
		out = append(out, DiffOp{Kind: '~', LineA: skipped})
	}
	return out
}
