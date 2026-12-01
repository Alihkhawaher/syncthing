package syncthing

import (
	"encoding/base32"
	"fmt"
	"strings"
)

// Device IDs, as Syncthing writes and checks them (lib/protocol/deviceid.go,
// luhn.go): 32 bytes in base32 (52 letters A-Z and digits 2-7), split into
// four parts of 13 with a check letter after each (56), shown in eight groups
// of seven joined by dashes. The tray has its own copy so it can say what is
// wrong while the user types, instead of only "invalid".

const deviceIDChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

// IDCheck is the result of checking a typed or pasted device ID.
type IDCheck struct {
	ID    string // canonical form (with check letters and dashes) when OK
	OK    bool
	Empty bool
	Msg   string // what is wrong, in plain words; empty when OK or Empty
	Typed int    // letters typed so far (without dashes and spaces)
}

// NormalizeIDText does what Syncthing does before parsing: drops padding,
// dashes and spaces (here all white space, for pasted text), upper-cases,
// and reads 0, 1 and 8 as O, I and B, which a person easily mistypes.
func NormalizeIDText(s string) string {
	s = strings.ToUpper(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '-' || r == '=' || r == ' ' || r == '\t' || r == '\n' || r == '\r':
			continue
		case r == '0':
			r = 'O'
		case r == '1':
			r = 'I'
		case r == '8':
			r = 'B'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// CheckDeviceID validates s the way Syncthing will, and explains a problem.
func CheckDeviceID(s string) IDCheck {
	id := NormalizeIDText(s)
	res := IDCheck{Typed: len([]rune(id))}
	if id == "" {
		res.Empty = true
		return res
	}
	for i, r := range id {
		if !strings.ContainsRune(deviceIDChars, r) {
			res.Msg = fmt.Sprintf("%q can't be in a device ID (only letters A-Z and digits 2-7). Position %d.", r, i+1)
			if r == '9' {
				res.Msg = fmt.Sprintf("9 can't be in a device ID (only letters A-Z and digits 2-7). Position %d.", i+1)
			}
			return res
		}
	}
	switch n := len(id); {
	case n < 52:
		res.Msg = fmt.Sprintf("Too short: %d of 56 characters.", n)
		return res
	case n == 52:
		// Old style, without check letters: Syncthing still accepts it.
	case n < 56:
		res.Msg = fmt.Sprintf("Too short: %d of 56 characters.", n)
		return res
	case n > 56:
		res.Msg = fmt.Sprintf("Too long: %d characters, a device ID has 56.", n)
		return res
	default:
		var plain strings.Builder
		for i := range 4 {
			part := id[i*14 : i*14+13]
			want, _ := luhn32(part)
			if got := id[i*14+13]; got != want {
				res.Msg = fmt.Sprintf("A letter is wrong in group %d or %d (check letter %c should be %c). Compare it with the other device again.",
					2*i+1, 2*i+2, got, want)
				return res
			}
			plain.WriteString(part)
		}
		id = plain.String()
	}
	raw, err := base32.StdEncoding.DecodeString(id + "====")
	if err != nil || len(raw) != 32 {
		res.Msg = "This is not a device ID."
		return res
	}
	res.ID, res.OK = FormatDeviceID(raw), true
	return res
}

// FormatDeviceID turns the 32 bytes of an ID into its canonical text.
func FormatDeviceID(raw []byte) string {
	s := strings.TrimRight(base32.StdEncoding.EncodeToString(raw), "=")
	var withCheck strings.Builder
	for i := range 4 {
		part := s[i*13 : (i+1)*13]
		c, _ := luhn32(part)
		withCheck.WriteString(part)
		withCheck.WriteByte(c)
	}
	return chunkID(withCheck.String())
}

func chunkID(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i += 7 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(s[i:min(len(s), i+7)])
	}
	return b.String()
}

// luhn32 is Syncthing's check letter for a group (not the real Luhn).
func luhn32(s string) (byte, bool) {
	factor, sum := 1, 0
	for i := range len(s) {
		cp := strings.IndexByte(deviceIDChars, s[i])
		if cp < 0 {
			return 0, false
		}
		addend := factor * cp
		if factor == 2 {
			factor = 1
		} else {
			factor = 2
		}
		sum += addend/32 + addend%32
	}
	return deviceIDChars[(32-sum%32)%32], true
}

// SameDevice compares two IDs in any accepted spelling.
func SameDevice(a, b string) bool {
	ca, cb := CheckDeviceID(a), CheckDeviceID(b)
	if ca.OK && cb.OK {
		return ca.ID == cb.ID
	}
	return NormalizeIDText(a) == NormalizeIDText(b)
}

// ShortID is the first group, as Syncthing shows it.
func ShortID(id string) string {
	if i := strings.IndexByte(id, '-'); i > 0 {
		return id[:i]
	}
	return id[:min(len(id), 7)]
}

// IDLines splits a canonical ID into two lines of four groups, the way it
// is easiest to read out.
func IDLines(id string) (string, string) {
	g := strings.Split(id, "-")
	if len(g) != 8 {
		return id, ""
	}
	return strings.Join(g[:4], "-"), strings.Join(g[4:], "-")
}
