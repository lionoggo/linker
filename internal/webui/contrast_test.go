package webui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The accent colours in web/src/index.css must keep WCAG AA contrast
// (docs/appearance.md has the table this test prints with -v):
//   - 4.5:1 for normal text: light text (--bg) on an accent button, accent
//     text on the panel and on the page, --accent2 text on the panel, the
//     page and an accent tint (bg-accent/15);
//   - 3:1 for the focus ring (rgb(var(--accent) / a)) against the panel
//     and the page.
// Edit the colours freely; this test says when a pair falls short.

type rgb [3]float64

func lin(c float64) float64 {
	c /= 255
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func lum(c rgb) float64 { return 0.2126*lin(c[0]) + 0.7152*lin(c[1]) + 0.0722*lin(c[2]) }

func ratio(a, b rgb) float64 {
	x, y := lum(a), lum(b)
	if x < y {
		x, y = y, x
	}
	return (x + 0.05) / (y + 0.05)
}

// over is fg at alpha over bg.
func over(fg, bg rgb, alpha float64) rgb {
	var out rgb
	for i := range out {
		out[i] = alpha*fg[i] + (1-alpha)*bg[i]
	}
	return out
}

// cssBlock returns the declarations of the first rule whose selector is sel.
func cssBlock(t *testing.T, css, sel string) map[string]string {
	t.Helper()
	i := strings.Index(css, sel+" {")
	if i < 0 {
		t.Fatalf("index.css: no rule %q", sel)
	}
	body := css[i+len(sel)+2:]
	body = body[:strings.Index(body, "}")]
	body = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(body, "")
	out := map[string]string{}
	for _, d := range strings.Split(body, ";") {
		if k, v, ok := strings.Cut(d, ":"); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

func parseRGB(t *testing.T, v string, vars map[string]string) rgb {
	t.Helper()
	if strings.HasPrefix(v, "var(") {
		return parseRGB(t, vars[strings.TrimSuffix(strings.TrimPrefix(v, "var("), ")")], vars)
	}
	f := strings.Fields(v)
	if len(f) != 3 {
		t.Fatalf("index.css: colour %q is not \"r g b\"", v)
	}
	var c rgb
	for i, s := range f {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatalf("index.css: colour %q: %v", v, err)
		}
		c[i] = float64(n)
	}
	return c
}

type contrastRow struct {
	accent, theme string
	// Normal text (4.5:1).
	button, hover, onPanel, onBg, inkPanel, inkBg, inkTint, accent2Panel, accent2Bg float64
	// For reference: text-accent on a tint, which the UI does not use.
	tintText float64
	// The focus ring (3:1).
	ringPanel, ringBg float64
}

func contrastRows(t *testing.T) ([]contrastRow, float64) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "index.css"))
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	ring := regexp.MustCompile(`:focus-visible \{\s*outline: 2px solid rgb\(var\(--accent\)(?: / ([0-9.]+))?\);`).FindStringSubmatch(css)
	if ring == nil {
		t.Fatal("index.css: no :focus-visible outline in rgb(var(--accent) / a)")
	}
	alpha := 1.0
	if ring[1] != "" {
		alpha, _ = strconv.ParseFloat(ring[1], 64)
	}
	// The primary button's hover is the one computed below.
	if !strings.Contains(css, ".btn-primary:hover {\n    background-color: rgb(var(--accent-hover) / var(--accent-hover-alpha));") ||
		regexp.MustCompile(`\.btn-primary \{[^}]*hover:`).MatchString(css) {
		t.Error("index.css: .btn-primary:hover should be rgb(var(--accent-hover) / var(--accent-hover-alpha)) and nothing else")
	}
	bases := map[string]map[string]string{
		"light": cssBlock(t, css, ":root"),
		"dark":  cssBlock(t, css, `:root[data-theme="dark"]`),
	}
	// The system-dark copy must match the data-theme="dark" one.
	sysDark := cssBlock(t, css, `@media (prefers-color-scheme: dark) {
  :root:not([data-theme="light"])`)
	for k, v := range bases["dark"] {
		if sysDark[k] != v {
			t.Errorf("index.css: dark %s is %q with data-theme and %q from the system", k, v, sysDark[k])
		}
	}
	var rows []contrastRow
	for _, a := range []string{"mist", "sage", "mint", "clay", "mono"} {
		for _, theme := range []string{"light", "dark"} {
			vars := map[string]string{}
			for k, v := range bases[theme] {
				vars[k] = v
			}
			if a != "mist" {
				sel := fmt.Sprintf(`:root[data-accent=%q]`, a)
				if theme == "dark" && a != "mono" {
					sel = fmt.Sprintf(`:root[data-theme="dark"][data-accent=%q]`, a)
					sys := cssBlock(t, css, fmt.Sprintf(`  :root:not([data-theme="light"])[data-accent=%q]`, a))
					d := cssBlock(t, css, sel)
					if sys["--accent"] != d["--accent"] || sys["--accent2"] != d["--accent2"] {
						t.Errorf("index.css: dark %s differs between data-theme and the system", a)
					}
				}
				for k, v := range cssBlock(t, css, sel) {
					vars[k] = v
				}
			}
			bg, panel := parseRGB(t, vars["--bg"], vars), parseRGB(t, vars["--panel"], vars)
			ac, ac2 := parseRGB(t, vars["--accent"], vars), parseRGB(t, vars["--accent2"], vars)
			ink, hov := parseRGB(t, vars["--accent-ink"], vars), parseRGB(t, vars["--accent-hover"], vars)
			hovAlpha, err := strconv.ParseFloat(vars["--accent-hover-alpha"], 64)
			if err != nil {
				t.Fatalf("index.css: %s %s --accent-hover-alpha %q", a, theme, vars["--accent-hover-alpha"])
			}
			tint := over(ac, panel, 0.15)
			rows = append(rows, contrastRow{
				accent: a, theme: theme,
				button: ratio(bg, ac), onPanel: ratio(ac, panel), onBg: ratio(ac, bg),
				hover:    min(ratio(bg, over(hov, panel, hovAlpha)), ratio(bg, over(hov, bg, hovAlpha))),
				inkPanel: ratio(ink, panel), inkBg: ratio(ink, bg), inkTint: ratio(ink, tint),
				accent2Panel: ratio(ac2, panel), accent2Bg: ratio(ac2, bg), tintText: ratio(ac, tint),
				ringPanel: ratio(over(ac, panel, alpha), panel), ringBg: ratio(over(ac, bg, alpha), bg),
			})
			if a != "mono" && theme == "light" && lum(ac2) > lum(ac) {
				t.Errorf("%s light: --accent2 should be darker than --accent", a)
			}
			if a != "mono" && theme == "dark" && lum(ac2) < lum(ac) {
				t.Errorf("%s dark: --accent2 should be lighter than --accent", a)
			}
			// Dark mode looks as it did before the light accents changed:
			// text on tints is the accent, the hover the accent at 0.9.
			if theme == "dark" && (ink != ac || hov != ac || hovAlpha != 0.9) {
				t.Errorf("%s dark: --accent-ink and --accent-hover should be the accent (hover at 0.9), as before", a)
			}
		}
	}
	return rows, alpha
}

func TestAccentContrast(t *testing.T) {
	rows, alpha := contrastRows(t)
	var tab strings.Builder
	fmt.Fprintf(&tab, "focus ring opacity %.2f\n", alpha)
	tab.WriteString("| Accent | Theme | Button text | Button text, hover | Accent text on panel | Accent text on page | Ink on panel | Ink on page | Ink on tint | accent2 on panel | accent2 on page | (accent text on tint) | Focus ring vs panel | Focus ring vs page |\n")
	tab.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	f := func(v float64) string { return fmt.Sprintf("%.2f", math.Floor(v*100)/100) }
	for _, r := range rows {
		fmt.Fprintf(&tab, "| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n", r.accent, r.theme,
			f(r.button), f(r.hover), f(r.onPanel), f(r.onBg), f(r.inkPanel), f(r.inkBg), f(r.inkTint), f(r.accent2Panel), f(r.accent2Bg), f(r.tintText), f(r.ringPanel), f(r.ringBg))
		for name, v := range map[string]float64{
			"light text on an accent button": r.button, "button text under the pointer": r.hover,
			"accent text on the panel": r.onPanel, "accent text on the page": r.onBg,
			"ink on the panel": r.inkPanel, "ink on the page": r.inkBg, "ink on an accent tint": r.inkTint,
			"accent2 text on the panel": r.accent2Panel, "accent2 text on the page": r.accent2Bg,
		} {
			if v < 4.5 {
				t.Errorf("%s %s: %s is %.2f:1, want 4.5:1", r.accent, r.theme, name, v)
			}
		}
		for name, v := range map[string]float64{"focus ring against the panel": r.ringPanel, "focus ring against the page": r.ringBg} {
			if v < 3 {
				t.Errorf("%s %s: %s is %.2f:1, want 3:1", r.accent, r.theme, name, v)
			}
		}
	}
	t.Log("\n" + tab.String())
}

// Text on an accent tint (bg-accent/10, /15, /20) is text-accent-ink:
// text-accent there is below 4.5:1 in light mode.
func TestNoAccentTextOnAccentTint(t *testing.T) {
	str := regexp.MustCompile("\"[^\"\\n]*\"|`[^`]*`")
	tinted := regexp.MustCompile(`(^|[\s"` + "`" + `])bg-accent/`)
	text := regexp.MustCompile(`(^|[\s"` + "`" + `])text-accent([\s"` + "`" + `]|$)`)
	root := filepath.Join("..", "..", "web", "src")
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tsx") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, s := range str.FindAllString(string(b), -1) {
			if tinted.MatchString(s) && text.MatchString(s) {
				t.Errorf("%s: %s: use text-accent-ink on an accent tint", p, s)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The status colours (text-good, text-warn, text-bad) are read as text:
// 4.5:1 on the panel, the page, the sidebar and their own faint tint
// (a badge or notice with bg-warn/10 or /15).
func TestStatusContrast(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "index.css"))
	if err != nil {
		t.Fatal(err)
	}
	var tab strings.Builder
	tab.WriteString("| Colour | Theme | on panel | on page | on sidebar | on its tint |\n| --- | --- | --- | --- | --- | --- |\n")
	f := func(v float64) string { return fmt.Sprintf("%.2f", math.Floor(v*100)/100) }
	for _, name := range []string{"good", "warn", "bad"} {
		for _, theme := range []struct{ name, sel string }{{"light", ":root"}, {"dark", `:root[data-theme="dark"]`}} {
			vars := cssBlock(t, string(b), theme.sel)
			c := parseRGB(t, vars["--"+name], vars)
			panel := parseRGB(t, vars["--panel"], vars)
			on := []float64{
				ratio(c, panel),
				ratio(c, parseRGB(t, vars["--bg"], vars)),
				ratio(c, parseRGB(t, vars["--sidebar"], vars)),
				ratio(c, over(c, panel, 0.15)),
			}
			fmt.Fprintf(&tab, "| %s | %s | %s | %s | %s | %s |\n", name, theme.name, f(on[0]), f(on[1]), f(on[2]), f(on[3]))
			for i, where := range []string{"the panel", "the page", "the sidebar", "its tint"} {
				if on[i] < 4.5 {
					t.Errorf("%s: --%s on %s is %.2f:1, want 4.5:1", theme.name, name, where, on[i])
				}
			}
		}
	}
	t.Log("\n" + tab.String())
}

// Secondary text (text-muted) is read on the page, cards, the sidebar and
// what floats over the page: 4.5:1 on each.
func TestMutedContrast(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "index.css"))
	if err != nil {
		t.Fatal(err)
	}
	for _, theme := range []struct{ name, sel string }{{"light", ":root"}, {"dark", `:root[data-theme="dark"]`}} {
		vars := cssBlock(t, string(b), theme.sel)
		muted := parseRGB(t, vars["--muted"], vars)
		for _, on := range []string{"--bg", "--panel", "--sidebar", "--raised"} {
			r := ratio(muted, parseRGB(t, vars[on], vars))
			t.Logf("%s: --muted on %s %.2f:1", theme.name, on, r)
			if r < 4.5 {
				t.Errorf("%s: --muted on %s is %.2f:1, want 4.5:1", theme.name, on, r)
			}
		}
	}
}
