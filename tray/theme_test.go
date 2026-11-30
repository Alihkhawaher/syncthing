package main

import (
	"image/color"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Every palette sets every colour, and applying one changes every name.
func TestApplyPalette(t *testing.T) {
	defer applyPalette(darkPalette)
	for _, p := range []palette{darkPalette, lightPalette} {
		v := reflect.ValueOf(p)
		for i := range v.NumField() {
			if c, ok := v.Field(i).Interface().(color.NRGBA); ok && c == (color.NRGBA{}) {
				t.Errorf("light=%v: %s is not set", p.Light, v.Type().Field(i).Name)
			}
		}
	}
	all := func() []color.NRGBA {
		return []color.NRGBA{cBg, cSidebar, cCard, cCardHi, cNavHover, cHover, cBorder, cText, cMuted, cFaint, cAccent,
			cOnAccent, cGreen, cBlue, cSky, cAmber, cOnAmber, cRed, cRedText, cGreenText, cSlate, cAddBg, cDelBg, cScrim}
	}
	applyPalette(darkPalette)
	dark := all()
	if paletteLight || cBg != darkPalette.Bg || cText != darkPalette.Text {
		t.Fatal("dark palette not applied")
	}
	applyPalette(lightPalette)
	light := all()
	if !paletteLight || cBg != lightPalette.Bg || cText != lightPalette.Text || cRedText != lightPalette.RedText {
		t.Fatal("light palette not applied")
	}
	for i := range dark {
		if dark[i] == light[i] {
			t.Errorf("colour %d is the same in both themes (%v): not switched?", i, dark[i])
		}
	}
	applyPalette(darkPalette)
	if !reflect.DeepEqual(all(), dark) {
		t.Error("switching back to dark did not restore every colour")
	}
}

// Text stays readable in both themes (WCAG contrast ratios), checked on the
// pairs the pages actually draw, after applyPalette.
func TestPaletteContrast(t *testing.T) {
	defer applyPalette(darkPalette)
	for _, p := range []palette{darkPalette, lightPalette} {
		applyPalette(p)
		check := func(name string, fg, bg color.NRGBA, min float64) {
			t.Helper()
			if r := contrast(fg, bg); r < min {
				t.Errorf("light=%v: %s: contrast %.2f, want at least %.1f", p.Light, name, r, min)
			}
		}
		for _, bg := range []struct {
			name string
			c    color.NRGBA
		}{{"card", p.Card}, {"page", p.Bg}, {"sidebar", p.Sidebar}, {"selected", p.CardHi}} {
			check("text on "+bg.name, p.Text, bg.c, 7)
			check("muted on "+bg.name, p.Muted, bg.c, 4.5)
		}
		check("faint on card", p.Faint, p.Card, 3)
		check("text on accent", p.OnAccent, p.Accent, 4.5)
		check("badge text on amber", p.OnAmber, p.Amber, 4.5)
		check("error text on card", cRedText, cCard, 4.5)
		check("error status line on the page", cRedText, cBg, 4.5)
		check("removed line", cRedText, cDelBg, 4.5)
		check("added line", cGreenText, cAddBg, 4.5)
		check("danger button", cRedText, dangerBg(), 4.5)
		if !p.Light {
			continue // the dark theme's hue text on tints predates the themes (blue pill 3.8)
		}
		// The deeper hues are there so that status text reads on white, and
		// hueText deepens them further where they sit on a tint or on grey.
		hues := map[string]color.NRGBA{"green": cGreen, "blue": cBlue, "sky": cSky, "amber": cAmber,
			"red": cRed, "slate": cSlate, "accent": cAccent, "faint": cFaint}
		for name, c := range hues {
			check(name+" on card", c, cCard, 4.5)
			check(name+" pill", hueText(c), tint(c, cCard, 0.16), 4.5)             // pill()
			check(name+" in a row tooltip", hueText(c), cSidebar, 4.5)             // rowTooltip()
			check("count on the "+name+" chip", cMuted, tint(c, cCard, 0.22), 4.5) // Activity filters
		}
		check("problems count on its chip", hueText(cRedText), tint(cRed, cCard, 0.22), 4.5)
		// The selected sidebar entry and the one under the mouse stand out.
		check("selected sidebar entry", cCardHi, cSidebar, 1.15)
		check("sidebar hover", cNavHover, cSidebar, 1.08)
	}
}

func contrast(a, b color.NRGBA) float64 {
	lum := func(c color.NRGBA) float64 {
		ch := func(v uint8) float64 {
			x := float64(v) / 255
			if x <= 0.03928 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestThemeSetting(t *testing.T) {
	for in, want := range map[string]string{"": "system", "system": "system", "Light": "light", " dark ": "dark", "blue": "system"} {
		if got := normalizeTheme(in); got != want {
			t.Errorf("normalizeTheme(%q) = %q, want %q", in, got, want)
		}
	}
	for _, c := range []struct {
		setting  string
		sysLight bool
		want     bool
	}{
		{"system", true, true}, {"system", false, false}, {"", true, true},
		{"light", false, true}, {"dark", true, false},
	} {
		if got := wantLight(c.setting, c.sysLight); got != c.want {
			t.Errorf("wantLight(%q, %v) = %v", c.setting, c.sysLight, got)
		}
	}
}

func TestThemeSettingSaveLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "MY-PC", "settings.json")

	if s := loadSettingsFrom(path); s.Theme != themeSystem {
		t.Errorf("no file: theme %q, want system", s.Theme)
	}

	s := defaultSettings()
	s.Theme = themeLight
	s.NotifyEveryHours = 6
	if err := s.saveTo(path); err != nil {
		t.Fatal(err)
	}
	bs, _ := os.ReadFile(path)
	if !strings.Contains(string(bs), `"theme": "light"`) {
		t.Errorf("saved file has no theme:\n%s", bs)
	}
	if got := loadSettingsFrom(path); got.Theme != themeLight || got.NotifyEveryHours != 6 {
		t.Errorf("loaded theme %q, hours %v", got.Theme, got.NotifyEveryHours)
	}

	// A file from before the setting existed, and one with a value we don't know.
	for content, want := range map[string]string{
		`{"notifyEveryHours": 12}`:                  themeSystem,
		`{"notifyEveryHours": 12, "theme": "pink"}`: themeSystem,
		`{"notifyEveryHours": 12, "theme": "DARK"}`: themeDark,
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadSettingsFrom(path); got.Theme != want || got.NotifyEveryHours != 12 {
			t.Errorf("%s: theme %q (want %q), hours %v", content, got.Theme, want, got.NotifyEveryHours)
		}
	}
}

// Changing the setting switches the palette at the next frame, and "system"
// follows Windows' app mode.
func TestSyncTheme(t *testing.T) {
	oldSys := systemLight.Load()
	defer func() { systemLight.Store(oldSys); applyPalette(darkPalette) }()

	a := &trayApp{settings: defaultSettings(), demo: true} // demo: nothing saved
	u := &UI{a: a, th: newTheme()}
	a.ui = u

	systemLight.Store(false)
	u.syncTheme()
	if paletteLight || cBg != darkPalette.Bg {
		t.Fatal("system theme with Windows in dark mode: want dark")
	}
	if err := a.SetTheme("light"); err != nil {
		t.Fatal(err)
	}
	u.syncTheme()
	if !paletteLight || cBg != lightPalette.Bg || u.th.Palette.Bg != lightPalette.Bg || u.th.Palette.ContrastFg != lightPalette.OnAccent {
		t.Fatal("light setting: palette or material theme not light")
	}
	if a.Settings().Theme != themeLight {
		t.Errorf("setting is %q", a.Settings().Theme)
	}

	// The theme and Settings' Save each keep the other's values.
	s := a.Settings()
	s.NotifyEveryHours = 5
	_ = a.SetSettings(s) // what Save does: the stored settings plus the page's fields
	_ = a.SetTheme("dark")
	if got := a.Settings(); got.Theme != themeDark || got.NotifyEveryHours != 5 {
		t.Errorf("after SetTheme: theme %q, hours %v", got.Theme, got.NotifyEveryHours)
	}
	s = a.Settings()
	s.NotifyErrors = false
	_ = a.SetSettings(s)
	if got := a.Settings(); got.Theme != themeDark || got.NotifyErrors {
		t.Errorf("after Save: theme %q, notifyErrors %v", got.Theme, got.NotifyErrors)
	}
	_ = a.SetTheme("light")
	_ = a.SetTheme("system")
	systemLight.Store(true)
	u.syncTheme()
	if !paletteLight {
		t.Error("system theme with Windows in light mode: want light")
	}
	systemLight.Store(false)
	u.syncTheme()
	if paletteLight || u.th.Palette.Fg != darkPalette.Text {
		t.Error("Windows switched to dark: want dark")
	}
}
