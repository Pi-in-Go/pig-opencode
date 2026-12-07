package frontend

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	ansiReset     = "\x1b[0m"
	ansiBold      = "\x1b[1m"
	ansiDim       = "\x1b[2m"
	ansiItalic    = "\x1b[3m"
	ansiUnderline = "\x1b[4m"
	ansiReverse   = "\x1b[7m"
)

// ThemeMode selects dark or light variant of a theme pair.
type ThemeMode string

const (
	ThemeModeDark  ThemeMode = "dark"
	ThemeModeLight ThemeMode = "light"
)

// ThemePalette holds OpenCode's semantic color tokens (base, diff, markdown, syntax) as #rrggbb hex strings.
type ThemePalette struct {
	Name              string
	Mode              ThemeMode
	Primary           string
	Secondary         string
	Accent            string
	Background        string
	BackgroundPanel   string
	BackgroundElement string
	PopupBg           string
	SelectionBg       string
	SelectionBorder   string
	Text              string
	TextMuted         string
	Border            string
	BorderActive      string
	BorderSubtle      string

	// Diff tokens (upstream diff.*)
	DiffAdded               string
	DiffRemoved             string
	DiffContext             string
	DiffHunkHeader          string
	DiffHighlightAdded      string
	DiffHighlightRemoved    string
	DiffAddedBg             string
	DiffRemovedBg           string
	DiffContextBg           string
	DiffLineNumber          string
	DiffAddedLineNumberBg   string
	DiffRemovedLineNumberBg string

	// Feedback tokens
	Error   string
	Warning string
	Success string
	Info    string

	// Markdown tokens (upstream markdown.*)
	MarkdownText            string
	MarkdownHeading         string
	MarkdownLink            string
	MarkdownLinkText        string
	MarkdownCode            string
	MarkdownBlockQuote      string
	MarkdownEmph            string
	MarkdownStrong          string
	MarkdownHorizontalRule  string
	MarkdownListItem        string
	MarkdownListEnumeration string
	MarkdownImage           string
	MarkdownImageText       string
	MarkdownCodeBlock       string

	// Syntax tokens (upstream syntax.*)
	SyntaxComment     string
	SyntaxKeyword     string
	SyntaxFunction    string
	SyntaxVariable    string
	SyntaxString      string
	SyntaxNumber      string
	SyntaxType        string
	SyntaxOperator    string
	SyntaxPunctuation string
}

// ThemePair holds dark and light resolved palettes for a theme.
type ThemePair struct {
	Dark  ThemePalette
	Light ThemePalette
}

func (p ThemePair) ForMode(mode ThemeMode) ThemePalette {
	if mode == ThemeModeLight && p.Light.Background != "" {
		return p.Light
	}
	return p.Dark
}

func (t ThemePalette) popupBg() string {
	if t.PopupBg != "" {
		return t.PopupBg
	}
	return t.BackgroundElement
}

func (t ThemePalette) selectionBg() string {
	if t.SelectionBg != "" {
		return t.SelectionBg
	}
	return tint(t.BackgroundElement, t.Secondary, 0.25)
}

func (t ThemePalette) selectionBorder() string {
	if t.SelectionBorder != "" {
		return t.SelectionBorder
	}
	return t.Secondary
}

// GenerateSystemTheme generates an adaptive "system" ThemePalette from terminal ANSI/default colors
// matching packages/tui/src/theme/system.ts:generateSystem.
func GenerateSystemTheme(defaultBg, defaultFg string, mode ThemeMode) ThemePalette {
	if mode == "" {
		mode = DetectTerminalMode(defaultBg)
	}
	isDark := mode != ThemeModeLight
	if defaultBg == "" {
		if isDark {
			defaultBg = "#080808"
		} else {
			defaultBg = "#ffffff"
		}
	}
	if defaultFg == "" {
		if isDark {
			defaultFg = "#e5e5e5"
		} else {
			defaultFg = "#1a1a1a"
		}
	}
	grays := generateSystemGrayScale(defaultBg, isDark)
	textMuted := generateSystemMutedText(defaultBg, isDark)
	diffAlpha := 0.22
	if !isDark {
		diffAlpha = 0.14
	}
	red, green, yellow, blue, magenta, cyan := "#cd3131", "#0dbc79", "#e5e510", "#2472c8", "#bc3fbc", "#11a8cd"
	redBright, greenBright := "#f14c4c", "#23d18b"
	diffAddedBg := tint(defaultBg, green, diffAlpha)
	diffRemovedBg := tint(defaultBg, red, diffAlpha)
	diffContextBg := grays[2]
	return ThemePalette{
		Name:                    "system",
		Mode:                    mode,
		Primary:                 cyan,
		Secondary:               magenta,
		Accent:                  cyan,
		Error:                   red,
		Warning:                 yellow,
		Success:                 green,
		Info:                    cyan,
		Text:                    defaultFg,
		TextMuted:               textMuted,
		Background:              defaultBg,
		BackgroundPanel:         grays[2],
		BackgroundElement:       grays[3],
		PopupBg:                 grays[3],
		BorderSubtle:            grays[6],
		Border:                  grays[7],
		BorderActive:            grays[8],
		DiffAdded:               green,
		DiffRemoved:             red,
		DiffContext:             grays[7],
		DiffHunkHeader:          grays[7],
		DiffHighlightAdded:      greenBright,
		DiffHighlightRemoved:    redBright,
		DiffAddedBg:             diffAddedBg,
		DiffRemovedBg:           diffRemovedBg,
		DiffContextBg:           diffContextBg,
		DiffLineNumber:          textMuted,
		DiffAddedLineNumberBg:   tint(diffContextBg, green, diffAlpha),
		DiffRemovedLineNumberBg: tint(diffContextBg, red, diffAlpha),
		MarkdownText:            defaultFg,
		MarkdownHeading:         defaultFg,
		MarkdownLink:            blue,
		MarkdownLinkText:        cyan,
		MarkdownCode:            green,
		MarkdownBlockQuote:      yellow,
		MarkdownEmph:            yellow,
		MarkdownStrong:          defaultFg,
		MarkdownHorizontalRule:  grays[7],
		MarkdownListItem:        blue,
		MarkdownListEnumeration: cyan,
		MarkdownImage:           blue,
		MarkdownImageText:       cyan,
		MarkdownCodeBlock:       defaultFg,
		SyntaxComment:           textMuted,
		SyntaxKeyword:           magenta,
		SyntaxFunction:          blue,
		SyntaxVariable:          defaultFg,
		SyntaxString:            green,
		SyntaxNumber:            yellow,
		SyntaxType:              cyan,
		SyntaxOperator:          cyan,
		SyntaxPunctuation:       defaultFg,
	}
}

// DetectTerminalMode classifies a background hex color as light or dark using Rec.601 luminance.
func DetectTerminalMode(bgHexStr string) ThemeMode {
	r, g, b, ok := parseHexRGB(bgHexStr)
	if !ok {
		return ThemeModeDark
	}
	lum := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 255.0
	if lum > 0.5 {
		return ThemeModeLight
	}
	return ThemeModeDark
}

func generateSystemGrayScale(bg string, isDark bool) [13]string {
	var grays [13]string
	r, g, b, ok := parseHexRGB(bg)
	if !ok {
		r, g, b = 8, 8, 8
	}
	lum := 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
	for i := 1; i <= 12; i++ {
		factor := float64(i) / 12.0
		var v int
		if isDark && lum < 10 {
			v = int(math.Floor(factor * 0.4 * 255))
		} else if !isDark && lum > 245 {
			v = int(math.Floor(255 - factor*0.4*255))
		} else if isDark {
			v = int(math.Floor(lum + (255-lum)*factor*0.4))
		} else {
			v = int(math.Floor(lum * (1 - factor*0.4)))
		}
		if v < 0 {
			v = 0
		}
		if v > 255 {
			v = 255
		}
		grays[i] = fmt.Sprintf("#%02x%02x%02x", v, v, v)
	}
	return grays
}

func generateSystemMutedText(bg string, isDark bool) string {
	if isDark {
		return tint(bg, "#ffffff", 0.5)
	}
	return tint(bg, "#000000", 0.5)
}

var (
	customThemesMu sync.RWMutex
	customThemes   = map[string]ThemePair{}
)

// DiscoverCustomThemes scans configDirs for `themes/*.json` custom V1/V2 theme files
// and registers them in customThemes (overriding built-ins, matching packages/tui/src/theme/discovery.ts).
func DiscoverCustomThemes(configDirs []string) (loaded []string, errs map[string]error) {
	errs = make(map[string]error)
	found := make(map[string]ThemePair)
	for _, dir := range configDirs {
		if dir == "" {
			continue
		}
		tdir := filepath.Join(dir, "themes")
		entries, err := os.ReadDir(tdir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
			raw, err := os.ReadFile(filepath.Join(tdir, e.Name()))
			if err != nil {
				errs[name] = err
				continue
			}
			pair, err := ParseCustomThemeJSON(name, raw)
			if err != nil {
				errs[name] = err
				continue
			}
			found[strings.ToLower(name)] = pair
			loaded = append(loaded, name)
		}
	}
	customThemesMu.Lock()
	for k, v := range found {
		customThemes[k] = v
	}
	customThemesMu.Unlock()
	sort.Strings(loaded)
	return loaded, errs
}

// ParseCustomThemeJSON parses a V1 OpenCode theme JSON (`{"defs":{...},"theme":{...}}`) into a dark+light ThemePair.
func ParseCustomThemeJSON(name string, raw []byte) (ThemePair, error) {
	var doc struct {
		Defs  map[string]any `json:"defs"`
		Theme map[string]any `json:"theme"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ThemePair{}, err
	}
	if len(doc.Theme) == 0 {
		return ThemePair{}, fmt.Errorf("theme %q missing 'theme' object", name)
	}
	resolveMode := func(mode ThemeMode) ThemePalette {
		m := string(mode)
		var resolve func(val any, depth int) string
		resolve = func(val any, depth int) string {
			if depth > 12 || val == nil {
				return ""
			}
			switch v := val.(type) {
			case string:
				if v == "transparent" || v == "none" || v == "" {
					return ""
				}
				if strings.HasPrefix(v, "#") {
					return strings.ToLower(v)
				}
				if next, ok := doc.Defs[v]; ok {
					return resolve(next, depth+1)
				}
				if next, ok := doc.Theme[v]; ok {
					return resolve(next, depth+1)
				}
				return ""
			case map[string]any:
				if mv, ok := v[m]; ok {
					return resolve(mv, depth+1)
				}
				if dv, ok := v["dark"]; ok {
					return resolve(dv, depth+1)
				}
				if lv, ok := v["light"]; ok {
					return resolve(lv, depth+1)
				}
			}
			return ""
		}
		g := func(k string) string { return resolve(doc.Theme[k], 0) }
		bg := g("background")
		if bg == "" {
			if mode == ThemeModeLight {
				bg = "#ffffff"
			} else {
				bg = "#080808"
			}
		}
		panel := g("backgroundPanel")
		if panel == "" {
			panel = bg
		}
		elem := g("backgroundElement")
		if elem == "" {
			elem = panel
		}
		return ThemePalette{
			Name:                    name,
			Mode:                    mode,
			Primary:                 g("primary"),
			Secondary:               g("secondary"),
			Accent:                  g("accent"),
			Background:              bg,
			BackgroundPanel:         panel,
			BackgroundElement:       elem,
			PopupBg:                 g("backgroundMenu"),
			Text:                    g("text"),
			TextMuted:               g("textMuted"),
			Border:                  g("border"),
			BorderActive:            g("borderActive"),
			BorderSubtle:            g("borderSubtle"),
			DiffAdded:               g("diffAdded"),
			DiffRemoved:             g("diffRemoved"),
			DiffContext:             g("diffContext"),
			DiffHunkHeader:          g("diffHunkHeader"),
			DiffHighlightAdded:      g("diffHighlightAdded"),
			DiffHighlightRemoved:    g("diffHighlightRemoved"),
			DiffAddedBg:             g("diffAddedBg"),
			DiffRemovedBg:           g("diffRemovedBg"),
			DiffContextBg:           g("diffContextBg"),
			DiffLineNumber:          g("diffLineNumber"),
			DiffAddedLineNumberBg:   g("diffAddedLineNumberBg"),
			DiffRemovedLineNumberBg: g("diffRemovedLineNumberBg"),
			Error:                   g("error"),
			Warning:                 g("warning"),
			Success:                 g("success"),
			Info:                    g("info"),
			MarkdownText:            g("markdownText"),
			MarkdownHeading:         g("markdownHeading"),
			MarkdownLink:            g("markdownLink"),
			MarkdownLinkText:        g("markdownLinkText"),
			MarkdownCode:            g("markdownCode"),
			MarkdownBlockQuote:      g("markdownBlockQuote"),
			MarkdownEmph:            g("markdownEmph"),
			MarkdownStrong:          g("markdownStrong"),
			MarkdownHorizontalRule:  g("markdownHorizontalRule"),
			MarkdownListItem:        g("markdownListItem"),
			MarkdownListEnumeration: g("markdownListEnumeration"),
			MarkdownImage:           g("markdownImage"),
			MarkdownImageText:       g("markdownImageText"),
			MarkdownCodeBlock:       g("markdownCodeBlock"),
			SyntaxComment:           g("syntaxComment"),
			SyntaxKeyword:           g("syntaxKeyword"),
			SyntaxFunction:          g("syntaxFunction"),
			SyntaxVariable:          g("syntaxVariable"),
			SyntaxString:            g("syntaxString"),
			SyntaxNumber:            g("syntaxNumber"),
			SyntaxType:              g("syntaxType"),
			SyntaxOperator:          g("syntaxOperator"),
			SyntaxPunctuation:       g("syntaxPunctuation"),
		}
	}
	return ThemePair{
		Dark:  resolveMode(ThemeModeDark),
		Light: resolveMode(ThemeModeLight),
	}, nil
}

// builtinThemePairs holds dark+light pairs for all 34 upstream OpenCode built-in themes.
var builtinThemePairs = map[string]ThemePair{
	"aura": {
		Dark: ThemePalette{
			Name:                    "aura",
			Mode:                    "dark",
			Primary:                 "#a277ff",
			Secondary:               "#f694ff",
			Accent:                  "#a277ff",
			Background:              "#0f0f0f",
			BackgroundPanel:         "#15141b",
			BackgroundElement:       "#15141b",
			PopupBg:                 "#15141b",
			Text:                    "#edecee",
			TextMuted:               "#6d6d6d",
			Border:                  "#2d2d2d",
			BorderActive:            "#6d6d6d",
			BorderSubtle:            "#2d2d2d",
			DiffAdded:               "#61ffca",
			DiffRemoved:             "#ff6767",
			DiffContext:             "#6d6d6d",
			DiffHunkHeader:          "#6d6d6d",
			DiffHighlightAdded:      "#61ffca",
			DiffHighlightRemoved:    "#ff6767",
			DiffAddedBg:             "#354933",
			DiffRemovedBg:           "#3f191a",
			DiffContextBg:           "#15141b",
			DiffLineNumber:          "#898989",
			DiffAddedLineNumberBg:   "#162620",
			DiffRemovedLineNumberBg: "#26161a",
			Error:                   "#ff6767",
			Warning:                 "#ffca85",
			Success:                 "#61ffca",
			Info:                    "#a277ff",
			MarkdownText:            "#edecee",
			MarkdownHeading:         "#a277ff",
			MarkdownLink:            "#f694ff",
			MarkdownLinkText:        "#a277ff",
			MarkdownCode:            "#61ffca",
			MarkdownBlockQuote:      "#6d6d6d",
			MarkdownEmph:            "#ffca85",
			MarkdownStrong:          "#a277ff",
			MarkdownHorizontalRule:  "#6d6d6d",
			MarkdownListItem:        "#a277ff",
			MarkdownListEnumeration: "#a277ff",
			MarkdownImage:           "#f694ff",
			MarkdownImageText:       "#a277ff",
			MarkdownCodeBlock:       "#edecee",
			SyntaxComment:           "#6d6d6d",
			SyntaxKeyword:           "#f694ff",
			SyntaxFunction:          "#a277ff",
			SyntaxVariable:          "#a277ff",
			SyntaxString:            "#61ffca",
			SyntaxNumber:            "#9dff65",
			SyntaxType:              "#a277ff",
			SyntaxOperator:          "#f694ff",
			SyntaxPunctuation:       "#edecee",
		},
		Light: ThemePalette{
			Name:                    "aura",
			Mode:                    "light",
			Primary:                 "#a277ff",
			Secondary:               "#f694ff",
			Accent:                  "#a277ff",
			Background:              "#0f0f0f",
			BackgroundPanel:         "#15141b",
			BackgroundElement:       "#15141b",
			PopupBg:                 "#15141b",
			Text:                    "#edecee",
			TextMuted:               "#6d6d6d",
			Border:                  "#2d2d2d",
			BorderActive:            "#6d6d6d",
			BorderSubtle:            "#2d2d2d",
			DiffAdded:               "#61ffca",
			DiffRemoved:             "#ff6767",
			DiffContext:             "#6d6d6d",
			DiffHunkHeader:          "#6d6d6d",
			DiffHighlightAdded:      "#61ffca",
			DiffHighlightRemoved:    "#ff6767",
			DiffAddedBg:             "#354933",
			DiffRemovedBg:           "#3f191a",
			DiffContextBg:           "#15141b",
			DiffLineNumber:          "#898989",
			DiffAddedLineNumberBg:   "#162620",
			DiffRemovedLineNumberBg: "#26161a",
			Error:                   "#ff6767",
			Warning:                 "#ffca85",
			Success:                 "#61ffca",
			Info:                    "#a277ff",
			MarkdownText:            "#edecee",
			MarkdownHeading:         "#a277ff",
			MarkdownLink:            "#f694ff",
			MarkdownLinkText:        "#a277ff",
			MarkdownCode:            "#61ffca",
			MarkdownBlockQuote:      "#6d6d6d",
			MarkdownEmph:            "#ffca85",
			MarkdownStrong:          "#a277ff",
			MarkdownHorizontalRule:  "#6d6d6d",
			MarkdownListItem:        "#a277ff",
			MarkdownListEnumeration: "#a277ff",
			MarkdownImage:           "#f694ff",
			MarkdownImageText:       "#a277ff",
			MarkdownCodeBlock:       "#edecee",
			SyntaxComment:           "#6d6d6d",
			SyntaxKeyword:           "#f694ff",
			SyntaxFunction:          "#a277ff",
			SyntaxVariable:          "#a277ff",
			SyntaxString:            "#61ffca",
			SyntaxNumber:            "#9dff65",
			SyntaxType:              "#a277ff",
			SyntaxOperator:          "#f694ff",
			SyntaxPunctuation:       "#edecee",
		},
	},
	"ayu": {
		Dark: ThemePalette{
			Name:                    "ayu",
			Mode:                    "dark",
			Primary:                 "#59c2ff",
			Secondary:               "#d2a6ff",
			Accent:                  "#e6b450",
			Background:              "#0b0e14",
			BackgroundPanel:         "#0f131a",
			BackgroundElement:       "#0d1017",
			PopupBg:                 "#0d1017",
			Text:                    "#bfbdb6",
			TextMuted:               "#565b66",
			Border:                  "#6c7380",
			BorderActive:            "#6c7380",
			BorderSubtle:            "#11151c",
			DiffAdded:               "#7fd962",
			DiffRemoved:             "#f26d78",
			DiffContext:             "#acb6bf",
			DiffHunkHeader:          "#acb6bf",
			DiffHighlightAdded:      "#aad94c",
			DiffHighlightRemoved:    "#f07178",
			DiffAddedBg:             "#20303b",
			DiffRemovedBg:           "#37222c",
			DiffContextBg:           "#0f131a",
			DiffLineNumber:          "#acb6bf",
			DiffAddedLineNumberBg:   "#1b2b34",
			DiffRemovedLineNumberBg: "#2d1f26",
			Error:                   "#d95757",
			Warning:                 "#e6b673",
			Success:                 "#7fd962",
			Info:                    "#39bae6",
			MarkdownText:            "#bfbdb6",
			MarkdownHeading:         "#d2a6ff",
			MarkdownLink:            "#59c2ff",
			MarkdownLinkText:        "#39bae6",
			MarkdownCode:            "#aad94c",
			MarkdownBlockQuote:      "#e6b673",
			MarkdownEmph:            "#e6b673",
			MarkdownStrong:          "#ffb454",
			MarkdownHorizontalRule:  "#565b66",
			MarkdownListItem:        "#59c2ff",
			MarkdownListEnumeration: "#39bae6",
			MarkdownImage:           "#59c2ff",
			MarkdownImageText:       "#39bae6",
			MarkdownCodeBlock:       "#bfbdb6",
			SyntaxComment:           "#acb6bf",
			SyntaxKeyword:           "#ff8f40",
			SyntaxFunction:          "#ffb454",
			SyntaxVariable:          "#59c2ff",
			SyntaxString:            "#aad94c",
			SyntaxNumber:            "#d2a6ff",
			SyntaxType:              "#e6b673",
			SyntaxOperator:          "#f29668",
			SyntaxPunctuation:       "#bfbdb6",
		},
		Light: ThemePalette{
			Name:                    "ayu",
			Mode:                    "light",
			Primary:                 "#59c2ff",
			Secondary:               "#d2a6ff",
			Accent:                  "#e6b450",
			Background:              "#0b0e14",
			BackgroundPanel:         "#0f131a",
			BackgroundElement:       "#0d1017",
			PopupBg:                 "#0d1017",
			Text:                    "#bfbdb6",
			TextMuted:               "#565b66",
			Border:                  "#6c7380",
			BorderActive:            "#6c7380",
			BorderSubtle:            "#11151c",
			DiffAdded:               "#7fd962",
			DiffRemoved:             "#f26d78",
			DiffContext:             "#acb6bf",
			DiffHunkHeader:          "#acb6bf",
			DiffHighlightAdded:      "#aad94c",
			DiffHighlightRemoved:    "#f07178",
			DiffAddedBg:             "#20303b",
			DiffRemovedBg:           "#37222c",
			DiffContextBg:           "#0f131a",
			DiffLineNumber:          "#acb6bf",
			DiffAddedLineNumberBg:   "#1b2b34",
			DiffRemovedLineNumberBg: "#2d1f26",
			Error:                   "#d95757",
			Warning:                 "#e6b673",
			Success:                 "#7fd962",
			Info:                    "#39bae6",
			MarkdownText:            "#bfbdb6",
			MarkdownHeading:         "#d2a6ff",
			MarkdownLink:            "#59c2ff",
			MarkdownLinkText:        "#39bae6",
			MarkdownCode:            "#aad94c",
			MarkdownBlockQuote:      "#e6b673",
			MarkdownEmph:            "#e6b673",
			MarkdownStrong:          "#ffb454",
			MarkdownHorizontalRule:  "#565b66",
			MarkdownListItem:        "#59c2ff",
			MarkdownListEnumeration: "#39bae6",
			MarkdownImage:           "#59c2ff",
			MarkdownImageText:       "#39bae6",
			MarkdownCodeBlock:       "#bfbdb6",
			SyntaxComment:           "#acb6bf",
			SyntaxKeyword:           "#ff8f40",
			SyntaxFunction:          "#ffb454",
			SyntaxVariable:          "#59c2ff",
			SyntaxString:            "#aad94c",
			SyntaxNumber:            "#d2a6ff",
			SyntaxType:              "#e6b673",
			SyntaxOperator:          "#f29668",
			SyntaxPunctuation:       "#bfbdb6",
		},
	},
	"carbonfox": {
		Dark: ThemePalette{
			Name:                    "carbonfox",
			Mode:                    "dark",
			Primary:                 "#33b1ff",
			Secondary:               "#78a9ff",
			Accent:                  "#ff7eb6",
			Background:              "#161616",
			BackgroundPanel:         "#1a1a1a",
			BackgroundElement:       "#1e1e1e",
			PopupBg:                 "#1e1e1e",
			Text:                    "#f2f4f8",
			TextMuted:               "#7d848f",
			Border:                  "#303030",
			BorderActive:            "#33b1ff",
			BorderSubtle:            "#262626",
			DiffAdded:               "#50fa7b",
			DiffRemoved:             "#ff6b6b",
			DiffContext:             "#7d848f",
			DiffHunkHeader:          "#78a9ff",
			DiffHighlightAdded:      "#7dffaa",
			DiffHighlightRemoved:    "#ff9999",
			DiffAddedBg:             "#0f2418",
			DiffRemovedBg:           "#2a1216",
			DiffContextBg:           "#161616",
			DiffLineNumber:          "#808792",
			DiffAddedLineNumberBg:   "#0f2418",
			DiffRemovedLineNumberBg: "#2a1216",
			Error:                   "#ee5396",
			Warning:                 "#f1c21b",
			Success:                 "#25be6a",
			Info:                    "#78a9ff",
			MarkdownText:            "#f2f4f8",
			MarkdownHeading:         "#8cb6ff",
			MarkdownLink:            "#78a9ff",
			MarkdownLinkText:        "#33b1ff",
			MarkdownCode:            "#25be6a",
			MarkdownBlockQuote:      "#7d848f",
			MarkdownEmph:            "#be95ff",
			MarkdownStrong:          "#ffffff",
			MarkdownHorizontalRule:  "#303030",
			MarkdownListItem:        "#33b1ff",
			MarkdownListEnumeration: "#33b1ff",
			MarkdownImage:           "#78a9ff",
			MarkdownImageText:       "#33b1ff",
			MarkdownCodeBlock:       "#a9afbc",
			SyntaxComment:           "#7d848f",
			SyntaxKeyword:           "#be95ff",
			SyntaxFunction:          "#8cb6ff",
			SyntaxVariable:          "#dfdfe0",
			SyntaxString:            "#25be6a",
			SyntaxNumber:            "#3ddbd9",
			SyntaxType:              "#08bdba",
			SyntaxOperator:          "#a9afbc",
			SyntaxPunctuation:       "#a9afbc",
		},
		Light: ThemePalette{
			Name:                    "carbonfox",
			Mode:                    "light",
			Primary:                 "#0043ce",
			Secondary:               "#0043ce",
			Accent:                  "#9f1853",
			Background:              "#ffffff",
			BackgroundPanel:         "#f4f4f4",
			BackgroundElement:       "#f4f4f4",
			PopupBg:                 "#f4f4f4",
			Text:                    "#161616",
			TextMuted:               "#6f6f6f",
			Border:                  "#dcdcdc",
			BorderActive:            "#0043ce",
			BorderSubtle:            "#e8e8e8",
			DiffAdded:               "#198038",
			DiffRemoved:             "#9f1853",
			DiffContext:             "#6f6f6f",
			DiffHunkHeader:          "#0043ce",
			DiffHighlightAdded:      "#198038",
			DiffHighlightRemoved:    "#9f1853",
			DiffAddedBg:             "#defbe6",
			DiffRemovedBg:           "#fff1f1",
			DiffContextBg:           "#f4f4f4",
			DiffLineNumber:          "#6f6f6f",
			DiffAddedLineNumberBg:   "#defbe6",
			DiffRemovedLineNumberBg: "#fff1f1",
			Error:                   "#9f1853",
			Warning:                 "#007d79",
			Success:                 "#198038",
			Info:                    "#0043ce",
			MarkdownText:            "#161616",
			MarkdownHeading:         "#0043ce",
			MarkdownLink:            "#0043ce",
			MarkdownLinkText:        "#0072c3",
			MarkdownCode:            "#198038",
			MarkdownBlockQuote:      "#6f6f6f",
			MarkdownEmph:            "#6929c4",
			MarkdownStrong:          "#000000",
			MarkdownHorizontalRule:  "#dcdcdc",
			MarkdownListItem:        "#0072c3",
			MarkdownListEnumeration: "#0072c3",
			MarkdownImage:           "#0043ce",
			MarkdownImageText:       "#0072c3",
			MarkdownCodeBlock:       "#525252",
			SyntaxComment:           "#6f6f6f",
			SyntaxKeyword:           "#6929c4",
			SyntaxFunction:          "#0043ce",
			SyntaxVariable:          "#161616",
			SyntaxString:            "#198038",
			SyntaxNumber:            "#007d79",
			SyntaxType:              "#007d79",
			SyntaxOperator:          "#525252",
			SyntaxPunctuation:       "#161616",
		},
	},
	"catppuccin": {
		Dark: ThemePalette{
			Name:                    "catppuccin",
			Mode:                    "dark",
			Primary:                 "#89b4fa",
			Secondary:               "#cba6f7",
			Accent:                  "#f5c2e7",
			Background:              "#1e1e2e",
			BackgroundPanel:         "#181825",
			BackgroundElement:       "#11111b",
			PopupBg:                 "#11111b",
			Text:                    "#cdd6f4",
			TextMuted:               "#9399b2",
			Border:                  "#313244",
			BorderActive:            "#45475a",
			BorderSubtle:            "#585b70",
			DiffAdded:               "#a6e3a1",
			DiffRemoved:             "#f38ba8",
			DiffContext:             "#9399b2",
			DiffHunkHeader:          "#fab387",
			DiffHighlightAdded:      "#a6e3a1",
			DiffHighlightRemoved:    "#f38ba8",
			DiffAddedBg:             "#24312b",
			DiffRemovedBg:           "#3c2a32",
			DiffContextBg:           "#181825",
			DiffLineNumber:          "#9399b2",
			DiffAddedLineNumberBg:   "#1e2a25",
			DiffRemovedLineNumberBg: "#32232a",
			Error:                   "#f38ba8",
			Warning:                 "#f9e2af",
			Success:                 "#a6e3a1",
			Info:                    "#94e2d5",
			MarkdownText:            "#cdd6f4",
			MarkdownHeading:         "#cba6f7",
			MarkdownLink:            "#89b4fa",
			MarkdownLinkText:        "#89dceb",
			MarkdownCode:            "#a6e3a1",
			MarkdownBlockQuote:      "#f9e2af",
			MarkdownEmph:            "#f9e2af",
			MarkdownStrong:          "#fab387",
			MarkdownHorizontalRule:  "#a6adc8",
			MarkdownListItem:        "#89b4fa",
			MarkdownListEnumeration: "#89dceb",
			MarkdownImage:           "#89b4fa",
			MarkdownImageText:       "#89dceb",
			MarkdownCodeBlock:       "#cdd6f4",
			SyntaxComment:           "#9399b2",
			SyntaxKeyword:           "#cba6f7",
			SyntaxFunction:          "#89b4fa",
			SyntaxVariable:          "#f38ba8",
			SyntaxString:            "#a6e3a1",
			SyntaxNumber:            "#fab387",
			SyntaxType:              "#f9e2af",
			SyntaxOperator:          "#89dceb",
			SyntaxPunctuation:       "#cdd6f4",
		},
		Light: ThemePalette{
			Name:                    "catppuccin",
			Mode:                    "light",
			Primary:                 "#1e66f5",
			Secondary:               "#8839ef",
			Accent:                  "#ea76cb",
			Background:              "#eff1f5",
			BackgroundPanel:         "#e6e9ef",
			BackgroundElement:       "#dce0e8",
			PopupBg:                 "#dce0e8",
			Text:                    "#4c4f69",
			TextMuted:               "#7c7f93",
			Border:                  "#ccd0da",
			BorderActive:            "#bcc0cc",
			BorderSubtle:            "#acb0be",
			DiffAdded:               "#40a02b",
			DiffRemoved:             "#d20f39",
			DiffContext:             "#7c7f93",
			DiffHunkHeader:          "#fe640b",
			DiffHighlightAdded:      "#40a02b",
			DiffHighlightRemoved:    "#d20f39",
			DiffAddedBg:             "#d6f0d9",
			DiffRemovedBg:           "#f6dfe2",
			DiffContextBg:           "#e6e9ef",
			DiffLineNumber:          "#5b5d63",
			DiffAddedLineNumberBg:   "#c9e3cb",
			DiffRemovedLineNumberBg: "#e9d3d6",
			Error:                   "#d20f39",
			Warning:                 "#df8e1d",
			Success:                 "#40a02b",
			Info:                    "#179299",
			MarkdownText:            "#4c4f69",
			MarkdownHeading:         "#8839ef",
			MarkdownLink:            "#1e66f5",
			MarkdownLinkText:        "#04a5e5",
			MarkdownCode:            "#40a02b",
			MarkdownBlockQuote:      "#df8e1d",
			MarkdownEmph:            "#df8e1d",
			MarkdownStrong:          "#fe640b",
			MarkdownHorizontalRule:  "#6c6f85",
			MarkdownListItem:        "#1e66f5",
			MarkdownListEnumeration: "#04a5e5",
			MarkdownImage:           "#1e66f5",
			MarkdownImageText:       "#04a5e5",
			MarkdownCodeBlock:       "#4c4f69",
			SyntaxComment:           "#7c7f93",
			SyntaxKeyword:           "#8839ef",
			SyntaxFunction:          "#1e66f5",
			SyntaxVariable:          "#d20f39",
			SyntaxString:            "#40a02b",
			SyntaxNumber:            "#fe640b",
			SyntaxType:              "#df8e1d",
			SyntaxOperator:          "#04a5e5",
			SyntaxPunctuation:       "#4c4f69",
		},
	},
	"catppuccin-frappe": {
		Dark: ThemePalette{
			Name:                    "catppuccin-frappe",
			Mode:                    "dark",
			Primary:                 "#8da4e2",
			Secondary:               "#ca9ee6",
			Accent:                  "#f4b8e4",
			Background:              "#303446",
			BackgroundPanel:         "#292c3c",
			BackgroundElement:       "#232634",
			PopupBg:                 "#232634",
			Text:                    "#c6d0f5",
			TextMuted:               "#949cb8",
			Border:                  "#414559",
			BorderActive:            "#51576d",
			BorderSubtle:            "#626880",
			DiffAdded:               "#a6d189",
			DiffRemoved:             "#e78284",
			DiffContext:             "#949cb8",
			DiffHunkHeader:          "#ef9f76",
			DiffHighlightAdded:      "#a6d189",
			DiffHighlightRemoved:    "#e78284",
			DiffAddedBg:             "#29342b",
			DiffRemovedBg:           "#3a2a31",
			DiffContextBg:           "#292c3c",
			DiffLineNumber:          "#949cb8",
			DiffAddedLineNumberBg:   "#223025",
			DiffRemovedLineNumberBg: "#2f242b",
			Error:                   "#e78284",
			Warning:                 "#e5c890",
			Success:                 "#a6d189",
			Info:                    "#81c8be",
			MarkdownText:            "#c6d0f5",
			MarkdownHeading:         "#ca9ee6",
			MarkdownLink:            "#8da4e2",
			MarkdownLinkText:        "#99d1db",
			MarkdownCode:            "#a6d189",
			MarkdownBlockQuote:      "#e5c890",
			MarkdownEmph:            "#e5c890",
			MarkdownStrong:          "#ef9f76",
			MarkdownHorizontalRule:  "#a5adce",
			MarkdownListItem:        "#8da4e2",
			MarkdownListEnumeration: "#99d1db",
			MarkdownImage:           "#8da4e2",
			MarkdownImageText:       "#99d1db",
			MarkdownCodeBlock:       "#c6d0f5",
			SyntaxComment:           "#949cb8",
			SyntaxKeyword:           "#ca9ee6",
			SyntaxFunction:          "#8da4e2",
			SyntaxVariable:          "#e78284",
			SyntaxString:            "#a6d189",
			SyntaxNumber:            "#ef9f76",
			SyntaxType:              "#e5c890",
			SyntaxOperator:          "#99d1db",
			SyntaxPunctuation:       "#c6d0f5",
		},
		Light: ThemePalette{
			Name:                    "catppuccin-frappe",
			Mode:                    "light",
			Primary:                 "#8da4e2",
			Secondary:               "#ca9ee6",
			Accent:                  "#f4b8e4",
			Background:              "#303446",
			BackgroundPanel:         "#292c3c",
			BackgroundElement:       "#232634",
			PopupBg:                 "#232634",
			Text:                    "#c6d0f5",
			TextMuted:               "#949cb8",
			Border:                  "#414559",
			BorderActive:            "#51576d",
			BorderSubtle:            "#626880",
			DiffAdded:               "#a6d189",
			DiffRemoved:             "#e78284",
			DiffContext:             "#949cb8",
			DiffHunkHeader:          "#ef9f76",
			DiffHighlightAdded:      "#a6d189",
			DiffHighlightRemoved:    "#e78284",
			DiffAddedBg:             "#29342b",
			DiffRemovedBg:           "#3a2a31",
			DiffContextBg:           "#292c3c",
			DiffLineNumber:          "#949cb8",
			DiffAddedLineNumberBg:   "#223025",
			DiffRemovedLineNumberBg: "#2f242b",
			Error:                   "#e78284",
			Warning:                 "#e5c890",
			Success:                 "#a6d189",
			Info:                    "#81c8be",
			MarkdownText:            "#c6d0f5",
			MarkdownHeading:         "#ca9ee6",
			MarkdownLink:            "#8da4e2",
			MarkdownLinkText:        "#99d1db",
			MarkdownCode:            "#a6d189",
			MarkdownBlockQuote:      "#e5c890",
			MarkdownEmph:            "#e5c890",
			MarkdownStrong:          "#ef9f76",
			MarkdownHorizontalRule:  "#a5adce",
			MarkdownListItem:        "#8da4e2",
			MarkdownListEnumeration: "#99d1db",
			MarkdownImage:           "#8da4e2",
			MarkdownImageText:       "#99d1db",
			MarkdownCodeBlock:       "#c6d0f5",
			SyntaxComment:           "#949cb8",
			SyntaxKeyword:           "#ca9ee6",
			SyntaxFunction:          "#8da4e2",
			SyntaxVariable:          "#e78284",
			SyntaxString:            "#a6d189",
			SyntaxNumber:            "#ef9f76",
			SyntaxType:              "#e5c890",
			SyntaxOperator:          "#99d1db",
			SyntaxPunctuation:       "#c6d0f5",
		},
	},
	"catppuccin-macchiato": {
		Dark: ThemePalette{
			Name:                    "catppuccin-macchiato",
			Mode:                    "dark",
			Primary:                 "#8aadf4",
			Secondary:               "#c6a0f6",
			Accent:                  "#f5bde6",
			Background:              "#24273a",
			BackgroundPanel:         "#1e2030",
			BackgroundElement:       "#181926",
			PopupBg:                 "#181926",
			Text:                    "#cad3f5",
			TextMuted:               "#939ab7",
			Border:                  "#363a4f",
			BorderActive:            "#494d64",
			BorderSubtle:            "#5b6078",
			DiffAdded:               "#a6da95",
			DiffRemoved:             "#ed8796",
			DiffContext:             "#939ab7",
			DiffHunkHeader:          "#f5a97f",
			DiffHighlightAdded:      "#a6da95",
			DiffHighlightRemoved:    "#ed8796",
			DiffAddedBg:             "#29342b",
			DiffRemovedBg:           "#3a2a31",
			DiffContextBg:           "#1e2030",
			DiffLineNumber:          "#939ab7",
			DiffAddedLineNumberBg:   "#223025",
			DiffRemovedLineNumberBg: "#2f242b",
			Error:                   "#ed8796",
			Warning:                 "#eed49f",
			Success:                 "#a6da95",
			Info:                    "#8bd5ca",
			MarkdownText:            "#cad3f5",
			MarkdownHeading:         "#c6a0f6",
			MarkdownLink:            "#8aadf4",
			MarkdownLinkText:        "#91d7e3",
			MarkdownCode:            "#a6da95",
			MarkdownBlockQuote:      "#eed49f",
			MarkdownEmph:            "#eed49f",
			MarkdownStrong:          "#f5a97f",
			MarkdownHorizontalRule:  "#a5adcb",
			MarkdownListItem:        "#8aadf4",
			MarkdownListEnumeration: "#91d7e3",
			MarkdownImage:           "#8aadf4",
			MarkdownImageText:       "#91d7e3",
			MarkdownCodeBlock:       "#cad3f5",
			SyntaxComment:           "#939ab7",
			SyntaxKeyword:           "#c6a0f6",
			SyntaxFunction:          "#8aadf4",
			SyntaxVariable:          "#ed8796",
			SyntaxString:            "#a6da95",
			SyntaxNumber:            "#f5a97f",
			SyntaxType:              "#eed49f",
			SyntaxOperator:          "#91d7e3",
			SyntaxPunctuation:       "#cad3f5",
		},
		Light: ThemePalette{
			Name:                    "catppuccin-macchiato",
			Mode:                    "light",
			Primary:                 "#8aadf4",
			Secondary:               "#c6a0f6",
			Accent:                  "#f5bde6",
			Background:              "#24273a",
			BackgroundPanel:         "#1e2030",
			BackgroundElement:       "#181926",
			PopupBg:                 "#181926",
			Text:                    "#cad3f5",
			TextMuted:               "#939ab7",
			Border:                  "#363a4f",
			BorderActive:            "#494d64",
			BorderSubtle:            "#5b6078",
			DiffAdded:               "#a6da95",
			DiffRemoved:             "#ed8796",
			DiffContext:             "#939ab7",
			DiffHunkHeader:          "#f5a97f",
			DiffHighlightAdded:      "#a6da95",
			DiffHighlightRemoved:    "#ed8796",
			DiffAddedBg:             "#29342b",
			DiffRemovedBg:           "#3a2a31",
			DiffContextBg:           "#1e2030",
			DiffLineNumber:          "#939ab7",
			DiffAddedLineNumberBg:   "#223025",
			DiffRemovedLineNumberBg: "#2f242b",
			Error:                   "#ed8796",
			Warning:                 "#eed49f",
			Success:                 "#a6da95",
			Info:                    "#8bd5ca",
			MarkdownText:            "#cad3f5",
			MarkdownHeading:         "#c6a0f6",
			MarkdownLink:            "#8aadf4",
			MarkdownLinkText:        "#91d7e3",
			MarkdownCode:            "#a6da95",
			MarkdownBlockQuote:      "#eed49f",
			MarkdownEmph:            "#eed49f",
			MarkdownStrong:          "#f5a97f",
			MarkdownHorizontalRule:  "#a5adcb",
			MarkdownListItem:        "#8aadf4",
			MarkdownListEnumeration: "#91d7e3",
			MarkdownImage:           "#8aadf4",
			MarkdownImageText:       "#91d7e3",
			MarkdownCodeBlock:       "#cad3f5",
			SyntaxComment:           "#939ab7",
			SyntaxKeyword:           "#c6a0f6",
			SyntaxFunction:          "#8aadf4",
			SyntaxVariable:          "#ed8796",
			SyntaxString:            "#a6da95",
			SyntaxNumber:            "#f5a97f",
			SyntaxType:              "#eed49f",
			SyntaxOperator:          "#91d7e3",
			SyntaxPunctuation:       "#cad3f5",
		},
	},
	"cobalt2": {
		Dark: ThemePalette{
			Name:                    "cobalt2",
			Mode:                    "dark",
			Primary:                 "#0088ff",
			Secondary:               "#9a5feb",
			Accent:                  "#2affdf",
			Background:              "#193549",
			BackgroundPanel:         "#122738",
			BackgroundElement:       "#1f4662",
			PopupBg:                 "#1f4662",
			Text:                    "#ffffff",
			TextMuted:               "#adb7c9",
			Border:                  "#1f4662",
			BorderActive:            "#0088ff",
			BorderSubtle:            "#0e1e2e",
			DiffAdded:               "#9eff80",
			DiffRemoved:             "#ff0088",
			DiffContext:             "#adb7c9",
			DiffHunkHeader:          "#2affdf",
			DiffHighlightAdded:      "#b9ff9f",
			DiffHighlightRemoved:    "#ff5fb3",
			DiffAddedBg:             "#1a3a2a",
			DiffRemovedBg:           "#3a1a2a",
			DiffContextBg:           "#122738",
			DiffLineNumber:          "#adb7c9",
			DiffAddedLineNumberBg:   "#1a3a2a",
			DiffRemovedLineNumberBg: "#3a1a2a",
			Error:                   "#ff0088",
			Warning:                 "#ffc600",
			Success:                 "#9eff80",
			Info:                    "#ff9d00",
			MarkdownText:            "#ffffff",
			MarkdownHeading:         "#ffc600",
			MarkdownLink:            "#0088ff",
			MarkdownLinkText:        "#2affdf",
			MarkdownCode:            "#9eff80",
			MarkdownBlockQuote:      "#adb7c9",
			MarkdownEmph:            "#ff9d00",
			MarkdownStrong:          "#ff628c",
			MarkdownHorizontalRule:  "#2d5a7b",
			MarkdownListItem:        "#0088ff",
			MarkdownListEnumeration: "#2affdf",
			MarkdownImage:           "#0088ff",
			MarkdownImageText:       "#2affdf",
			MarkdownCodeBlock:       "#ffffff",
			SyntaxComment:           "#0088ff",
			SyntaxKeyword:           "#ff9d00",
			SyntaxFunction:          "#ffc600",
			SyntaxVariable:          "#ffffff",
			SyntaxString:            "#9eff80",
			SyntaxNumber:            "#ff628c",
			SyntaxType:              "#2affdf",
			SyntaxOperator:          "#ff9d00",
			SyntaxPunctuation:       "#ffffff",
		},
		Light: ThemePalette{
			Name:                    "cobalt2",
			Mode:                    "light",
			Primary:                 "#0066cc",
			Secondary:               "#7c4dff",
			Accent:                  "#00acc1",
			Background:              "#ffffff",
			BackgroundPanel:         "#f5f7fa",
			BackgroundElement:       "#e8ecf1",
			PopupBg:                 "#e8ecf1",
			Text:                    "#193549",
			TextMuted:               "#5c6b7d",
			Border:                  "#d3dae3",
			BorderActive:            "#0066cc",
			BorderSubtle:            "#e8ecf1",
			DiffAdded:               "#4caf50",
			DiffRemoved:             "#e91e63",
			DiffContext:             "#5c6b7d",
			DiffHunkHeader:          "#00acc1",
			DiffHighlightAdded:      "#4caf50",
			DiffHighlightRemoved:    "#e91e63",
			DiffAddedBg:             "#e8f5e9",
			DiffRemovedBg:           "#ffebee",
			DiffContextBg:           "#f5f7fa",
			DiffLineNumber:          "#5c6b7d",
			DiffAddedLineNumberBg:   "#e8f5e9",
			DiffRemovedLineNumberBg: "#ffebee",
			Error:                   "#e91e63",
			Warning:                 "#ff9800",
			Success:                 "#4caf50",
			Info:                    "#ff5722",
			MarkdownText:            "#193549",
			MarkdownHeading:         "#ff9800",
			MarkdownLink:            "#0066cc",
			MarkdownLinkText:        "#00acc1",
			MarkdownCode:            "#4caf50",
			MarkdownBlockQuote:      "#5c6b7d",
			MarkdownEmph:            "#ff5722",
			MarkdownStrong:          "#e91e63",
			MarkdownHorizontalRule:  "#d3dae3",
			MarkdownListItem:        "#0066cc",
			MarkdownListEnumeration: "#00acc1",
			MarkdownImage:           "#0066cc",
			MarkdownImageText:       "#00acc1",
			MarkdownCodeBlock:       "#193549",
			SyntaxComment:           "#5c6b7d",
			SyntaxKeyword:           "#ff5722",
			SyntaxFunction:          "#ff9800",
			SyntaxVariable:          "#193549",
			SyntaxString:            "#4caf50",
			SyntaxNumber:            "#e91e63",
			SyntaxType:              "#00acc1",
			SyntaxOperator:          "#ff5722",
			SyntaxPunctuation:       "#193549",
		},
	},
	"cursor": {
		Dark: ThemePalette{
			Name:                    "cursor",
			Mode:                    "dark",
			Primary:                 "#88c0d0",
			Secondary:               "#81a1c1",
			Accent:                  "#88c0d0",
			Background:              "#181818",
			BackgroundPanel:         "#141414",
			BackgroundElement:       "#262626",
			PopupBg:                 "#262626",
			Text:                    "#e4e4e4",
			TextMuted:               "#e4e4e45e",
			Border:                  "#e4e4e413",
			BorderActive:            "#88c0d0",
			BorderSubtle:            "#0f0f0f",
			DiffAdded:               "#3fa266",
			DiffRemoved:             "#e34671",
			DiffContext:             "#e4e4e45e",
			DiffHunkHeader:          "#e4e4e45e",
			DiffHighlightAdded:      "#70b489",
			DiffHighlightRemoved:    "#fc6b83",
			DiffAddedBg:             "#3fa26633",
			DiffRemovedBg:           "#b8004933",
			DiffContextBg:           "#141414",
			DiffLineNumber:          "#eeeeee87",
			DiffAddedLineNumberBg:   "#3fa26633",
			DiffRemovedLineNumberBg: "#b8004933",
			Error:                   "#e34671",
			Warning:                 "#f1b467",
			Success:                 "#3fa266",
			Info:                    "#81a1c1",
			MarkdownText:            "#e4e4e4",
			MarkdownHeading:         "#aaa0fa",
			MarkdownLink:            "#82d2ce",
			MarkdownLinkText:        "#81a1c1",
			MarkdownCode:            "#e394dc",
			MarkdownBlockQuote:      "#e4e4e45e",
			MarkdownEmph:            "#82d2ce",
			MarkdownStrong:          "#f8c762",
			MarkdownHorizontalRule:  "#e4e4e45e",
			MarkdownListItem:        "#e4e4e4",
			MarkdownListEnumeration: "#88c0d0",
			MarkdownImage:           "#88c0d0",
			MarkdownImageText:       "#81a1c1",
			MarkdownCodeBlock:       "#e4e4e4",
			SyntaxComment:           "#e4e4e45e",
			SyntaxKeyword:           "#82d2ce",
			SyntaxFunction:          "#efb080",
			SyntaxVariable:          "#e4e4e4",
			SyntaxString:            "#e394dc",
			SyntaxNumber:            "#f8c762",
			SyntaxType:              "#efb080",
			SyntaxOperator:          "#e4e4e4",
			SyntaxPunctuation:       "#e4e4e4",
		},
		Light: ThemePalette{
			Name:                    "cursor",
			Mode:                    "light",
			Primary:                 "#6f9ba6",
			Secondary:               "#3c7cab",
			Accent:                  "#6f9ba6",
			Background:              "#fcfcfc",
			BackgroundPanel:         "#f3f3f3",
			BackgroundElement:       "#ededed",
			PopupBg:                 "#ededed",
			Text:                    "#141414",
			TextMuted:               "#141414ad",
			Border:                  "#14141413",
			BorderActive:            "#6f9ba6",
			BorderSubtle:            "#e0e0e0",
			DiffAdded:               "#1f8a65",
			DiffRemoved:             "#cf2d56",
			DiffContext:             "#141414ad",
			DiffHunkHeader:          "#141414ad",
			DiffHighlightAdded:      "#55a583",
			DiffHighlightRemoved:    "#e75e78",
			DiffAddedBg:             "#1f8a651f",
			DiffRemovedBg:           "#cf2d5614",
			DiffContextBg:           "#f3f3f3",
			DiffLineNumber:          "#141414ad",
			DiffAddedLineNumberBg:   "#1f8a651f",
			DiffRemovedLineNumberBg: "#cf2d5614",
			Error:                   "#cf2d56",
			Warning:                 "#db704b",
			Success:                 "#1f8a65",
			Info:                    "#3c7cab",
			MarkdownText:            "#141414",
			MarkdownHeading:         "#206595",
			MarkdownLink:            "#206595",
			MarkdownLinkText:        "#141414ad",
			MarkdownCode:            "#1f8a65",
			MarkdownBlockQuote:      "#141414ad",
			MarkdownEmph:            "#141414",
			MarkdownStrong:          "#141414",
			MarkdownHorizontalRule:  "#141414ad",
			MarkdownListItem:        "#141414",
			MarkdownListEnumeration: "#141414ad",
			MarkdownImage:           "#206595",
			MarkdownImageText:       "#141414ad",
			MarkdownCodeBlock:       "#141414",
			SyntaxComment:           "#141414ad",
			SyntaxKeyword:           "#b3003f",
			SyntaxFunction:          "#db704b",
			SyntaxVariable:          "#141414",
			SyntaxString:            "#9e94d5",
			SyntaxNumber:            "#b8448b",
			SyntaxType:              "#206595",
			SyntaxOperator:          "#141414",
			SyntaxPunctuation:       "#141414",
		},
	},
	"dracula": {
		Dark: ThemePalette{
			Name:                    "dracula",
			Mode:                    "dark",
			Primary:                 "#bd93f9",
			Secondary:               "#ff79c6",
			Accent:                  "#8be9fd",
			Background:              "#282a36",
			BackgroundPanel:         "#21222c",
			BackgroundElement:       "#44475a",
			PopupBg:                 "#44475a",
			Text:                    "#f8f8f2",
			TextMuted:               "#6272a4",
			Border:                  "#44475a",
			BorderActive:            "#bd93f9",
			BorderSubtle:            "#191a21",
			DiffAdded:               "#50fa7b",
			DiffRemoved:             "#ff5555",
			DiffContext:             "#6272a4",
			DiffHunkHeader:          "#6272a4",
			DiffHighlightAdded:      "#50fa7b",
			DiffHighlightRemoved:    "#ff5555",
			DiffAddedBg:             "#1a3a1a",
			DiffRemovedBg:           "#3a1a1a",
			DiffContextBg:           "#21222c",
			DiffLineNumber:          "#989aa4",
			DiffAddedLineNumberBg:   "#1a3a1a",
			DiffRemovedLineNumberBg: "#3a1a1a",
			Error:                   "#ff5555",
			Warning:                 "#f1fa8c",
			Success:                 "#50fa7b",
			Info:                    "#ffb86c",
			MarkdownText:            "#f8f8f2",
			MarkdownHeading:         "#bd93f9",
			MarkdownLink:            "#8be9fd",
			MarkdownLinkText:        "#ff79c6",
			MarkdownCode:            "#50fa7b",
			MarkdownBlockQuote:      "#6272a4",
			MarkdownEmph:            "#f1fa8c",
			MarkdownStrong:          "#ffb86c",
			MarkdownHorizontalRule:  "#6272a4",
			MarkdownListItem:        "#bd93f9",
			MarkdownListEnumeration: "#8be9fd",
			MarkdownImage:           "#8be9fd",
			MarkdownImageText:       "#ff79c6",
			MarkdownCodeBlock:       "#f8f8f2",
			SyntaxComment:           "#6272a4",
			SyntaxKeyword:           "#ff79c6",
			SyntaxFunction:          "#50fa7b",
			SyntaxVariable:          "#f8f8f2",
			SyntaxString:            "#f1fa8c",
			SyntaxNumber:            "#bd93f9",
			SyntaxType:              "#8be9fd",
			SyntaxOperator:          "#ff79c6",
			SyntaxPunctuation:       "#f8f8f2",
		},
		Light: ThemePalette{
			Name:                    "dracula",
			Mode:                    "light",
			Primary:                 "#bd93f9",
			Secondary:               "#ff79c6",
			Accent:                  "#8be9fd",
			Background:              "#f8f8f2",
			BackgroundPanel:         "#e8e8e2",
			BackgroundElement:       "#d8d8d2",
			PopupBg:                 "#d8d8d2",
			Text:                    "#282a36",
			TextMuted:               "#6272a4",
			Border:                  "#c8c8c2",
			BorderActive:            "#bd93f9",
			BorderSubtle:            "#e0e0e0",
			DiffAdded:               "#50fa7b",
			DiffRemoved:             "#ff5555",
			DiffContext:             "#6272a4",
			DiffHunkHeader:          "#6272a4",
			DiffHighlightAdded:      "#50fa7b",
			DiffHighlightRemoved:    "#ff5555",
			DiffAddedBg:             "#e0ffe0",
			DiffRemovedBg:           "#ffe0e0",
			DiffContextBg:           "#e8e8e2",
			DiffLineNumber:          "#686865",
			DiffAddedLineNumberBg:   "#e0ffe0",
			DiffRemovedLineNumberBg: "#ffe0e0",
			Error:                   "#ff5555",
			Warning:                 "#f1fa8c",
			Success:                 "#50fa7b",
			Info:                    "#ffb86c",
			MarkdownText:            "#282a36",
			MarkdownHeading:         "#bd93f9",
			MarkdownLink:            "#8be9fd",
			MarkdownLinkText:        "#ff79c6",
			MarkdownCode:            "#50fa7b",
			MarkdownBlockQuote:      "#6272a4",
			MarkdownEmph:            "#f1fa8c",
			MarkdownStrong:          "#ffb86c",
			MarkdownHorizontalRule:  "#6272a4",
			MarkdownListItem:        "#bd93f9",
			MarkdownListEnumeration: "#8be9fd",
			MarkdownImage:           "#8be9fd",
			MarkdownImageText:       "#ff79c6",
			MarkdownCodeBlock:       "#282a36",
			SyntaxComment:           "#6272a4",
			SyntaxKeyword:           "#ff79c6",
			SyntaxFunction:          "#50fa7b",
			SyntaxVariable:          "#282a36",
			SyntaxString:            "#f1fa8c",
			SyntaxNumber:            "#bd93f9",
			SyntaxType:              "#8be9fd",
			SyntaxOperator:          "#ff79c6",
			SyntaxPunctuation:       "#282a36",
		},
	},
	"everforest": {
		Dark: ThemePalette{
			Name:                    "everforest",
			Mode:                    "dark",
			Primary:                 "#a7c080",
			Secondary:               "#7fbbb3",
			Accent:                  "#d699b6",
			Background:              "#2d353b",
			BackgroundPanel:         "#333c43",
			BackgroundElement:       "#343f44",
			PopupBg:                 "#343f44",
			Text:                    "#d3c6aa",
			TextMuted:               "#7a8478",
			Border:                  "#859289",
			BorderActive:            "#9da9a0",
			BorderSubtle:            "#7a8478",
			DiffAdded:               "#4fd6be",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#828bb8",
			DiffHunkHeader:          "#828bb8",
			DiffHighlightAdded:      "#b8db87",
			DiffHighlightRemoved:    "#e26a75",
			DiffAddedBg:             "#20303b",
			DiffRemovedBg:           "#37222c",
			DiffContextBg:           "#333c43",
			DiffLineNumber:          "#a0a5a7",
			DiffAddedLineNumberBg:   "#1b2b34",
			DiffRemovedLineNumberBg: "#2d1f26",
			Error:                   "#e67e80",
			Warning:                 "#e69875",
			Success:                 "#a7c080",
			Info:                    "#83c092",
			MarkdownText:            "#d3c6aa",
			MarkdownHeading:         "#d699b6",
			MarkdownLink:            "#a7c080",
			MarkdownLinkText:        "#83c092",
			MarkdownCode:            "#a7c080",
			MarkdownBlockQuote:      "#dbbc7f",
			MarkdownEmph:            "#dbbc7f",
			MarkdownStrong:          "#e69875",
			MarkdownHorizontalRule:  "#7a8478",
			MarkdownListItem:        "#a7c080",
			MarkdownListEnumeration: "#83c092",
			MarkdownImage:           "#a7c080",
			MarkdownImageText:       "#83c092",
			MarkdownCodeBlock:       "#d3c6aa",
			SyntaxComment:           "#7a8478",
			SyntaxKeyword:           "#d699b6",
			SyntaxFunction:          "#a7c080",
			SyntaxVariable:          "#e67e80",
			SyntaxString:            "#a7c080",
			SyntaxNumber:            "#e69875",
			SyntaxType:              "#dbbc7f",
			SyntaxOperator:          "#83c092",
			SyntaxPunctuation:       "#d3c6aa",
		},
		Light: ThemePalette{
			Name:                    "everforest",
			Mode:                    "light",
			Primary:                 "#8da101",
			Secondary:               "#3a94c5",
			Accent:                  "#df69ba",
			Background:              "#fdf6e3",
			BackgroundPanel:         "#efebd4",
			BackgroundElement:       "#f4f0d9",
			PopupBg:                 "#f4f0d9",
			Text:                    "#5c6a72",
			TextMuted:               "#a6b0a0",
			Border:                  "#939f91",
			BorderActive:            "#829181",
			BorderSubtle:            "#a6b0a0",
			DiffAdded:               "#1e725c",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#7086b5",
			DiffHunkHeader:          "#7086b5",
			DiffHighlightAdded:      "#4db380",
			DiffHighlightRemoved:    "#f52a65",
			DiffAddedBg:             "#d5e5d5",
			DiffRemovedBg:           "#f7d8db",
			DiffContextBg:           "#efebd4",
			DiffLineNumber:          "#5b5951",
			DiffAddedLineNumberBg:   "#c5d5c5",
			DiffRemovedLineNumberBg: "#e7c8cb",
			Error:                   "#f85552",
			Warning:                 "#f57d26",
			Success:                 "#8da101",
			Info:                    "#35a77c",
			MarkdownText:            "#5c6a72",
			MarkdownHeading:         "#df69ba",
			MarkdownLink:            "#8da101",
			MarkdownLinkText:        "#35a77c",
			MarkdownCode:            "#8da101",
			MarkdownBlockQuote:      "#dfa000",
			MarkdownEmph:            "#dfa000",
			MarkdownStrong:          "#f57d26",
			MarkdownHorizontalRule:  "#a6b0a0",
			MarkdownListItem:        "#8da101",
			MarkdownListEnumeration: "#35a77c",
			MarkdownImage:           "#8da101",
			MarkdownImageText:       "#35a77c",
			MarkdownCodeBlock:       "#5c6a72",
			SyntaxComment:           "#a6b0a0",
			SyntaxKeyword:           "#df69ba",
			SyntaxFunction:          "#8da101",
			SyntaxVariable:          "#f85552",
			SyntaxString:            "#8da101",
			SyntaxNumber:            "#f57d26",
			SyntaxType:              "#dfa000",
			SyntaxOperator:          "#35a77c",
			SyntaxPunctuation:       "#5c6a72",
		},
	},
	"flexoki": {
		Dark: ThemePalette{
			Name:                    "flexoki",
			Mode:                    "dark",
			Primary:                 "#da702c",
			Secondary:               "#4385be",
			Accent:                  "#8b7ec8",
			Background:              "#100f0f",
			BackgroundPanel:         "#1c1b1a",
			BackgroundElement:       "#282726",
			PopupBg:                 "#282726",
			Text:                    "#cecdc3",
			TextMuted:               "#6f6e69",
			Border:                  "#575653",
			BorderActive:            "#6f6e69",
			BorderSubtle:            "#403e3c",
			DiffAdded:               "#879a39",
			DiffRemoved:             "#d14d41",
			DiffContext:             "#6f6e69",
			DiffHunkHeader:          "#4385be",
			DiffHighlightAdded:      "#879a39",
			DiffHighlightRemoved:    "#d14d41",
			DiffAddedBg:             "#1a2d1a",
			DiffRemovedBg:           "#2d1a1a",
			DiffContextBg:           "#1c1b1a",
			DiffLineNumber:          "#888883",
			DiffAddedLineNumberBg:   "#152515",
			DiffRemovedLineNumberBg: "#251515",
			Error:                   "#d14d41",
			Warning:                 "#da702c",
			Success:                 "#879a39",
			Info:                    "#3aa99f",
			MarkdownText:            "#cecdc3",
			MarkdownHeading:         "#8b7ec8",
			MarkdownLink:            "#4385be",
			MarkdownLinkText:        "#3aa99f",
			MarkdownCode:            "#3aa99f",
			MarkdownBlockQuote:      "#d0a215",
			MarkdownEmph:            "#d0a215",
			MarkdownStrong:          "#da702c",
			MarkdownHorizontalRule:  "#6f6e69",
			MarkdownListItem:        "#da702c",
			MarkdownListEnumeration: "#3aa99f",
			MarkdownImage:           "#ce5d97",
			MarkdownImageText:       "#3aa99f",
			MarkdownCodeBlock:       "#cecdc3",
			SyntaxComment:           "#6f6e69",
			SyntaxKeyword:           "#879a39",
			SyntaxFunction:          "#da702c",
			SyntaxVariable:          "#4385be",
			SyntaxString:            "#3aa99f",
			SyntaxNumber:            "#8b7ec8",
			SyntaxType:              "#d0a215",
			SyntaxOperator:          "#b7b5ac",
			SyntaxPunctuation:       "#b7b5ac",
		},
		Light: ThemePalette{
			Name:                    "flexoki",
			Mode:                    "light",
			Primary:                 "#205ea6",
			Secondary:               "#5e409d",
			Accent:                  "#bc5215",
			Background:              "#fffcf0",
			BackgroundPanel:         "#f2f0e5",
			BackgroundElement:       "#e6e4d9",
			PopupBg:                 "#e6e4d9",
			Text:                    "#100f0f",
			TextMuted:               "#6f6e69",
			Border:                  "#b7b5ac",
			BorderActive:            "#878580",
			BorderSubtle:            "#cecdc3",
			DiffAdded:               "#66800b",
			DiffRemoved:             "#af3029",
			DiffContext:             "#6f6e69",
			DiffHunkHeader:          "#205ea6",
			DiffHighlightAdded:      "#66800b",
			DiffHighlightRemoved:    "#af3029",
			DiffAddedBg:             "#d5e5d5",
			DiffRemovedBg:           "#f7d8db",
			DiffContextBg:           "#f2f0e5",
			DiffLineNumber:          "#5a5955",
			DiffAddedLineNumberBg:   "#c5d5c5",
			DiffRemovedLineNumberBg: "#e7c8cb",
			Error:                   "#af3029",
			Warning:                 "#bc5215",
			Success:                 "#66800b",
			Info:                    "#24837b",
			MarkdownText:            "#100f0f",
			MarkdownHeading:         "#5e409d",
			MarkdownLink:            "#205ea6",
			MarkdownLinkText:        "#24837b",
			MarkdownCode:            "#24837b",
			MarkdownBlockQuote:      "#ad8301",
			MarkdownEmph:            "#ad8301",
			MarkdownStrong:          "#bc5215",
			MarkdownHorizontalRule:  "#6f6e69",
			MarkdownListItem:        "#bc5215",
			MarkdownListEnumeration: "#24837b",
			MarkdownImage:           "#a02f6f",
			MarkdownImageText:       "#24837b",
			MarkdownCodeBlock:       "#100f0f",
			SyntaxComment:           "#6f6e69",
			SyntaxKeyword:           "#66800b",
			SyntaxFunction:          "#bc5215",
			SyntaxVariable:          "#205ea6",
			SyntaxString:            "#24837b",
			SyntaxNumber:            "#5e409d",
			SyntaxType:              "#ad8301",
			SyntaxOperator:          "#6f6e69",
			SyntaxPunctuation:       "#6f6e69",
		},
	},
	"github": {
		Dark: ThemePalette{
			Name:                    "github",
			Mode:                    "dark",
			Primary:                 "#58a6ff",
			Secondary:               "#bc8cff",
			Accent:                  "#39c5cf",
			Background:              "#0d1117",
			BackgroundPanel:         "#010409",
			BackgroundElement:       "#161b22",
			PopupBg:                 "#161b22",
			Text:                    "#c9d1d9",
			TextMuted:               "#8b949e",
			Border:                  "#30363d",
			BorderActive:            "#58a6ff",
			BorderSubtle:            "#21262d",
			DiffAdded:               "#3fb950",
			DiffRemoved:             "#f85149",
			DiffContext:             "#8b949e",
			DiffHunkHeader:          "#58a6ff",
			DiffHighlightAdded:      "#3fb950",
			DiffHighlightRemoved:    "#f85149",
			DiffAddedBg:             "#033a16",
			DiffRemovedBg:           "#67060c",
			DiffContextBg:           "#010409",
			DiffLineNumber:          "#95999e",
			DiffAddedLineNumberBg:   "#033a16",
			DiffRemovedLineNumberBg: "#67060c",
			Error:                   "#f85149",
			Warning:                 "#e3b341",
			Success:                 "#3fb950",
			Info:                    "#d29922",
			MarkdownText:            "#c9d1d9",
			MarkdownHeading:         "#58a6ff",
			MarkdownLink:            "#58a6ff",
			MarkdownLinkText:        "#39c5cf",
			MarkdownCode:            "#ff7b72",
			MarkdownBlockQuote:      "#8b949e",
			MarkdownEmph:            "#e3b341",
			MarkdownStrong:          "#d29922",
			MarkdownHorizontalRule:  "#30363d",
			MarkdownListItem:        "#58a6ff",
			MarkdownListEnumeration: "#39c5cf",
			MarkdownImage:           "#58a6ff",
			MarkdownImageText:       "#39c5cf",
			MarkdownCodeBlock:       "#c9d1d9",
			SyntaxComment:           "#8b949e",
			SyntaxKeyword:           "#ff7b72",
			SyntaxFunction:          "#bc8cff",
			SyntaxVariable:          "#d29922",
			SyntaxString:            "#39c5cf",
			SyntaxNumber:            "#58a6ff",
			SyntaxType:              "#d29922",
			SyntaxOperator:          "#ff7b72",
			SyntaxPunctuation:       "#c9d1d9",
		},
		Light: ThemePalette{
			Name:                    "github",
			Mode:                    "light",
			Primary:                 "#0969da",
			Secondary:               "#8250df",
			Accent:                  "#1b7c83",
			Background:              "#ffffff",
			BackgroundPanel:         "#f6f8fa",
			BackgroundElement:       "#f0f3f6",
			PopupBg:                 "#f0f3f6",
			Text:                    "#24292f",
			TextMuted:               "#57606a",
			Border:                  "#d0d7de",
			BorderActive:            "#0969da",
			BorderSubtle:            "#d8dee4",
			DiffAdded:               "#1a7f37",
			DiffRemoved:             "#cf222e",
			DiffContext:             "#57606a",
			DiffHunkHeader:          "#0969da",
			DiffHighlightAdded:      "#1a7f37",
			DiffHighlightRemoved:    "#cf222e",
			DiffAddedBg:             "#dafbe1",
			DiffRemovedBg:           "#ffebe9",
			DiffContextBg:           "#f6f8fa",
			DiffLineNumber:          "#57606a",
			DiffAddedLineNumberBg:   "#dafbe1",
			DiffRemovedLineNumberBg: "#ffebe9",
			Error:                   "#cf222e",
			Warning:                 "#9a6700",
			Success:                 "#1a7f37",
			Info:                    "#bc4c00",
			MarkdownText:            "#24292f",
			MarkdownHeading:         "#0969da",
			MarkdownLink:            "#0969da",
			MarkdownLinkText:        "#1b7c83",
			MarkdownCode:            "#bf3989",
			MarkdownBlockQuote:      "#57606a",
			MarkdownEmph:            "#9a6700",
			MarkdownStrong:          "#bc4c00",
			MarkdownHorizontalRule:  "#d0d7de",
			MarkdownListItem:        "#0969da",
			MarkdownListEnumeration: "#1b7c83",
			MarkdownImage:           "#0969da",
			MarkdownImageText:       "#1b7c83",
			MarkdownCodeBlock:       "#24292f",
			SyntaxComment:           "#57606a",
			SyntaxKeyword:           "#cf222e",
			SyntaxFunction:          "#8250df",
			SyntaxVariable:          "#bc4c00",
			SyntaxString:            "#0969da",
			SyntaxNumber:            "#1b7c83",
			SyntaxType:              "#bc4c00",
			SyntaxOperator:          "#cf222e",
			SyntaxPunctuation:       "#24292f",
		},
	},
	"gruvbox": {
		Dark: ThemePalette{
			Name:                    "gruvbox",
			Mode:                    "dark",
			Primary:                 "#83a598",
			Secondary:               "#d3869b",
			Accent:                  "#8ec07c",
			Background:              "#282828",
			BackgroundPanel:         "#3c3836",
			BackgroundElement:       "#504945",
			PopupBg:                 "#504945",
			Text:                    "#ebdbb2",
			TextMuted:               "#928374",
			Border:                  "#665c54",
			BorderActive:            "#ebdbb2",
			BorderSubtle:            "#504945",
			DiffAdded:               "#98971a",
			DiffRemoved:             "#cc241d",
			DiffContext:             "#928374",
			DiffHunkHeader:          "#689d6a",
			DiffHighlightAdded:      "#b8bb26",
			DiffHighlightRemoved:    "#fb4934",
			DiffAddedBg:             "#32302f",
			DiffRemovedBg:           "#322929",
			DiffContextBg:           "#3c3836",
			DiffLineNumber:          "#a8a29e",
			DiffAddedLineNumberBg:   "#2a2827",
			DiffRemovedLineNumberBg: "#2a2222",
			Error:                   "#fb4934",
			Warning:                 "#fe8019",
			Success:                 "#b8bb26",
			Info:                    "#fabd2f",
			MarkdownText:            "#ebdbb2",
			MarkdownHeading:         "#83a598",
			MarkdownLink:            "#8ec07c",
			MarkdownLinkText:        "#b8bb26",
			MarkdownCode:            "#fabd2f",
			MarkdownBlockQuote:      "#928374",
			MarkdownEmph:            "#d3869b",
			MarkdownStrong:          "#fe8019",
			MarkdownHorizontalRule:  "#928374",
			MarkdownListItem:        "#83a598",
			MarkdownListEnumeration: "#8ec07c",
			MarkdownImage:           "#8ec07c",
			MarkdownImageText:       "#b8bb26",
			MarkdownCodeBlock:       "#ebdbb2",
			SyntaxComment:           "#928374",
			SyntaxKeyword:           "#fb4934",
			SyntaxFunction:          "#b8bb26",
			SyntaxVariable:          "#83a598",
			SyntaxString:            "#fabd2f",
			SyntaxNumber:            "#d3869b",
			SyntaxType:              "#8ec07c",
			SyntaxOperator:          "#fe8019",
			SyntaxPunctuation:       "#ebdbb2",
		},
		Light: ThemePalette{
			Name:                    "gruvbox",
			Mode:                    "light",
			Primary:                 "#076678",
			Secondary:               "#8f3f71",
			Accent:                  "#427b58",
			Background:              "#fbf1c7",
			BackgroundPanel:         "#ebdbb2",
			BackgroundElement:       "#d5c4a1",
			PopupBg:                 "#d5c4a1",
			Text:                    "#3c3836",
			TextMuted:               "#7c6f64",
			Border:                  "#bdae93",
			BorderActive:            "#3c3836",
			BorderSubtle:            "#d5c4a1",
			DiffAdded:               "#79740e",
			DiffRemoved:             "#9d0006",
			DiffContext:             "#7c6f64",
			DiffHunkHeader:          "#427b58",
			DiffHighlightAdded:      "#79740e",
			DiffHighlightRemoved:    "#9d0006",
			DiffAddedBg:             "#dcd8a4",
			DiffRemovedBg:           "#e2c7c3",
			DiffContextBg:           "#ebdbb2",
			DiffLineNumber:          "#564f43",
			DiffAddedLineNumberBg:   "#cec99e",
			DiffRemovedLineNumberBg: "#d3bdb9",
			Error:                   "#9d0006",
			Warning:                 "#af3a03",
			Success:                 "#79740e",
			Info:                    "#b57614",
			MarkdownText:            "#3c3836",
			MarkdownHeading:         "#076678",
			MarkdownLink:            "#427b58",
			MarkdownLinkText:        "#79740e",
			MarkdownCode:            "#b57614",
			MarkdownBlockQuote:      "#7c6f64",
			MarkdownEmph:            "#8f3f71",
			MarkdownStrong:          "#af3a03",
			MarkdownHorizontalRule:  "#7c6f64",
			MarkdownListItem:        "#076678",
			MarkdownListEnumeration: "#427b58",
			MarkdownImage:           "#427b58",
			MarkdownImageText:       "#79740e",
			MarkdownCodeBlock:       "#3c3836",
			SyntaxComment:           "#7c6f64",
			SyntaxKeyword:           "#9d0006",
			SyntaxFunction:          "#79740e",
			SyntaxVariable:          "#076678",
			SyntaxString:            "#b57614",
			SyntaxNumber:            "#8f3f71",
			SyntaxType:              "#427b58",
			SyntaxOperator:          "#af3a03",
			SyntaxPunctuation:       "#3c3836",
		},
	},
	"kanagawa": {
		Dark: ThemePalette{
			Name:                    "kanagawa",
			Mode:                    "dark",
			Primary:                 "#7e9cd8",
			Secondary:               "#957fb8",
			Accent:                  "#d27e99",
			Background:              "#1f1f28",
			BackgroundPanel:         "#2a2a37",
			BackgroundElement:       "#363646",
			PopupBg:                 "#363646",
			Text:                    "#dcd7ba",
			TextMuted:               "#727169",
			Border:                  "#54546d",
			BorderActive:            "#c38d9d",
			BorderSubtle:            "#363646",
			DiffAdded:               "#98bb6c",
			DiffRemoved:             "#e82424",
			DiffContext:             "#727169",
			DiffHunkHeader:          "#2d4f67",
			DiffHighlightAdded:      "#a9d977",
			DiffHighlightRemoved:    "#f24a4a",
			DiffAddedBg:             "#252e25",
			DiffRemovedBg:           "#362020",
			DiffContextBg:           "#2a2a37",
			DiffLineNumber:          "#9090a0",
			DiffAddedLineNumberBg:   "#202820",
			DiffRemovedLineNumberBg: "#2d1c1c",
			Error:                   "#e82424",
			Warning:                 "#d7a657",
			Success:                 "#98bb6c",
			Info:                    "#76946a",
			MarkdownText:            "#dcd7ba",
			MarkdownHeading:         "#957fb8",
			MarkdownLink:            "#7e9cd8",
			MarkdownLinkText:        "#76946a",
			MarkdownCode:            "#98bb6c",
			MarkdownBlockQuote:      "#727169",
			MarkdownEmph:            "#c38d9d",
			MarkdownStrong:          "#d7a657",
			MarkdownHorizontalRule:  "#727169",
			MarkdownListItem:        "#7e9cd8",
			MarkdownListEnumeration: "#76946a",
			MarkdownImage:           "#7e9cd8",
			MarkdownImageText:       "#76946a",
			MarkdownCodeBlock:       "#dcd7ba",
			SyntaxComment:           "#727169",
			SyntaxKeyword:           "#957fb8",
			SyntaxFunction:          "#7e9cd8",
			SyntaxVariable:          "#dcd7ba",
			SyntaxString:            "#98bb6c",
			SyntaxNumber:            "#d7a657",
			SyntaxType:              "#c38d9d",
			SyntaxOperator:          "#d27e99",
			SyntaxPunctuation:       "#dcd7ba",
		},
		Light: ThemePalette{
			Name:                    "kanagawa",
			Mode:                    "light",
			Primary:                 "#2d4f67",
			Secondary:               "#957fb8",
			Accent:                  "#d27e99",
			Background:              "#f2e9de",
			BackgroundPanel:         "#eae4d7",
			BackgroundElement:       "#e3dcd2",
			PopupBg:                 "#e3dcd2",
			Text:                    "#54433a",
			TextMuted:               "#9e9389",
			Border:                  "#d4cbbf",
			BorderActive:            "#c38d9d",
			BorderSubtle:            "#dcd4c9",
			DiffAdded:               "#98bb6c",
			DiffRemoved:             "#e82424",
			DiffContext:             "#9e9389",
			DiffHunkHeader:          "#2d4f67",
			DiffHighlightAdded:      "#89af5b",
			DiffHighlightRemoved:    "#d61f1f",
			DiffAddedBg:             "#eaf3e4",
			DiffRemovedBg:           "#fbe6e6",
			DiffContextBg:           "#eae4d7",
			DiffLineNumber:          "#65615c",
			DiffAddedLineNumberBg:   "#dde8d6",
			DiffRemovedLineNumberBg: "#f2dada",
			Error:                   "#e82424",
			Warning:                 "#d7a657",
			Success:                 "#98bb6c",
			Info:                    "#76946a",
			MarkdownText:            "#54433a",
			MarkdownHeading:         "#957fb8",
			MarkdownLink:            "#2d4f67",
			MarkdownLinkText:        "#76946a",
			MarkdownCode:            "#98bb6c",
			MarkdownBlockQuote:      "#9e9389",
			MarkdownEmph:            "#c38d9d",
			MarkdownStrong:          "#d7a657",
			MarkdownHorizontalRule:  "#9e9389",
			MarkdownListItem:        "#2d4f67",
			MarkdownListEnumeration: "#76946a",
			MarkdownImage:           "#2d4f67",
			MarkdownImageText:       "#76946a",
			MarkdownCodeBlock:       "#54433a",
			SyntaxComment:           "#9e9389",
			SyntaxKeyword:           "#957fb8",
			SyntaxFunction:          "#2d4f67",
			SyntaxVariable:          "#54433a",
			SyntaxString:            "#98bb6c",
			SyntaxNumber:            "#d7a657",
			SyntaxType:              "#c38d9d",
			SyntaxOperator:          "#d27e99",
			SyntaxPunctuation:       "#54433a",
		},
	},
	"lucent-orng": {
		Dark: ThemePalette{
			Name:                    "lucent-orng",
			Mode:                    "dark",
			Primary:                 "#ec5b2b",
			Secondary:               "#ee7948",
			Accent:                  "#fff7f1",
			Background:              "#080808",
			BackgroundPanel:         "#080808",
			BackgroundElement:       "#080808",
			PopupBg:                 "#2a1a1599",
			Text:                    "#eeeeee",
			TextMuted:               "#808080",
			Border:                  "#ec5b2b",
			BorderActive:            "#ee7948",
			BorderSubtle:            "#3c3c3c",
			DiffAdded:               "#6ba1e6",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#828bb8",
			DiffHunkHeader:          "#828bb8",
			DiffHighlightAdded:      "#6ba1e6",
			DiffHighlightRemoved:    "#e26a75",
			DiffLineNumber:          "#808080",
			Error:                   "#e06c75",
			Warning:                 "#ec5b2b",
			Success:                 "#6ba1e6",
			Info:                    "#56b6c2",
			MarkdownText:            "#eeeeee",
			MarkdownHeading:         "#ec5b2b",
			MarkdownLink:            "#ec5b2b",
			MarkdownLinkText:        "#56b6c2",
			MarkdownCode:            "#6ba1e6",
			MarkdownBlockQuote:      "#fff7f1",
			MarkdownEmph:            "#e5c07b",
			MarkdownStrong:          "#ee7948",
			MarkdownHorizontalRule:  "#808080",
			MarkdownListItem:        "#ec5b2b",
			MarkdownListEnumeration: "#56b6c2",
			MarkdownImage:           "#ec5b2b",
			MarkdownImageText:       "#56b6c2",
			MarkdownCodeBlock:       "#eeeeee",
			SyntaxComment:           "#808080",
			SyntaxKeyword:           "#ec5b2b",
			SyntaxFunction:          "#ee7948",
			SyntaxVariable:          "#e06c75",
			SyntaxString:            "#6ba1e6",
			SyntaxNumber:            "#fff7f1",
			SyntaxType:              "#e5c07b",
			SyntaxOperator:          "#56b6c2",
			SyntaxPunctuation:       "#eeeeee",
		},
		Light: ThemePalette{
			Name:                    "lucent-orng",
			Mode:                    "light",
			Primary:                 "#ec5b2b",
			Secondary:               "#ee7948",
			Accent:                  "#c94d24",
			Background:              "#ffffff",
			BackgroundPanel:         "#ffffff",
			BackgroundElement:       "#ffffff",
			PopupBg:                 "#fff5f099",
			Text:                    "#1a1a1a",
			TextMuted:               "#8a8a8a",
			Border:                  "#ec5b2b",
			BorderActive:            "#c94d24",
			BorderSubtle:            "#d4d4d4",
			DiffAdded:               "#0062d1",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#7086b5",
			DiffHunkHeader:          "#7086b5",
			DiffHighlightAdded:      "#0062d1",
			DiffHighlightRemoved:    "#f52a65",
			DiffLineNumber:          "#8a8a8a",
			Error:                   "#d1383d",
			Warning:                 "#ec5b2b",
			Success:                 "#0062d1",
			Info:                    "#318795",
			MarkdownText:            "#1a1a1a",
			MarkdownHeading:         "#ec5b2b",
			MarkdownLink:            "#ec5b2b",
			MarkdownLinkText:        "#318795",
			MarkdownCode:            "#0062d1",
			MarkdownBlockQuote:      "#b0851f",
			MarkdownEmph:            "#b0851f",
			MarkdownStrong:          "#ec5b2b",
			MarkdownHorizontalRule:  "#8a8a8a",
			MarkdownListItem:        "#ec5b2b",
			MarkdownListEnumeration: "#318795",
			MarkdownImage:           "#ec5b2b",
			MarkdownImageText:       "#318795",
			MarkdownCodeBlock:       "#1a1a1a",
			SyntaxComment:           "#8a8a8a",
			SyntaxKeyword:           "#ec5b2b",
			SyntaxFunction:          "#c94d24",
			SyntaxVariable:          "#d1383d",
			SyntaxString:            "#0062d1",
			SyntaxNumber:            "#ec5b2b",
			SyntaxType:              "#b0851f",
			SyntaxOperator:          "#318795",
			SyntaxPunctuation:       "#1a1a1a",
		},
	},
	"material": {
		Dark: ThemePalette{
			Name:                    "material",
			Mode:                    "dark",
			Primary:                 "#82aaff",
			Secondary:               "#c792ea",
			Accent:                  "#89ddff",
			Background:              "#263238",
			BackgroundPanel:         "#1e272c",
			BackgroundElement:       "#37474f",
			PopupBg:                 "#37474f",
			Text:                    "#eeffff",
			TextMuted:               "#546e7a",
			Border:                  "#37474f",
			BorderActive:            "#82aaff",
			BorderSubtle:            "#1e272c",
			DiffAdded:               "#c3e88d",
			DiffRemoved:             "#f07178",
			DiffContext:             "#546e7a",
			DiffHunkHeader:          "#89ddff",
			DiffHighlightAdded:      "#c3e88d",
			DiffHighlightRemoved:    "#f07178",
			DiffAddedBg:             "#2e3c2b",
			DiffRemovedBg:           "#3c2b2b",
			DiffContextBg:           "#1e272c",
			DiffLineNumber:          "#9aa2a6",
			DiffAddedLineNumberBg:   "#2e3c2b",
			DiffRemovedLineNumberBg: "#3c2b2b",
			Error:                   "#f07178",
			Warning:                 "#ffcb6b",
			Success:                 "#c3e88d",
			Info:                    "#ffcb6b",
			MarkdownText:            "#eeffff",
			MarkdownHeading:         "#82aaff",
			MarkdownLink:            "#89ddff",
			MarkdownLinkText:        "#c792ea",
			MarkdownCode:            "#c3e88d",
			MarkdownBlockQuote:      "#546e7a",
			MarkdownEmph:            "#ffcb6b",
			MarkdownStrong:          "#ffcb6b",
			MarkdownHorizontalRule:  "#37474f",
			MarkdownListItem:        "#82aaff",
			MarkdownListEnumeration: "#89ddff",
			MarkdownImage:           "#89ddff",
			MarkdownImageText:       "#c792ea",
			MarkdownCodeBlock:       "#eeffff",
			SyntaxComment:           "#546e7a",
			SyntaxKeyword:           "#c792ea",
			SyntaxFunction:          "#82aaff",
			SyntaxVariable:          "#eeffff",
			SyntaxString:            "#c3e88d",
			SyntaxNumber:            "#ffcb6b",
			SyntaxType:              "#ffcb6b",
			SyntaxOperator:          "#89ddff",
			SyntaxPunctuation:       "#eeffff",
		},
		Light: ThemePalette{
			Name:                    "material",
			Mode:                    "light",
			Primary:                 "#6182b8",
			Secondary:               "#7c4dff",
			Accent:                  "#39adb5",
			Background:              "#fafafa",
			BackgroundPanel:         "#f5f5f5",
			BackgroundElement:       "#e7e7e8",
			PopupBg:                 "#e7e7e8",
			Text:                    "#263238",
			TextMuted:               "#90a4ae",
			Border:                  "#e0e0e0",
			BorderActive:            "#6182b8",
			BorderSubtle:            "#eeeeee",
			DiffAdded:               "#91b859",
			DiffRemoved:             "#e53935",
			DiffContext:             "#90a4ae",
			DiffHunkHeader:          "#39adb5",
			DiffHighlightAdded:      "#91b859",
			DiffHighlightRemoved:    "#e53935",
			DiffAddedBg:             "#e8f5e9",
			DiffRemovedBg:           "#ffebee",
			DiffContextBg:           "#f5f5f5",
			DiffLineNumber:          "#6a6e70",
			DiffAddedLineNumberBg:   "#e8f5e9",
			DiffRemovedLineNumberBg: "#ffebee",
			Error:                   "#e53935",
			Warning:                 "#ffb300",
			Success:                 "#91b859",
			Info:                    "#f4511e",
			MarkdownText:            "#263238",
			MarkdownHeading:         "#6182b8",
			MarkdownLink:            "#39adb5",
			MarkdownLinkText:        "#7c4dff",
			MarkdownCode:            "#91b859",
			MarkdownBlockQuote:      "#90a4ae",
			MarkdownEmph:            "#ffb300",
			MarkdownStrong:          "#f4511e",
			MarkdownHorizontalRule:  "#e0e0e0",
			MarkdownListItem:        "#6182b8",
			MarkdownListEnumeration: "#39adb5",
			MarkdownImage:           "#39adb5",
			MarkdownImageText:       "#7c4dff",
			MarkdownCodeBlock:       "#263238",
			SyntaxComment:           "#90a4ae",
			SyntaxKeyword:           "#7c4dff",
			SyntaxFunction:          "#6182b8",
			SyntaxVariable:          "#263238",
			SyntaxString:            "#91b859",
			SyntaxNumber:            "#f4511e",
			SyntaxType:              "#ffb300",
			SyntaxOperator:          "#39adb5",
			SyntaxPunctuation:       "#263238",
		},
	},
	"matrix": {
		Dark: ThemePalette{
			Name:                    "matrix",
			Mode:                    "dark",
			Primary:                 "#2eff6a",
			Secondary:               "#00efff",
			Accent:                  "#c770ff",
			Background:              "#0a0e0a",
			BackgroundPanel:         "#0e130d",
			BackgroundElement:       "#141c12",
			PopupBg:                 "#141c12",
			Text:                    "#62ff94",
			TextMuted:               "#8ca391",
			Border:                  "#1e2a1b",
			BorderActive:            "#2eff6a",
			BorderSubtle:            "#141c12",
			DiffAdded:               "#1cc24b",
			DiffRemoved:             "#ff4b4b",
			DiffContext:             "#8ca391",
			DiffHunkHeader:          "#30b3ff",
			DiffHighlightAdded:      "#77ffaf",
			DiffHighlightRemoved:    "#ff7171",
			DiffAddedBg:             "#132616",
			DiffRemovedBg:           "#261212",
			DiffContextBg:           "#0e130d",
			DiffLineNumber:          "#8ca391",
			DiffAddedLineNumberBg:   "#0f1b11",
			DiffRemovedLineNumberBg: "#1b1414",
			Error:                   "#ff4b4b",
			Warning:                 "#e6ff57",
			Success:                 "#62ff94",
			Info:                    "#30b3ff",
			MarkdownText:            "#62ff94",
			MarkdownHeading:         "#00efff",
			MarkdownLink:            "#30b3ff",
			MarkdownLinkText:        "#24f6d9",
			MarkdownCode:            "#1cc24b",
			MarkdownBlockQuote:      "#8ca391",
			MarkdownEmph:            "#ffa83d",
			MarkdownStrong:          "#e6ff57",
			MarkdownHorizontalRule:  "#8ca391",
			MarkdownListItem:        "#30b3ff",
			MarkdownListEnumeration: "#24f6d9",
			MarkdownImage:           "#30b3ff",
			MarkdownImageText:       "#24f6d9",
			MarkdownCodeBlock:       "#62ff94",
			SyntaxComment:           "#8ca391",
			SyntaxKeyword:           "#c770ff",
			SyntaxFunction:          "#30b3ff",
			SyntaxVariable:          "#62ff94",
			SyntaxString:            "#1cc24b",
			SyntaxNumber:            "#ffa83d",
			SyntaxType:              "#e6ff57",
			SyntaxOperator:          "#24f6d9",
			SyntaxPunctuation:       "#62ff94",
		},
		Light: ThemePalette{
			Name:                    "matrix",
			Mode:                    "light",
			Primary:                 "#1cc24b",
			Secondary:               "#24f6d9",
			Accent:                  "#c770ff",
			Background:              "#eef3ea",
			BackgroundPanel:         "#e4ebe1",
			BackgroundElement:       "#dae1d7",
			PopupBg:                 "#dae1d7",
			Text:                    "#203022",
			TextMuted:               "#748476",
			Border:                  "#748476",
			BorderActive:            "#1cc24b",
			BorderSubtle:            "#dae1d7",
			DiffAdded:               "#1cc24b",
			DiffRemoved:             "#ff4b4b",
			DiffContext:             "#748476",
			DiffHunkHeader:          "#30b3ff",
			DiffHighlightAdded:      "#5dac7e",
			DiffHighlightRemoved:    "#d53a3a",
			DiffAddedBg:             "#e0efde",
			DiffRemovedBg:           "#f9e5e5",
			DiffContextBg:           "#e4ebe1",
			DiffLineNumber:          "#556156",
			DiffAddedLineNumberBg:   "#d6e7d2",
			DiffRemovedLineNumberBg: "#f2d2d2",
			Error:                   "#ff4b4b",
			Warning:                 "#e6ff57",
			Success:                 "#1cc24b",
			Info:                    "#30b3ff",
			MarkdownText:            "#203022",
			MarkdownHeading:         "#24f6d9",
			MarkdownLink:            "#30b3ff",
			MarkdownLinkText:        "#24f6d9",
			MarkdownCode:            "#1cc24b",
			MarkdownBlockQuote:      "#748476",
			MarkdownEmph:            "#ffa83d",
			MarkdownStrong:          "#e6ff57",
			MarkdownHorizontalRule:  "#748476",
			MarkdownListItem:        "#30b3ff",
			MarkdownListEnumeration: "#24f6d9",
			MarkdownImage:           "#30b3ff",
			MarkdownImageText:       "#24f6d9",
			MarkdownCodeBlock:       "#203022",
			SyntaxComment:           "#748476",
			SyntaxKeyword:           "#c770ff",
			SyntaxFunction:          "#30b3ff",
			SyntaxVariable:          "#203022",
			SyntaxString:            "#1cc24b",
			SyntaxNumber:            "#ffa83d",
			SyntaxType:              "#e6ff57",
			SyntaxOperator:          "#24f6d9",
			SyntaxPunctuation:       "#203022",
		},
	},
	"mercury": {
		Dark: ThemePalette{
			Name:                    "mercury",
			Mode:                    "dark",
			Primary:                 "#8da4f5",
			Secondary:               "#a7b6f8",
			Accent:                  "#8da4f5",
			Background:              "#171721",
			BackgroundPanel:         "#10101a",
			BackgroundElement:       "#272735",
			PopupBg:                 "#272735",
			Text:                    "#dddde5",
			TextMuted:               "#9d9da8",
			Border:                  "#b4b7c81f",
			BorderActive:            "#8da4f5",
			BorderSubtle:            "#b4b7c814",
			DiffAdded:               "#77c599",
			DiffRemoved:             "#fc92b4",
			DiffContext:             "#9d9da8",
			DiffHunkHeader:          "#9d9da8",
			DiffHighlightAdded:      "#77c599",
			DiffHighlightRemoved:    "#fc92b4",
			DiffAddedBg:             "#77c59933",
			DiffRemovedBg:           "#fc92b433",
			DiffContextBg:           "#1e1e2a",
			DiffLineNumber:          "#c3c3cc",
			DiffAddedLineNumberBg:   "#77c59933",
			DiffRemovedLineNumberBg: "#fc92b433",
			Error:                   "#fc92b4",
			Warning:                 "#fc9b6f",
			Success:                 "#77c599",
			Info:                    "#77becf",
			MarkdownText:            "#dddde5",
			MarkdownHeading:         "#ffffff",
			MarkdownLink:            "#8da4f5",
			MarkdownLinkText:        "#a7b6f8",
			MarkdownCode:            "#77c599",
			MarkdownBlockQuote:      "#9d9da8",
			MarkdownEmph:            "#fc9b6f",
			MarkdownStrong:          "#f4f5f9",
			MarkdownHorizontalRule:  "#b4b7c81f",
			MarkdownListItem:        "#ffffff",
			MarkdownListEnumeration: "#8da4f5",
			MarkdownImage:           "#8da4f5",
			MarkdownImageText:       "#a7b6f8",
			MarkdownCodeBlock:       "#dddde5",
			SyntaxComment:           "#9d9da8",
			SyntaxKeyword:           "#8da4f5",
			SyntaxFunction:          "#8da4f5",
			SyntaxVariable:          "#77becf",
			SyntaxString:            "#77c599",
			SyntaxNumber:            "#fc9b6f",
			SyntaxType:              "#77becf",
			SyntaxOperator:          "#8da4f5",
			SyntaxPunctuation:       "#dddde5",
		},
		Light: ThemePalette{
			Name:                    "mercury",
			Mode:                    "light",
			Primary:                 "#5266eb",
			Secondary:               "#465bd1",
			Accent:                  "#8da4f5",
			Background:              "#ffffff",
			BackgroundPanel:         "#fbfcfd",
			BackgroundElement:       "#f4f5f9",
			PopupBg:                 "#f4f5f9",
			Text:                    "#363644",
			TextMuted:               "#70707d",
			Border:                  "#7073931a",
			BorderActive:            "#5266eb",
			BorderSubtle:            "#7073930f",
			DiffAdded:               "#036e43",
			DiffRemoved:             "#b0175f",
			DiffContext:             "#70707d",
			DiffHunkHeader:          "#70707d",
			DiffHighlightAdded:      "#036e43",
			DiffHighlightRemoved:    "#b0175f",
			DiffAddedBg:             "#1885541a",
			DiffRemovedBg:           "#d032751a",
			DiffContextBg:           "#fbfcfd",
			DiffLineNumber:          "#535461",
			DiffAddedLineNumberBg:   "#1885541a",
			DiffRemovedLineNumberBg: "#d032751a",
			Error:                   "#b0175f",
			Warning:                 "#a44200",
			Success:                 "#036e43",
			Info:                    "#007f95",
			MarkdownText:            "#363644",
			MarkdownHeading:         "#1e1e2a",
			MarkdownLink:            "#465bd1",
			MarkdownLinkText:        "#5266eb",
			MarkdownCode:            "#036e43",
			MarkdownBlockQuote:      "#70707d",
			MarkdownEmph:            "#a44200",
			MarkdownStrong:          "#1e1e2a",
			MarkdownHorizontalRule:  "#7073931a",
			MarkdownListItem:        "#1e1e2a",
			MarkdownListEnumeration: "#5266eb",
			MarkdownImage:           "#465bd1",
			MarkdownImageText:       "#5266eb",
			MarkdownCodeBlock:       "#363644",
			SyntaxComment:           "#70707d",
			SyntaxKeyword:           "#465bd1",
			SyntaxFunction:          "#5266eb",
			SyntaxVariable:          "#007f95",
			SyntaxString:            "#036e43",
			SyntaxNumber:            "#a44200",
			SyntaxType:              "#007f95",
			SyntaxOperator:          "#465bd1",
			SyntaxPunctuation:       "#363644",
		},
	},
	"monokai": {
		Dark: ThemePalette{
			Name:                    "monokai",
			Mode:                    "dark",
			Primary:                 "#66d9ef",
			Secondary:               "#ae81ff",
			Accent:                  "#a6e22e",
			Background:              "#272822",
			BackgroundPanel:         "#1e1f1c",
			BackgroundElement:       "#3e3d32",
			PopupBg:                 "#3e3d32",
			Text:                    "#f8f8f2",
			TextMuted:               "#75715e",
			Border:                  "#3e3d32",
			BorderActive:            "#66d9ef",
			BorderSubtle:            "#1e1f1c",
			DiffAdded:               "#a6e22e",
			DiffRemoved:             "#f92672",
			DiffContext:             "#75715e",
			DiffHunkHeader:          "#75715e",
			DiffHighlightAdded:      "#a6e22e",
			DiffHighlightRemoved:    "#f92672",
			DiffAddedBg:             "#1a3a1a",
			DiffRemovedBg:           "#3a1a1a",
			DiffContextBg:           "#1e1f1c",
			DiffLineNumber:          "#9b9b95",
			DiffAddedLineNumberBg:   "#1a3a1a",
			DiffRemovedLineNumberBg: "#3a1a1a",
			Error:                   "#f92672",
			Warning:                 "#e6db74",
			Success:                 "#a6e22e",
			Info:                    "#fd971f",
			MarkdownText:            "#f8f8f2",
			MarkdownHeading:         "#f92672",
			MarkdownLink:            "#66d9ef",
			MarkdownLinkText:        "#ae81ff",
			MarkdownCode:            "#a6e22e",
			MarkdownBlockQuote:      "#75715e",
			MarkdownEmph:            "#e6db74",
			MarkdownStrong:          "#fd971f",
			MarkdownHorizontalRule:  "#75715e",
			MarkdownListItem:        "#66d9ef",
			MarkdownListEnumeration: "#ae81ff",
			MarkdownImage:           "#66d9ef",
			MarkdownImageText:       "#ae81ff",
			MarkdownCodeBlock:       "#f8f8f2",
			SyntaxComment:           "#75715e",
			SyntaxKeyword:           "#f92672",
			SyntaxFunction:          "#a6e22e",
			SyntaxVariable:          "#f8f8f2",
			SyntaxString:            "#e6db74",
			SyntaxNumber:            "#ae81ff",
			SyntaxType:              "#66d9ef",
			SyntaxOperator:          "#f92672",
			SyntaxPunctuation:       "#f8f8f2",
		},
		Light: ThemePalette{
			Name:                    "monokai",
			Mode:                    "light",
			Primary:                 "#66d9ef",
			Secondary:               "#ae81ff",
			Accent:                  "#a6e22e",
			Background:              "#fafafa",
			BackgroundPanel:         "#f0f0f0",
			BackgroundElement:       "#e0e0e0",
			PopupBg:                 "#e0e0e0",
			Text:                    "#272822",
			TextMuted:               "#75715e",
			Border:                  "#d0d0d0",
			BorderActive:            "#66d9ef",
			BorderSubtle:            "#e8e8e8",
			DiffAdded:               "#a6e22e",
			DiffRemoved:             "#f92672",
			DiffContext:             "#75715e",
			DiffHunkHeader:          "#75715e",
			DiffHighlightAdded:      "#a6e22e",
			DiffHighlightRemoved:    "#f92672",
			DiffAddedBg:             "#e0ffe0",
			DiffRemovedBg:           "#ffe0e0",
			DiffContextBg:           "#f0f0f0",
			DiffLineNumber:          "#686868",
			DiffAddedLineNumberBg:   "#e0ffe0",
			DiffRemovedLineNumberBg: "#ffe0e0",
			Error:                   "#f92672",
			Warning:                 "#fd971f",
			Success:                 "#a6e22e",
			Info:                    "#fd971f",
			MarkdownText:            "#272822",
			MarkdownHeading:         "#f92672",
			MarkdownLink:            "#66d9ef",
			MarkdownLinkText:        "#ae81ff",
			MarkdownCode:            "#a6e22e",
			MarkdownBlockQuote:      "#75715e",
			MarkdownEmph:            "#fd971f",
			MarkdownStrong:          "#fd971f",
			MarkdownHorizontalRule:  "#75715e",
			MarkdownListItem:        "#66d9ef",
			MarkdownListEnumeration: "#ae81ff",
			MarkdownImage:           "#66d9ef",
			MarkdownImageText:       "#ae81ff",
			MarkdownCodeBlock:       "#272822",
			SyntaxComment:           "#75715e",
			SyntaxKeyword:           "#f92672",
			SyntaxFunction:          "#a6e22e",
			SyntaxVariable:          "#272822",
			SyntaxString:            "#fd971f",
			SyntaxNumber:            "#ae81ff",
			SyntaxType:              "#66d9ef",
			SyntaxOperator:          "#f92672",
			SyntaxPunctuation:       "#272822",
		},
	},
	"nightowl": {
		Dark: ThemePalette{
			Name:                    "nightowl",
			Mode:                    "dark",
			Primary:                 "#82aaff",
			Secondary:               "#7fdbca",
			Accent:                  "#c792ea",
			Background:              "#011627",
			BackgroundPanel:         "#0b253a",
			BackgroundElement:       "#0b253a",
			PopupBg:                 "#0b253a",
			Text:                    "#d6deeb",
			TextMuted:               "#5f7e97",
			Border:                  "#5f7e97",
			BorderActive:            "#82aaff",
			BorderSubtle:            "#5f7e97",
			DiffAdded:               "#c5e478",
			DiffRemoved:             "#ef5350",
			DiffContext:             "#5f7e97",
			DiffHunkHeader:          "#5f7e97",
			DiffHighlightAdded:      "#c5e478",
			DiffHighlightRemoved:    "#ef5350",
			DiffAddedBg:             "#0a2e1a",
			DiffRemovedBg:           "#2d1b1b",
			DiffContextBg:           "#0b253a",
			DiffLineNumber:          "#7791a6",
			DiffAddedLineNumberBg:   "#0a2e1a",
			DiffRemovedLineNumberBg: "#2d1b1b",
			Error:                   "#ef5350",
			Warning:                 "#ecc48d",
			Success:                 "#c5e478",
			Info:                    "#82aaff",
			MarkdownText:            "#d6deeb",
			MarkdownHeading:         "#82aaff",
			MarkdownLink:            "#7fdbca",
			MarkdownLinkText:        "#82aaff",
			MarkdownCode:            "#c5e478",
			MarkdownBlockQuote:      "#5f7e97",
			MarkdownEmph:            "#c792ea",
			MarkdownStrong:          "#ecc48d",
			MarkdownHorizontalRule:  "#5f7e97",
			MarkdownListItem:        "#82aaff",
			MarkdownListEnumeration: "#7fdbca",
			MarkdownImage:           "#7fdbca",
			MarkdownImageText:       "#82aaff",
			MarkdownCodeBlock:       "#d6deeb",
			SyntaxComment:           "#637777",
			SyntaxKeyword:           "#c792ea",
			SyntaxFunction:          "#82aaff",
			SyntaxVariable:          "#d6deeb",
			SyntaxString:            "#ecc48d",
			SyntaxNumber:            "#f78c6c",
			SyntaxType:              "#c5e478",
			SyntaxOperator:          "#7fdbca",
			SyntaxPunctuation:       "#d6deeb",
		},
		Light: ThemePalette{
			Name:                    "nightowl",
			Mode:                    "light",
			Primary:                 "#82aaff",
			Secondary:               "#7fdbca",
			Accent:                  "#c792ea",
			Background:              "#011627",
			BackgroundPanel:         "#0b253a",
			BackgroundElement:       "#0b253a",
			PopupBg:                 "#0b253a",
			Text:                    "#d6deeb",
			TextMuted:               "#5f7e97",
			Border:                  "#5f7e97",
			BorderActive:            "#82aaff",
			BorderSubtle:            "#5f7e97",
			DiffAdded:               "#c5e478",
			DiffRemoved:             "#ef5350",
			DiffContext:             "#5f7e97",
			DiffHunkHeader:          "#5f7e97",
			DiffHighlightAdded:      "#c5e478",
			DiffHighlightRemoved:    "#ef5350",
			DiffAddedBg:             "#0a2e1a",
			DiffRemovedBg:           "#2d1b1b",
			DiffContextBg:           "#0b253a",
			DiffLineNumber:          "#7791a6",
			DiffAddedLineNumberBg:   "#0a2e1a",
			DiffRemovedLineNumberBg: "#2d1b1b",
			Error:                   "#ef5350",
			Warning:                 "#ecc48d",
			Success:                 "#c5e478",
			Info:                    "#82aaff",
			MarkdownText:            "#d6deeb",
			MarkdownHeading:         "#82aaff",
			MarkdownLink:            "#7fdbca",
			MarkdownLinkText:        "#82aaff",
			MarkdownCode:            "#c5e478",
			MarkdownBlockQuote:      "#5f7e97",
			MarkdownEmph:            "#c792ea",
			MarkdownStrong:          "#ecc48d",
			MarkdownHorizontalRule:  "#5f7e97",
			MarkdownListItem:        "#82aaff",
			MarkdownListEnumeration: "#7fdbca",
			MarkdownImage:           "#7fdbca",
			MarkdownImageText:       "#82aaff",
			MarkdownCodeBlock:       "#d6deeb",
			SyntaxComment:           "#637777",
			SyntaxKeyword:           "#c792ea",
			SyntaxFunction:          "#82aaff",
			SyntaxVariable:          "#d6deeb",
			SyntaxString:            "#ecc48d",
			SyntaxNumber:            "#f78c6c",
			SyntaxType:              "#c5e478",
			SyntaxOperator:          "#7fdbca",
			SyntaxPunctuation:       "#d6deeb",
		},
	},
	"nord": {
		Dark: ThemePalette{
			Name:                    "nord",
			Mode:                    "dark",
			Primary:                 "#88c0d0",
			Secondary:               "#81a1c1",
			Accent:                  "#8fbcbb",
			Background:              "#2e3440",
			BackgroundPanel:         "#3b4252",
			BackgroundElement:       "#434c5e",
			PopupBg:                 "#434c5e",
			Text:                    "#eceff4",
			TextMuted:               "#8b95a7",
			Border:                  "#434c5e",
			BorderActive:            "#4c566a",
			BorderSubtle:            "#434c5e",
			DiffAdded:               "#a3be8c",
			DiffRemoved:             "#bf616a",
			DiffContext:             "#8b95a7",
			DiffHunkHeader:          "#8b95a7",
			DiffHighlightAdded:      "#a3be8c",
			DiffHighlightRemoved:    "#bf616a",
			DiffAddedBg:             "#3b4252",
			DiffRemovedBg:           "#3b4252",
			DiffContextBg:           "#3b4252",
			DiffLineNumber:          "#a9aeb6",
			DiffAddedLineNumberBg:   "#3b4252",
			DiffRemovedLineNumberBg: "#3b4252",
			Error:                   "#bf616a",
			Warning:                 "#d08770",
			Success:                 "#a3be8c",
			Info:                    "#88c0d0",
			MarkdownText:            "#d8dee9",
			MarkdownHeading:         "#88c0d0",
			MarkdownLink:            "#81a1c1",
			MarkdownLinkText:        "#8fbcbb",
			MarkdownCode:            "#a3be8c",
			MarkdownBlockQuote:      "#8b95a7",
			MarkdownEmph:            "#d08770",
			MarkdownStrong:          "#ebcb8b",
			MarkdownHorizontalRule:  "#8b95a7",
			MarkdownListItem:        "#88c0d0",
			MarkdownListEnumeration: "#8fbcbb",
			MarkdownImage:           "#81a1c1",
			MarkdownImageText:       "#8fbcbb",
			MarkdownCodeBlock:       "#d8dee9",
			SyntaxComment:           "#8b95a7",
			SyntaxKeyword:           "#81a1c1",
			SyntaxFunction:          "#88c0d0",
			SyntaxVariable:          "#8fbcbb",
			SyntaxString:            "#a3be8c",
			SyntaxNumber:            "#b48ead",
			SyntaxType:              "#8fbcbb",
			SyntaxOperator:          "#81a1c1",
			SyntaxPunctuation:       "#d8dee9",
		},
		Light: ThemePalette{
			Name:                    "nord",
			Mode:                    "light",
			Primary:                 "#5e81ac",
			Secondary:               "#81a1c1",
			Accent:                  "#8fbcbb",
			Background:              "#eceff4",
			BackgroundPanel:         "#e5e9f0",
			BackgroundElement:       "#d8dee9",
			PopupBg:                 "#d8dee9",
			Text:                    "#2e3440",
			TextMuted:               "#3b4252",
			Border:                  "#4c566a",
			BorderActive:            "#434c5e",
			BorderSubtle:            "#4c566a",
			DiffAdded:               "#a3be8c",
			DiffRemoved:             "#bf616a",
			DiffContext:             "#4c566a",
			DiffHunkHeader:          "#4c566a",
			DiffHighlightAdded:      "#a3be8c",
			DiffHighlightRemoved:    "#bf616a",
			DiffAddedBg:             "#e5e9f0",
			DiffRemovedBg:           "#e5e9f0",
			DiffContextBg:           "#e5e9f0",
			DiffLineNumber:          "#3b4252",
			DiffAddedLineNumberBg:   "#e5e9f0",
			DiffRemovedLineNumberBg: "#e5e9f0",
			Error:                   "#bf616a",
			Warning:                 "#d08770",
			Success:                 "#a3be8c",
			Info:                    "#5e81ac",
			MarkdownText:            "#2e3440",
			MarkdownHeading:         "#5e81ac",
			MarkdownLink:            "#81a1c1",
			MarkdownLinkText:        "#8fbcbb",
			MarkdownCode:            "#a3be8c",
			MarkdownBlockQuote:      "#4c566a",
			MarkdownEmph:            "#d08770",
			MarkdownStrong:          "#ebcb8b",
			MarkdownHorizontalRule:  "#4c566a",
			MarkdownListItem:        "#5e81ac",
			MarkdownListEnumeration: "#8fbcbb",
			MarkdownImage:           "#81a1c1",
			MarkdownImageText:       "#8fbcbb",
			MarkdownCodeBlock:       "#2e3440",
			SyntaxComment:           "#4c566a",
			SyntaxKeyword:           "#81a1c1",
			SyntaxFunction:          "#88c0d0",
			SyntaxVariable:          "#8fbcbb",
			SyntaxString:            "#a3be8c",
			SyntaxNumber:            "#b48ead",
			SyntaxType:              "#8fbcbb",
			SyntaxOperator:          "#81a1c1",
			SyntaxPunctuation:       "#2e3440",
		},
	},
	"one-dark": {
		Dark: ThemePalette{
			Name:                    "one-dark",
			Mode:                    "dark",
			Primary:                 "#61afef",
			Secondary:               "#c678dd",
			Accent:                  "#56b6c2",
			Background:              "#282c34",
			BackgroundPanel:         "#21252b",
			BackgroundElement:       "#353b45",
			PopupBg:                 "#353b45",
			Text:                    "#abb2bf",
			TextMuted:               "#5c6370",
			Border:                  "#393f4a",
			BorderActive:            "#61afef",
			BorderSubtle:            "#2c313a",
			DiffAdded:               "#98c379",
			DiffRemoved:             "#e06c75",
			DiffContext:             "#5c6370",
			DiffHunkHeader:          "#56b6c2",
			DiffHighlightAdded:      "#aad482",
			DiffHighlightRemoved:    "#e8828b",
			DiffAddedBg:             "#2c382b",
			DiffRemovedBg:           "#3a2d2f",
			DiffContextBg:           "#21252b",
			DiffLineNumber:          "#9398a2",
			DiffAddedLineNumberBg:   "#283427",
			DiffRemovedLineNumberBg: "#36292b",
			Error:                   "#e06c75",
			Warning:                 "#e5c07b",
			Success:                 "#98c379",
			Info:                    "#d19a66",
			MarkdownText:            "#abb2bf",
			MarkdownHeading:         "#c678dd",
			MarkdownLink:            "#61afef",
			MarkdownLinkText:        "#56b6c2",
			MarkdownCode:            "#98c379",
			MarkdownBlockQuote:      "#5c6370",
			MarkdownEmph:            "#e5c07b",
			MarkdownStrong:          "#d19a66",
			MarkdownHorizontalRule:  "#5c6370",
			MarkdownListItem:        "#61afef",
			MarkdownListEnumeration: "#56b6c2",
			MarkdownImage:           "#61afef",
			MarkdownImageText:       "#56b6c2",
			MarkdownCodeBlock:       "#abb2bf",
			SyntaxComment:           "#5c6370",
			SyntaxKeyword:           "#c678dd",
			SyntaxFunction:          "#61afef",
			SyntaxVariable:          "#e06c75",
			SyntaxString:            "#98c379",
			SyntaxNumber:            "#d19a66",
			SyntaxType:              "#e5c07b",
			SyntaxOperator:          "#56b6c2",
			SyntaxPunctuation:       "#abb2bf",
		},
		Light: ThemePalette{
			Name:                    "one-dark",
			Mode:                    "light",
			Primary:                 "#4078f2",
			Secondary:               "#a626a4",
			Accent:                  "#0184bc",
			Background:              "#fafafa",
			BackgroundPanel:         "#f0f0f1",
			BackgroundElement:       "#eaeaeb",
			PopupBg:                 "#eaeaeb",
			Text:                    "#383a42",
			TextMuted:               "#a0a1a7",
			Border:                  "#d1d1d2",
			BorderActive:            "#4078f2",
			BorderSubtle:            "#e0e0e1",
			DiffAdded:               "#50a14f",
			DiffRemoved:             "#e45649",
			DiffContext:             "#a0a1a7",
			DiffHunkHeader:          "#0184bc",
			DiffHighlightAdded:      "#489447",
			DiffHighlightRemoved:    "#d65145",
			DiffAddedBg:             "#eafbe9",
			DiffRemovedBg:           "#fce9e8",
			DiffContextBg:           "#f0f0f1",
			DiffLineNumber:          "#666666",
			DiffAddedLineNumberBg:   "#e1f3df",
			DiffRemovedLineNumberBg: "#f5e2e1",
			Error:                   "#e45649",
			Warning:                 "#c18401",
			Success:                 "#50a14f",
			Info:                    "#986801",
			MarkdownText:            "#383a42",
			MarkdownHeading:         "#a626a4",
			MarkdownLink:            "#4078f2",
			MarkdownLinkText:        "#0184bc",
			MarkdownCode:            "#50a14f",
			MarkdownBlockQuote:      "#a0a1a7",
			MarkdownEmph:            "#c18401",
			MarkdownStrong:          "#986801",
			MarkdownHorizontalRule:  "#a0a1a7",
			MarkdownListItem:        "#4078f2",
			MarkdownListEnumeration: "#0184bc",
			MarkdownImage:           "#4078f2",
			MarkdownImageText:       "#0184bc",
			MarkdownCodeBlock:       "#383a42",
			SyntaxComment:           "#a0a1a7",
			SyntaxKeyword:           "#a626a4",
			SyntaxFunction:          "#4078f2",
			SyntaxVariable:          "#e45649",
			SyntaxString:            "#50a14f",
			SyntaxNumber:            "#986801",
			SyntaxType:              "#c18401",
			SyntaxOperator:          "#0184bc",
			SyntaxPunctuation:       "#383a42",
		},
	},
	"opencode": {
		Dark: ThemePalette{
			Name:                    "opencode",
			Mode:                    "dark",
			Primary:                 "#7699fe",
			Secondary:               "#7699fe",
			Accent:                  "#a383e2",
			Background:              "#080808",
			BackgroundPanel:         "#141414",
			BackgroundElement:       "#202020",
			PopupBg:                 "#202020",
			SelectionBg:             "#23344b",
			SelectionBorder:         "#7699fe",
			Text:                    "#ffffff",
			TextMuted:               "#808080",
			Border:                  "#484848",
			BorderActive:            "#444444",
			BorderSubtle:            "#202020",
			DiffAdded:               "#4fd6be",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#828bb8",
			DiffHunkHeader:          "#828bb8",
			DiffHighlightAdded:      "#b8db87",
			DiffHighlightRemoved:    "#e26a75",
			DiffAddedBg:             "#20303b",
			DiffRemovedBg:           "#37222c",
			DiffContextBg:           "#141414",
			DiffLineNumber:          "#8f8f8f",
			DiffAddedLineNumberBg:   "#1b2b34",
			DiffRemovedLineNumberBg: "#2d1f26",
			Error:                   "#ef6c6c",
			Warning:                 "#f5a742",
			Success:                 "#9ee77a",
			Info:                    "#7699fe",
			MarkdownText:            "#eeeeee",
			MarkdownHeading:         "#9d7cd8",
			MarkdownLink:            "#fab283",
			MarkdownLinkText:        "#56b6c2",
			MarkdownCode:            "#7fd88f",
			MarkdownBlockQuote:      "#e5c07b",
			MarkdownStrong:          "#f5a742",
			MarkdownHorizontalRule:  "#808080",
			MarkdownListItem:        "#fab283",
			MarkdownListEnumeration: "#56b6c2",
			MarkdownImage:           "#fab283",
			MarkdownImageText:       "#56b6c2",
			MarkdownCodeBlock:       "#eeeeee",
			SyntaxComment:           "#808080",
			SyntaxKeyword:           "#9d7cd8",
			SyntaxFunction:          "#fab283",
			SyntaxVariable:          "#e06c75",
			SyntaxString:            "#7fd88f",
			SyntaxNumber:            "#f5a742",
			SyntaxType:              "#e5c07b",
			SyntaxOperator:          "#56b6c2",
			SyntaxPunctuation:       "#eeeeee",
		},
		Light: ThemePalette{
			Name:                    "opencode",
			Mode:                    "light",
			Primary:                 "#6c8ffe",
			Secondary:               "#6c8ffe",
			Accent:                  "#9d78df",
			Background:              "#ffffff",
			BackgroundPanel:         "#f2f2f2",
			BackgroundElement:       "#eeeeee",
			PopupBg:                 "#f2f2f2",
			SelectionBg:             "#d3ddf8",
			SelectionBorder:         "#6c8ffe",
			Text:                    "#101010",
			TextMuted:               "#808080",
			Border:                  "#b8b8b8",
			BorderActive:            "#b5b5b5",
			BorderSubtle:            "#eeeeee",
			DiffAdded:               "#1e725c",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#7086b5",
			DiffHunkHeader:          "#7086b5",
			DiffHighlightAdded:      "#4db380",
			DiffHighlightRemoved:    "#f52a65",
			DiffAddedBg:             "#d5e5d5",
			DiffRemovedBg:           "#f7d8db",
			DiffContextBg:           "#f2f2f2",
			DiffLineNumber:          "#595959",
			DiffAddedLineNumberBg:   "#c5d5c5",
			DiffRemovedLineNumberBg: "#e7c8cb",
			Error:                   "#ec6262",
			Warning:                 "#d68c27",
			Success:                 "#62ec62",
			Info:                    "#6c8ffe",
			MarkdownText:            "#1a1a1a",
			MarkdownHeading:         "#d68c27",
			MarkdownLink:            "#3b7dd8",
			MarkdownLinkText:        "#318795",
			MarkdownCode:            "#3d9a57",
			MarkdownBlockQuote:      "#b0851f",
			MarkdownStrong:          "#d68c27",
			MarkdownHorizontalRule:  "#8a8a8a",
			MarkdownListItem:        "#3b7dd8",
			MarkdownListEnumeration: "#318795",
			MarkdownImage:           "#3b7dd8",
			MarkdownImageText:       "#318795",
			MarkdownCodeBlock:       "#1a1a1a",
			SyntaxComment:           "#8a8a8a",
			SyntaxKeyword:           "#d68c27",
			SyntaxFunction:          "#3b7dd8",
			SyntaxVariable:          "#d1383d",
			SyntaxString:            "#3d9a57",
			SyntaxNumber:            "#d68c27",
			SyntaxType:              "#b0851f",
			SyntaxOperator:          "#318795",
			SyntaxPunctuation:       "#1a1a1a",
		},
	},
	"opencode-classic": {
		Dark: ThemePalette{
			Name:                    "opencode-classic",
			Mode:                    "dark",
			Primary:                 "#7357a2",
			Secondary:               "#b67c56",
			Accent:                  "#7357a2",
			Background:              "#0a0a0a",
			BackgroundPanel:         "#141414",
			BackgroundElement:       "#1e1e1e",
			PopupBg:                 "#141414",
			SelectionBg:             "#fab283",
			SelectionBorder:         "#b67c56",
			Text:                    "#eeeeee",
			TextMuted:               "#808080",
			Border:                  "#484848",
			BorderActive:            "#808080",
			BorderSubtle:            "#1e1e1e",
			DiffAdded:               "#4fd6be",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#828bb8",
			DiffHunkHeader:          "#828bb8",
			DiffHighlightAdded:      "#b8db87",
			DiffHighlightRemoved:    "#e26a75",
			DiffAddedBg:             "#20303b",
			DiffRemovedBg:           "#37222c",
			DiffContextBg:           "#141414",
			DiffLineNumber:          "#8f8f8f",
			DiffAddedLineNumberBg:   "#1b2b34",
			DiffRemovedLineNumberBg: "#2d1f26",
			Error:                   "#e06c75",
			Warning:                 "#f5a742",
			Success:                 "#7fd88f",
			Info:                    "#56b6c2",
			MarkdownText:            "#eeeeee",
			MarkdownHeading:         "#9d7cd8",
			MarkdownLink:            "#fab283",
			MarkdownLinkText:        "#56b6c2",
			MarkdownCode:            "#7fd88f",
			MarkdownBlockQuote:      "#e5c07b",
			MarkdownStrong:          "#f5a742",
			MarkdownHorizontalRule:  "#808080",
			MarkdownListItem:        "#fab283",
			MarkdownListEnumeration: "#56b6c2",
			MarkdownImage:           "#fab283",
			MarkdownImageText:       "#56b6c2",
			MarkdownCodeBlock:       "#eeeeee",
			SyntaxComment:           "#808080",
			SyntaxKeyword:           "#9d7cd8",
			SyntaxFunction:          "#fab283",
			SyntaxVariable:          "#e06c75",
			SyntaxString:            "#7fd88f",
			SyntaxNumber:            "#f5a742",
			SyntaxType:              "#e5c07b",
			SyntaxOperator:          "#56b6c2",
			SyntaxPunctuation:       "#eeeeee",
		},
		Light: ThemePalette{
			Name:                    "opencode-classic",
			Mode:                    "light",
			Primary:                 "#e8a85c",
			Secondary:               "#67a0f0",
			Accent:                  "#9d83d4",
			Background:              "#ffffff",
			BackgroundPanel:         "#fafafa",
			BackgroundElement:       "#f5f5f5",
			PopupBg:                 "#fafafa",
			SelectionBg:             "#3b7dd8",
			SelectionBorder:         "#67a0f0",
			Text:                    "#1a1a1a",
			TextMuted:               "#8a8a8a",
			Border:                  "#b8b8b8",
			BorderActive:            "#8a8a8a",
			BorderSubtle:            "#f5f5f5",
			DiffAdded:               "#1e725c",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#7086b5",
			DiffHunkHeader:          "#7086b5",
			DiffHighlightAdded:      "#4db380",
			DiffHighlightRemoved:    "#f52a65",
			DiffAddedBg:             "#d5e5d5",
			DiffRemovedBg:           "#f7d8db",
			DiffContextBg:           "#fafafa",
			DiffLineNumber:          "#595959",
			DiffAddedLineNumberBg:   "#c5d5c5",
			DiffRemovedLineNumberBg: "#e7c8cb",
			Error:                   "#d1383d",
			Warning:                 "#d68c27",
			Success:                 "#3d9a57",
			Info:                    "#318795",
			MarkdownText:            "#1a1a1a",
			MarkdownHeading:         "#d68c27",
			MarkdownLink:            "#3b7dd8",
			MarkdownLinkText:        "#318795",
			MarkdownCode:            "#3d9a57",
			MarkdownBlockQuote:      "#b0851f",
			MarkdownStrong:          "#d68c27",
			MarkdownHorizontalRule:  "#8a8a8a",
			MarkdownListItem:        "#3b7dd8",
			MarkdownListEnumeration: "#318795",
			MarkdownImage:           "#3b7dd8",
			MarkdownImageText:       "#318795",
			MarkdownCodeBlock:       "#1a1a1a",
			SyntaxComment:           "#8a8a8a",
			SyntaxKeyword:           "#d68c27",
			SyntaxFunction:          "#3b7dd8",
			SyntaxVariable:          "#d1383d",
			SyntaxString:            "#3d9a57",
			SyntaxNumber:            "#d68c27",
			SyntaxType:              "#b0851f",
			SyntaxOperator:          "#318795",
			SyntaxPunctuation:       "#1a1a1a",
		},
	},
	"orng": {
		Dark: ThemePalette{
			Name:                    "orng",
			Mode:                    "dark",
			Primary:                 "#ec5b2b",
			Secondary:               "#ee7948",
			Accent:                  "#fff7f1",
			Background:              "#0a0a0a",
			BackgroundPanel:         "#141414",
			BackgroundElement:       "#1e1e1e",
			PopupBg:                 "#1e1e1e",
			Text:                    "#eeeeee",
			TextMuted:               "#808080",
			Border:                  "#ec5b2b",
			BorderActive:            "#ee7948",
			BorderSubtle:            "#3c3c3c",
			DiffAdded:               "#6ba1e6",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#828bb8",
			DiffHunkHeader:          "#828bb8",
			DiffHighlightAdded:      "#6ba1e6",
			DiffHighlightRemoved:    "#e26a75",
			DiffAddedBg:             "#1a2a3d",
			DiffRemovedBg:           "#37222c",
			DiffContextBg:           "#141414",
			DiffLineNumber:          "#828bb8",
			DiffAddedLineNumberBg:   "#162535",
			DiffRemovedLineNumberBg: "#2d1f26",
			Error:                   "#e06c75",
			Warning:                 "#ec5b2b",
			Success:                 "#6ba1e6",
			Info:                    "#56b6c2",
			MarkdownText:            "#eeeeee",
			MarkdownHeading:         "#ec5b2b",
			MarkdownLink:            "#ec5b2b",
			MarkdownLinkText:        "#56b6c2",
			MarkdownCode:            "#6ba1e6",
			MarkdownBlockQuote:      "#fff7f1",
			MarkdownEmph:            "#e5c07b",
			MarkdownStrong:          "#ee7948",
			MarkdownHorizontalRule:  "#808080",
			MarkdownListItem:        "#ec5b2b",
			MarkdownListEnumeration: "#56b6c2",
			MarkdownImage:           "#ec5b2b",
			MarkdownImageText:       "#56b6c2",
			MarkdownCodeBlock:       "#eeeeee",
			SyntaxComment:           "#808080",
			SyntaxKeyword:           "#ec5b2b",
			SyntaxFunction:          "#ee7948",
			SyntaxVariable:          "#e06c75",
			SyntaxString:            "#6ba1e6",
			SyntaxNumber:            "#fff7f1",
			SyntaxType:              "#e5c07b",
			SyntaxOperator:          "#56b6c2",
			SyntaxPunctuation:       "#eeeeee",
		},
		Light: ThemePalette{
			Name:                    "orng",
			Mode:                    "light",
			Primary:                 "#ec5b2b",
			Secondary:               "#ee7948",
			Accent:                  "#c94d24",
			Background:              "#ffffff",
			BackgroundPanel:         "#fff7f1",
			BackgroundElement:       "#f5f0eb",
			PopupBg:                 "#f5f0eb",
			Text:                    "#1a1a1a",
			TextMuted:               "#8a8a8a",
			Border:                  "#ec5b2b",
			BorderActive:            "#c94d24",
			BorderSubtle:            "#d4d4d4",
			DiffAdded:               "#0062d1",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#7086b5",
			DiffHunkHeader:          "#7086b5",
			DiffHighlightAdded:      "#0062d1",
			DiffHighlightRemoved:    "#f52a65",
			DiffAddedBg:             "#e0edfa",
			DiffRemovedBg:           "#f7d8db",
			DiffContextBg:           "#fff7f1",
			DiffLineNumber:          "#595755",
			DiffAddedLineNumberBg:   "#d0e5f5",
			DiffRemovedLineNumberBg: "#e7c8cb",
			Error:                   "#d1383d",
			Warning:                 "#ec5b2b",
			Success:                 "#0062d1",
			Info:                    "#318795",
			MarkdownText:            "#1a1a1a",
			MarkdownHeading:         "#ec5b2b",
			MarkdownLink:            "#ec5b2b",
			MarkdownLinkText:        "#318795",
			MarkdownCode:            "#0062d1",
			MarkdownBlockQuote:      "#b0851f",
			MarkdownEmph:            "#b0851f",
			MarkdownStrong:          "#ec5b2b",
			MarkdownHorizontalRule:  "#8a8a8a",
			MarkdownListItem:        "#ec5b2b",
			MarkdownListEnumeration: "#318795",
			MarkdownImage:           "#ec5b2b",
			MarkdownImageText:       "#318795",
			MarkdownCodeBlock:       "#1a1a1a",
			SyntaxComment:           "#8a8a8a",
			SyntaxKeyword:           "#ec5b2b",
			SyntaxFunction:          "#c94d24",
			SyntaxVariable:          "#d1383d",
			SyntaxString:            "#0062d1",
			SyntaxNumber:            "#ec5b2b",
			SyntaxType:              "#b0851f",
			SyntaxOperator:          "#318795",
			SyntaxPunctuation:       "#1a1a1a",
		},
	},
	"osaka-jade": {
		Dark: ThemePalette{
			Name:                    "osaka-jade",
			Mode:                    "dark",
			Primary:                 "#2dd5b7",
			Secondary:               "#d2689c",
			Accent:                  "#549e6a",
			Background:              "#111c18",
			BackgroundPanel:         "#1a2520",
			BackgroundElement:       "#23372b",
			PopupBg:                 "#23372b",
			Text:                    "#c1c497",
			TextMuted:               "#53685b",
			Border:                  "#3d4a44",
			BorderActive:            "#2dd5b7",
			BorderSubtle:            "#23372b",
			DiffAdded:               "#549e6a",
			DiffRemoved:             "#ff5345",
			DiffContext:             "#53685b",
			DiffHunkHeader:          "#2dd5b7",
			DiffHighlightAdded:      "#63b07a",
			DiffHighlightRemoved:    "#db9f9c",
			DiffAddedBg:             "#15241c",
			DiffRemovedBg:           "#241515",
			DiffContextBg:           "#1a2520",
			DiffLineNumber:          "#828b87",
			DiffAddedLineNumberBg:   "#121f18",
			DiffRemovedLineNumberBg: "#1f1212",
			Error:                   "#ff5345",
			Warning:                 "#e5c736",
			Success:                 "#549e6a",
			Info:                    "#2dd5b7",
			MarkdownText:            "#c1c497",
			MarkdownHeading:         "#2dd5b7",
			MarkdownLink:            "#8cd3cb",
			MarkdownLinkText:        "#549e6a",
			MarkdownCode:            "#63b07a",
			MarkdownBlockQuote:      "#53685b",
			MarkdownEmph:            "#d2689c",
			MarkdownStrong:          "#c1c497",
			MarkdownHorizontalRule:  "#53685b",
			MarkdownListItem:        "#2dd5b7",
			MarkdownListEnumeration: "#8cd3cb",
			MarkdownImage:           "#8cd3cb",
			MarkdownImageText:       "#549e6a",
			MarkdownCodeBlock:       "#c1c497",
			SyntaxComment:           "#53685b",
			SyntaxKeyword:           "#2dd5b7",
			SyntaxFunction:          "#509475",
			SyntaxVariable:          "#c1c497",
			SyntaxString:            "#63b07a",
			SyntaxNumber:            "#d2689c",
			SyntaxType:              "#549e6a",
			SyntaxOperator:          "#459451",
			SyntaxPunctuation:       "#c1c497",
		},
		Light: ThemePalette{
			Name:                    "osaka-jade",
			Mode:                    "light",
			Primary:                 "#1faa90",
			Secondary:               "#a8527a",
			Accent:                  "#3d7a52",
			Background:              "#f6f5dd",
			BackgroundPanel:         "#e8e7cc",
			BackgroundElement:       "#d5d4b8",
			PopupBg:                 "#d5d4b8",
			Text:                    "#111c18",
			TextMuted:               "#53685b",
			Border:                  "#a8a78c",
			BorderActive:            "#1faa90",
			BorderSubtle:            "#d5d4b8",
			DiffAdded:               "#3d7a52",
			DiffRemoved:             "#c7392d",
			DiffContext:             "#53685b",
			DiffHunkHeader:          "#1faa90",
			DiffHighlightAdded:      "#3d7a52",
			DiffHighlightRemoved:    "#c7392d",
			DiffAddedBg:             "#e0eee5",
			DiffRemovedBg:           "#eee0e0",
			DiffContextBg:           "#e8e7cc",
			DiffLineNumber:          "#5f5e4f",
			DiffAddedLineNumberBg:   "#d5e5da",
			DiffRemovedLineNumberBg: "#e5d5d5",
			Error:                   "#c7392d",
			Warning:                 "#b5a020",
			Success:                 "#3d7a52",
			Info:                    "#1faa90",
			MarkdownText:            "#111c18",
			MarkdownHeading:         "#1faa90",
			MarkdownLink:            "#1faa90",
			MarkdownLinkText:        "#3d7a52",
			MarkdownCode:            "#3d7a52",
			MarkdownBlockQuote:      "#53685b",
			MarkdownEmph:            "#a8527a",
			MarkdownStrong:          "#111c18",
			MarkdownHorizontalRule:  "#53685b",
			MarkdownListItem:        "#1faa90",
			MarkdownListEnumeration: "#1faa90",
			MarkdownImage:           "#1faa90",
			MarkdownImageText:       "#3d7a52",
			MarkdownCodeBlock:       "#111c18",
			SyntaxComment:           "#53685b",
			SyntaxKeyword:           "#1faa90",
			SyntaxFunction:          "#3d7560",
			SyntaxVariable:          "#111c18",
			SyntaxString:            "#3d7a52",
			SyntaxNumber:            "#a8527a",
			SyntaxType:              "#3d7a52",
			SyntaxOperator:          "#b5a020",
			SyntaxPunctuation:       "#111c18",
		},
	},
	"palenight": {
		Dark: ThemePalette{
			Name:                    "palenight",
			Mode:                    "dark",
			Primary:                 "#82aaff",
			Secondary:               "#c792ea",
			Accent:                  "#89ddff",
			Background:              "#292d3e",
			BackgroundPanel:         "#1e2132",
			BackgroundElement:       "#32364a",
			PopupBg:                 "#32364a",
			Text:                    "#a6accd",
			TextMuted:               "#676e95",
			Border:                  "#32364a",
			BorderActive:            "#82aaff",
			BorderSubtle:            "#1e2132",
			DiffAdded:               "#c3e88d",
			DiffRemoved:             "#f07178",
			DiffContext:             "#676e95",
			DiffHunkHeader:          "#89ddff",
			DiffHighlightAdded:      "#c3e88d",
			DiffHighlightRemoved:    "#f07178",
			DiffAddedBg:             "#2e3c2b",
			DiffRemovedBg:           "#3c2b2b",
			DiffContextBg:           "#1e2132",
			DiffLineNumber:          "#a0a2af",
			DiffAddedLineNumberBg:   "#2e3c2b",
			DiffRemovedLineNumberBg: "#3c2b2b",
			Error:                   "#f07178",
			Warning:                 "#ffcb6b",
			Success:                 "#c3e88d",
			Info:                    "#f78c6c",
			MarkdownText:            "#a6accd",
			MarkdownHeading:         "#c792ea",
			MarkdownLink:            "#82aaff",
			MarkdownLinkText:        "#89ddff",
			MarkdownCode:            "#c3e88d",
			MarkdownBlockQuote:      "#676e95",
			MarkdownEmph:            "#ffcb6b",
			MarkdownStrong:          "#f78c6c",
			MarkdownHorizontalRule:  "#676e95",
			MarkdownListItem:        "#82aaff",
			MarkdownListEnumeration: "#89ddff",
			MarkdownImage:           "#82aaff",
			MarkdownImageText:       "#89ddff",
			MarkdownCodeBlock:       "#a6accd",
			SyntaxComment:           "#676e95",
			SyntaxKeyword:           "#c792ea",
			SyntaxFunction:          "#82aaff",
			SyntaxVariable:          "#a6accd",
			SyntaxString:            "#c3e88d",
			SyntaxNumber:            "#f78c6c",
			SyntaxType:              "#ffcb6b",
			SyntaxOperator:          "#89ddff",
			SyntaxPunctuation:       "#a6accd",
		},
		Light: ThemePalette{
			Name:                    "palenight",
			Mode:                    "light",
			Primary:                 "#4976eb",
			Secondary:               "#a854f2",
			Accent:                  "#00acc1",
			Background:              "#fafafa",
			BackgroundPanel:         "#f5f5f5",
			BackgroundElement:       "#e7e7e8",
			PopupBg:                 "#e7e7e8",
			Text:                    "#292d3e",
			TextMuted:               "#8796b0",
			Border:                  "#e0e0e0",
			BorderActive:            "#4976eb",
			BorderSubtle:            "#eeeeee",
			DiffAdded:               "#91b859",
			DiffRemoved:             "#e53935",
			DiffContext:             "#8796b0",
			DiffHunkHeader:          "#00acc1",
			DiffHighlightAdded:      "#91b859",
			DiffHighlightRemoved:    "#e53935",
			DiffAddedBg:             "#e8f5e9",
			DiffRemovedBg:           "#ffebee",
			DiffContextBg:           "#f5f5f5",
			DiffLineNumber:          "#6a6e70",
			DiffAddedLineNumberBg:   "#e8f5e9",
			DiffRemovedLineNumberBg: "#ffebee",
			Error:                   "#e53935",
			Warning:                 "#ffb300",
			Success:                 "#91b859",
			Info:                    "#f4511e",
			MarkdownText:            "#292d3e",
			MarkdownHeading:         "#a854f2",
			MarkdownLink:            "#4976eb",
			MarkdownLinkText:        "#00acc1",
			MarkdownCode:            "#91b859",
			MarkdownBlockQuote:      "#8796b0",
			MarkdownEmph:            "#ffb300",
			MarkdownStrong:          "#f4511e",
			MarkdownHorizontalRule:  "#8796b0",
			MarkdownListItem:        "#4976eb",
			MarkdownListEnumeration: "#00acc1",
			MarkdownImage:           "#4976eb",
			MarkdownImageText:       "#00acc1",
			MarkdownCodeBlock:       "#292d3e",
			SyntaxComment:           "#8796b0",
			SyntaxKeyword:           "#a854f2",
			SyntaxFunction:          "#4976eb",
			SyntaxVariable:          "#292d3e",
			SyntaxString:            "#91b859",
			SyntaxNumber:            "#f4511e",
			SyntaxType:              "#ffb300",
			SyntaxOperator:          "#00acc1",
			SyntaxPunctuation:       "#292d3e",
		},
	},
	"rosepine": {
		Dark: ThemePalette{
			Name:                    "rosepine",
			Mode:                    "dark",
			Primary:                 "#9ccfd8",
			Secondary:               "#c4a7e7",
			Accent:                  "#ebbcba",
			Background:              "#191724",
			BackgroundPanel:         "#1f1d2e",
			BackgroundElement:       "#26233a",
			PopupBg:                 "#26233a",
			Text:                    "#e0def4",
			TextMuted:               "#6e6a86",
			Border:                  "#403d52",
			BorderActive:            "#9ccfd8",
			BorderSubtle:            "#21202e",
			DiffAdded:               "#31748f",
			DiffRemoved:             "#eb6f92",
			DiffContext:             "#6e6a86",
			DiffHunkHeader:          "#c4a7e7",
			DiffHighlightAdded:      "#31748f",
			DiffHighlightRemoved:    "#eb6f92",
			DiffAddedBg:             "#1f2d3a",
			DiffRemovedBg:           "#3a1f2d",
			DiffContextBg:           "#1f1d2e",
			DiffLineNumber:          "#9491a6",
			DiffAddedLineNumberBg:   "#1f2d3a",
			DiffRemovedLineNumberBg: "#3a1f2d",
			Error:                   "#eb6f92",
			Warning:                 "#f6c177",
			Success:                 "#31748f",
			Info:                    "#9ccfd8",
			MarkdownText:            "#e0def4",
			MarkdownHeading:         "#c4a7e7",
			MarkdownLink:            "#9ccfd8",
			MarkdownLinkText:        "#ebbcba",
			MarkdownCode:            "#31748f",
			MarkdownBlockQuote:      "#6e6a86",
			MarkdownEmph:            "#f6c177",
			MarkdownStrong:          "#eb6f92",
			MarkdownHorizontalRule:  "#403d52",
			MarkdownListItem:        "#9ccfd8",
			MarkdownListEnumeration: "#ebbcba",
			MarkdownImage:           "#9ccfd8",
			MarkdownImageText:       "#ebbcba",
			MarkdownCodeBlock:       "#e0def4",
			SyntaxComment:           "#6e6a86",
			SyntaxKeyword:           "#31748f",
			SyntaxFunction:          "#ebbcba",
			SyntaxVariable:          "#e0def4",
			SyntaxString:            "#f6c177",
			SyntaxNumber:            "#c4a7e7",
			SyntaxType:              "#9ccfd8",
			SyntaxOperator:          "#908caa",
			SyntaxPunctuation:       "#908caa",
		},
		Light: ThemePalette{
			Name:                    "rosepine",
			Mode:                    "light",
			Primary:                 "#31748f",
			Secondary:               "#907aa9",
			Accent:                  "#d7827e",
			Background:              "#faf4ed",
			BackgroundPanel:         "#fffaf3",
			BackgroundElement:       "#f2e9e1",
			PopupBg:                 "#f2e9e1",
			Text:                    "#575279",
			TextMuted:               "#9893a5",
			Border:                  "#dfdad9",
			BorderActive:            "#31748f",
			BorderSubtle:            "#f4ede8",
			DiffAdded:               "#286983",
			DiffRemoved:             "#b4637a",
			DiffContext:             "#9893a5",
			DiffHunkHeader:          "#907aa9",
			DiffHighlightAdded:      "#286983",
			DiffHighlightRemoved:    "#b4637a",
			DiffAddedBg:             "#e5f2f3",
			DiffRemovedBg:           "#fce5e8",
			DiffContextBg:           "#fffaf3",
			DiffLineNumber:          "#6c6875",
			DiffAddedLineNumberBg:   "#e5f2f3",
			DiffRemovedLineNumberBg: "#fce5e8",
			Error:                   "#b4637a",
			Warning:                 "#ea9d34",
			Success:                 "#286983",
			Info:                    "#56949f",
			MarkdownText:            "#575279",
			MarkdownHeading:         "#907aa9",
			MarkdownLink:            "#31748f",
			MarkdownLinkText:        "#d7827e",
			MarkdownCode:            "#286983",
			MarkdownBlockQuote:      "#9893a5",
			MarkdownEmph:            "#ea9d34",
			MarkdownStrong:          "#b4637a",
			MarkdownHorizontalRule:  "#dfdad9",
			MarkdownListItem:        "#31748f",
			MarkdownListEnumeration: "#d7827e",
			MarkdownImage:           "#31748f",
			MarkdownImageText:       "#d7827e",
			MarkdownCodeBlock:       "#575279",
			SyntaxComment:           "#9893a5",
			SyntaxKeyword:           "#286983",
			SyntaxFunction:          "#d7827e",
			SyntaxVariable:          "#575279",
			SyntaxString:            "#ea9d34",
			SyntaxNumber:            "#907aa9",
			SyntaxType:              "#56949f",
			SyntaxOperator:          "#797593",
			SyntaxPunctuation:       "#797593",
		},
	},
	"solarized": {
		Dark: ThemePalette{
			Name:                    "solarized",
			Mode:                    "dark",
			Primary:                 "#268bd2",
			Secondary:               "#6c71c4",
			Accent:                  "#2aa198",
			Background:              "#002b36",
			BackgroundPanel:         "#073642",
			BackgroundElement:       "#073642",
			PopupBg:                 "#073642",
			Text:                    "#839496",
			TextMuted:               "#586e75",
			Border:                  "#073642",
			BorderActive:            "#586e75",
			BorderSubtle:            "#073642",
			DiffAdded:               "#859900",
			DiffRemoved:             "#dc322f",
			DiffContext:             "#586e75",
			DiffHunkHeader:          "#586e75",
			DiffHighlightAdded:      "#859900",
			DiffHighlightRemoved:    "#dc322f",
			DiffAddedBg:             "#073642",
			DiffRemovedBg:           "#073642",
			DiffContextBg:           "#073642",
			DiffLineNumber:          "#8b9b9f",
			DiffAddedLineNumberBg:   "#073642",
			DiffRemovedLineNumberBg: "#073642",
			Error:                   "#dc322f",
			Warning:                 "#b58900",
			Success:                 "#859900",
			Info:                    "#cb4b16",
			MarkdownText:            "#839496",
			MarkdownHeading:         "#268bd2",
			MarkdownLink:            "#2aa198",
			MarkdownLinkText:        "#6c71c4",
			MarkdownCode:            "#859900",
			MarkdownBlockQuote:      "#586e75",
			MarkdownEmph:            "#b58900",
			MarkdownStrong:          "#cb4b16",
			MarkdownHorizontalRule:  "#586e75",
			MarkdownListItem:        "#268bd2",
			MarkdownListEnumeration: "#2aa198",
			MarkdownImage:           "#2aa198",
			MarkdownImageText:       "#6c71c4",
			MarkdownCodeBlock:       "#839496",
			SyntaxComment:           "#586e75",
			SyntaxKeyword:           "#859900",
			SyntaxFunction:          "#268bd2",
			SyntaxVariable:          "#2aa198",
			SyntaxString:            "#2aa198",
			SyntaxNumber:            "#d33682",
			SyntaxType:              "#b58900",
			SyntaxOperator:          "#859900",
			SyntaxPunctuation:       "#839496",
		},
		Light: ThemePalette{
			Name:                    "solarized",
			Mode:                    "light",
			Primary:                 "#268bd2",
			Secondary:               "#6c71c4",
			Accent:                  "#2aa198",
			Background:              "#fdf6e3",
			BackgroundPanel:         "#eee8d5",
			BackgroundElement:       "#eee8d5",
			PopupBg:                 "#eee8d5",
			Text:                    "#657b83",
			TextMuted:               "#93a1a1",
			Border:                  "#eee8d5",
			BorderActive:            "#93a1a1",
			BorderSubtle:            "#eee8d5",
			DiffAdded:               "#859900",
			DiffRemoved:             "#dc322f",
			DiffContext:             "#93a1a1",
			DiffHunkHeader:          "#93a1a1",
			DiffHighlightAdded:      "#859900",
			DiffHighlightRemoved:    "#dc322f",
			DiffAddedBg:             "#eee8d5",
			DiffRemovedBg:           "#eee8d5",
			DiffContextBg:           "#eee8d5",
			DiffLineNumber:          "#5f6969",
			DiffAddedLineNumberBg:   "#eee8d5",
			DiffRemovedLineNumberBg: "#eee8d5",
			Error:                   "#dc322f",
			Warning:                 "#b58900",
			Success:                 "#859900",
			Info:                    "#cb4b16",
			MarkdownText:            "#657b83",
			MarkdownHeading:         "#268bd2",
			MarkdownLink:            "#2aa198",
			MarkdownLinkText:        "#6c71c4",
			MarkdownCode:            "#859900",
			MarkdownBlockQuote:      "#93a1a1",
			MarkdownEmph:            "#b58900",
			MarkdownStrong:          "#cb4b16",
			MarkdownHorizontalRule:  "#93a1a1",
			MarkdownListItem:        "#268bd2",
			MarkdownListEnumeration: "#2aa198",
			MarkdownImage:           "#2aa198",
			MarkdownImageText:       "#6c71c4",
			MarkdownCodeBlock:       "#657b83",
			SyntaxComment:           "#93a1a1",
			SyntaxKeyword:           "#859900",
			SyntaxFunction:          "#268bd2",
			SyntaxVariable:          "#2aa198",
			SyntaxString:            "#2aa198",
			SyntaxNumber:            "#d33682",
			SyntaxType:              "#b58900",
			SyntaxOperator:          "#859900",
			SyntaxPunctuation:       "#657b83",
		},
	},
	"synthwave84": {
		Dark: ThemePalette{
			Name:                    "synthwave84",
			Mode:                    "dark",
			Primary:                 "#36f9f6",
			Secondary:               "#ff7edb",
			Accent:                  "#b084eb",
			Background:              "#262335",
			BackgroundPanel:         "#1e1a29",
			BackgroundElement:       "#2a2139",
			PopupBg:                 "#2a2139",
			Text:                    "#ffffff",
			TextMuted:               "#848bbd",
			Border:                  "#495495",
			BorderActive:            "#36f9f6",
			BorderSubtle:            "#241b2f",
			DiffAdded:               "#72f1b8",
			DiffRemoved:             "#fe4450",
			DiffContext:             "#848bbd",
			DiffHunkHeader:          "#b084eb",
			DiffHighlightAdded:      "#97f1d8",
			DiffHighlightRemoved:    "#ff5e5b",
			DiffAddedBg:             "#1a3a2a",
			DiffRemovedBg:           "#3a1a2a",
			DiffContextBg:           "#1e1a29",
			DiffLineNumber:          "#959bc1",
			DiffAddedLineNumberBg:   "#1a3a2a",
			DiffRemovedLineNumberBg: "#3a1a2a",
			Error:                   "#fe4450",
			Warning:                 "#fede5d",
			Success:                 "#72f1b8",
			Info:                    "#ff8b39",
			MarkdownText:            "#ffffff",
			MarkdownHeading:         "#ff7edb",
			MarkdownLink:            "#36f9f6",
			MarkdownLinkText:        "#b084eb",
			MarkdownCode:            "#72f1b8",
			MarkdownBlockQuote:      "#848bbd",
			MarkdownEmph:            "#fede5d",
			MarkdownStrong:          "#ff8b39",
			MarkdownHorizontalRule:  "#495495",
			MarkdownListItem:        "#36f9f6",
			MarkdownListEnumeration: "#b084eb",
			MarkdownImage:           "#36f9f6",
			MarkdownImageText:       "#b084eb",
			MarkdownCodeBlock:       "#ffffff",
			SyntaxComment:           "#848bbd",
			SyntaxKeyword:           "#ff7edb",
			SyntaxFunction:          "#ff8b39",
			SyntaxVariable:          "#ffffff",
			SyntaxString:            "#fede5d",
			SyntaxNumber:            "#b084eb",
			SyntaxType:              "#36f9f6",
			SyntaxOperator:          "#ff7edb",
			SyntaxPunctuation:       "#ffffff",
		},
		Light: ThemePalette{
			Name:                    "synthwave84",
			Mode:                    "light",
			Primary:                 "#00bcd4",
			Secondary:               "#e91e63",
			Accent:                  "#9c27b0",
			Background:              "#fafafa",
			BackgroundPanel:         "#f5f5f5",
			BackgroundElement:       "#eeeeee",
			PopupBg:                 "#eeeeee",
			Text:                    "#262335",
			TextMuted:               "#5c5c8a",
			Border:                  "#e0e0e0",
			BorderActive:            "#00bcd4",
			BorderSubtle:            "#f0f0f0",
			DiffAdded:               "#4caf50",
			DiffRemoved:             "#f44336",
			DiffContext:             "#5c5c8a",
			DiffHunkHeader:          "#9c27b0",
			DiffHighlightAdded:      "#4caf50",
			DiffHighlightRemoved:    "#f44336",
			DiffAddedBg:             "#e8f5e9",
			DiffRemovedBg:           "#ffebee",
			DiffContextBg:           "#f5f5f5",
			DiffLineNumber:          "#5c5c8a",
			DiffAddedLineNumberBg:   "#e8f5e9",
			DiffRemovedLineNumberBg: "#ffebee",
			Error:                   "#f44336",
			Warning:                 "#ff9800",
			Success:                 "#4caf50",
			Info:                    "#ff5722",
			MarkdownText:            "#262335",
			MarkdownHeading:         "#e91e63",
			MarkdownLink:            "#00bcd4",
			MarkdownLinkText:        "#9c27b0",
			MarkdownCode:            "#4caf50",
			MarkdownBlockQuote:      "#5c5c8a",
			MarkdownEmph:            "#ff9800",
			MarkdownStrong:          "#ff5722",
			MarkdownHorizontalRule:  "#e0e0e0",
			MarkdownListItem:        "#00bcd4",
			MarkdownListEnumeration: "#9c27b0",
			MarkdownImage:           "#00bcd4",
			MarkdownImageText:       "#9c27b0",
			MarkdownCodeBlock:       "#262335",
			SyntaxComment:           "#5c5c8a",
			SyntaxKeyword:           "#e91e63",
			SyntaxFunction:          "#ff5722",
			SyntaxVariable:          "#262335",
			SyntaxString:            "#ff9800",
			SyntaxNumber:            "#9c27b0",
			SyntaxType:              "#00bcd4",
			SyntaxOperator:          "#e91e63",
			SyntaxPunctuation:       "#262335",
		},
	},
	"tokyonight": {
		Dark: ThemePalette{
			Name:                    "tokyonight",
			Mode:                    "dark",
			Primary:                 "#82aaff",
			Secondary:               "#c099ff",
			Accent:                  "#ff966c",
			Background:              "#1a1b26",
			BackgroundPanel:         "#1e2030",
			BackgroundElement:       "#222436",
			PopupBg:                 "#222436",
			Text:                    "#c8d3f5",
			TextMuted:               "#828bb8",
			Border:                  "#737aa2",
			BorderActive:            "#9099b2",
			BorderSubtle:            "#545c7e",
			DiffAdded:               "#4fd6be",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#828bb8",
			DiffHunkHeader:          "#828bb8",
			DiffHighlightAdded:      "#b8db87",
			DiffHighlightRemoved:    "#e26a75",
			DiffAddedBg:             "#20303b",
			DiffRemovedBg:           "#37222c",
			DiffContextBg:           "#1e2030",
			DiffLineNumber:          "#8f909a",
			DiffAddedLineNumberBg:   "#1b2b34",
			DiffRemovedLineNumberBg: "#2d1f26",
			Error:                   "#ff757f",
			Warning:                 "#ff966c",
			Success:                 "#c3e88d",
			Info:                    "#82aaff",
			MarkdownText:            "#c8d3f5",
			MarkdownHeading:         "#c099ff",
			MarkdownLink:            "#82aaff",
			MarkdownLinkText:        "#86e1fc",
			MarkdownCode:            "#c3e88d",
			MarkdownBlockQuote:      "#ffc777",
			MarkdownEmph:            "#ffc777",
			MarkdownStrong:          "#ff966c",
			MarkdownHorizontalRule:  "#828bb8",
			MarkdownListItem:        "#82aaff",
			MarkdownListEnumeration: "#86e1fc",
			MarkdownImage:           "#82aaff",
			MarkdownImageText:       "#86e1fc",
			MarkdownCodeBlock:       "#c8d3f5",
			SyntaxComment:           "#828bb8",
			SyntaxKeyword:           "#c099ff",
			SyntaxFunction:          "#82aaff",
			SyntaxVariable:          "#ff757f",
			SyntaxString:            "#c3e88d",
			SyntaxNumber:            "#ff966c",
			SyntaxType:              "#ffc777",
			SyntaxOperator:          "#86e1fc",
			SyntaxPunctuation:       "#c8d3f5",
		},
		Light: ThemePalette{
			Name:                    "tokyonight",
			Mode:                    "light",
			Primary:                 "#2e7de9",
			Secondary:               "#9854f1",
			Accent:                  "#b15c00",
			Background:              "#e1e2e7",
			BackgroundPanel:         "#d5d6db",
			BackgroundElement:       "#c8c9ce",
			PopupBg:                 "#c8c9ce",
			Text:                    "#3760bf",
			TextMuted:               "#8990a3",
			Border:                  "#737a8c",
			BorderActive:            "#5a607d",
			BorderSubtle:            "#9699a8",
			DiffAdded:               "#1e725c",
			DiffRemoved:             "#c53b53",
			DiffContext:             "#7086b5",
			DiffHunkHeader:          "#7086b5",
			DiffHighlightAdded:      "#4db380",
			DiffHighlightRemoved:    "#f52a65",
			DiffAddedBg:             "#d5e5d5",
			DiffRemovedBg:           "#f7d8db",
			DiffContextBg:           "#d5d6db",
			DiffLineNumber:          "#59595b",
			DiffAddedLineNumberBg:   "#c5d5c5",
			DiffRemovedLineNumberBg: "#e7c8cb",
			Error:                   "#f52a65",
			Warning:                 "#b15c00",
			Success:                 "#587539",
			Info:                    "#2e7de9",
			MarkdownText:            "#3760bf",
			MarkdownHeading:         "#9854f1",
			MarkdownLink:            "#2e7de9",
			MarkdownLinkText:        "#007197",
			MarkdownCode:            "#587539",
			MarkdownBlockQuote:      "#8c6c3e",
			MarkdownEmph:            "#8c6c3e",
			MarkdownStrong:          "#b15c00",
			MarkdownHorizontalRule:  "#8990a3",
			MarkdownListItem:        "#2e7de9",
			MarkdownListEnumeration: "#007197",
			MarkdownImage:           "#2e7de9",
			MarkdownImageText:       "#007197",
			MarkdownCodeBlock:       "#3760bf",
			SyntaxComment:           "#8990a3",
			SyntaxKeyword:           "#9854f1",
			SyntaxFunction:          "#2e7de9",
			SyntaxVariable:          "#f52a65",
			SyntaxString:            "#587539",
			SyntaxNumber:            "#b15c00",
			SyntaxType:              "#8c6c3e",
			SyntaxOperator:          "#007197",
			SyntaxPunctuation:       "#3760bf",
		},
	},
	"vercel": {
		Dark: ThemePalette{
			Name:                    "vercel",
			Mode:                    "dark",
			Primary:                 "#0070f3",
			Secondary:               "#52a8ff",
			Accent:                  "#8e4ec6",
			Background:              "#000000",
			BackgroundPanel:         "#1a1a1a",
			BackgroundElement:       "#292929",
			PopupBg:                 "#292929",
			Text:                    "#ededed",
			TextMuted:               "#878787",
			Border:                  "#1f1f1f",
			BorderActive:            "#454545",
			BorderSubtle:            "#1a1a1a",
			DiffAdded:               "#63c46d",
			DiffRemoved:             "#ff6166",
			DiffContext:             "#878787",
			DiffHunkHeader:          "#878787",
			DiffHighlightAdded:      "#63c46d",
			DiffHighlightRemoved:    "#ff6166",
			DiffAddedBg:             "#0b1d0f",
			DiffRemovedBg:           "#2a1314",
			DiffContextBg:           "#000000",
			DiffLineNumber:          "#8a8a8a",
			DiffAddedLineNumberBg:   "#0f2613",
			DiffRemovedLineNumberBg: "#3c1618",
			Error:                   "#e5484d",
			Warning:                 "#ffb224",
			Success:                 "#46a758",
			Info:                    "#52a8ff",
			MarkdownText:            "#ededed",
			MarkdownHeading:         "#bf7af0",
			MarkdownLink:            "#52a8ff",
			MarkdownLinkText:        "#0ac7ac",
			MarkdownCode:            "#63c46d",
			MarkdownBlockQuote:      "#878787",
			MarkdownEmph:            "#f2a700",
			MarkdownStrong:          "#f75590",
			MarkdownHorizontalRule:  "#454545",
			MarkdownListItem:        "#ededed",
			MarkdownListEnumeration: "#52a8ff",
			MarkdownImage:           "#0ac7ac",
			MarkdownImageText:       "#50e3c2",
			MarkdownCodeBlock:       "#ededed",
			SyntaxComment:           "#878787",
			SyntaxKeyword:           "#f75590",
			SyntaxFunction:          "#bf7af0",
			SyntaxVariable:          "#52a8ff",
			SyntaxString:            "#63c46d",
			SyntaxNumber:            "#f2a700",
			SyntaxType:              "#0ac7ac",
			SyntaxOperator:          "#f75590",
			SyntaxPunctuation:       "#ededed",
		},
		Light: ThemePalette{
			Name:                    "vercel",
			Mode:                    "light",
			Primary:                 "#0070f3",
			Secondary:               "#0062d1",
			Accent:                  "#8e4ec6",
			Background:              "#ffffff",
			BackgroundPanel:         "#fafafa",
			BackgroundElement:       "#eaeaea",
			PopupBg:                 "#eaeaea",
			Text:                    "#171717",
			TextMuted:               "#666666",
			Border:                  "#eaeaea",
			BorderActive:            "#999999",
			BorderSubtle:            "#eaeaea",
			DiffAdded:               "#46a758",
			DiffRemoved:             "#e5484d",
			DiffContext:             "#666666",
			DiffHunkHeader:          "#666666",
			DiffHighlightAdded:      "#46a758",
			DiffHighlightRemoved:    "#e5484d",
			DiffAddedBg:             "#e6f9e9",
			DiffRemovedBg:           "#fdeced",
			DiffContextBg:           "#ffffff",
			DiffLineNumber:          "#666666",
			DiffAddedLineNumberBg:   "#d6f5d6",
			DiffRemovedLineNumberBg: "#ffe5e5",
			Error:                   "#dc3545",
			Warning:                 "#ff9500",
			Success:                 "#388e3c",
			Info:                    "#0070f3",
			MarkdownText:            "#171717",
			MarkdownHeading:         "#8e4ec6",
			MarkdownLink:            "#0070f3",
			MarkdownLinkText:        "#12a594",
			MarkdownCode:            "#46a758",
			MarkdownBlockQuote:      "#666666",
			MarkdownEmph:            "#ffb224",
			MarkdownStrong:          "#e93d82",
			MarkdownHorizontalRule:  "#999999",
			MarkdownListItem:        "#171717",
			MarkdownListEnumeration: "#0070f3",
			MarkdownImage:           "#12a594",
			MarkdownImageText:       "#12a594",
			MarkdownCodeBlock:       "#171717",
			SyntaxComment:           "#888888",
			SyntaxKeyword:           "#e93d82",
			SyntaxFunction:          "#8e4ec6",
			SyntaxVariable:          "#0070f3",
			SyntaxString:            "#46a758",
			SyntaxNumber:            "#ffb224",
			SyntaxType:              "#12a594",
			SyntaxOperator:          "#e93d82",
			SyntaxPunctuation:       "#171717",
		},
	},
	"vesper": {
		Dark: ThemePalette{
			Name:                    "vesper",
			Mode:                    "dark",
			Primary:                 "#ffc799",
			Secondary:               "#99ffe4",
			Accent:                  "#ffc799",
			Background:              "#101010",
			BackgroundPanel:         "#101010",
			BackgroundElement:       "#101010",
			PopupBg:                 "#101010",
			Text:                    "#fff",
			TextMuted:               "#a0a0a0",
			Border:                  "#282828",
			BorderActive:            "#ffc799",
			BorderSubtle:            "#1c1c1c",
			DiffAdded:               "#99ffe4",
			DiffRemoved:             "#ff8080",
			DiffContext:             "#a0a0a0",
			DiffHunkHeader:          "#a0a0a0",
			DiffHighlightAdded:      "#99ffe4",
			DiffHighlightRemoved:    "#ff8080",
			DiffAddedBg:             "#0d2818",
			DiffRemovedBg:           "#281a1a",
			DiffContextBg:           "#101010",
			DiffLineNumber:          "#a0a0a0",
			DiffAddedLineNumberBg:   "#0d2818",
			DiffRemovedLineNumberBg: "#281a1a",
			Error:                   "#ff8080",
			Warning:                 "#ffc799",
			Success:                 "#99ffe4",
			Info:                    "#ffc799",
			MarkdownText:            "#fff",
			MarkdownHeading:         "#ffc799",
			MarkdownLink:            "#ffc799",
			MarkdownLinkText:        "#a0a0a0",
			MarkdownCode:            "#a0a0a0",
			MarkdownBlockQuote:      "#fff",
			MarkdownEmph:            "#fff",
			MarkdownStrong:          "#fff",
			MarkdownHorizontalRule:  "#65737e",
			MarkdownListItem:        "#fff",
			MarkdownListEnumeration: "#fff",
			MarkdownImage:           "#ffc799",
			MarkdownImageText:       "#a0a0a0",
			MarkdownCodeBlock:       "#fff",
			SyntaxComment:           "#8b8b8b",
			SyntaxKeyword:           "#a0a0a0",
			SyntaxFunction:          "#ffc799",
			SyntaxVariable:          "#fff",
			SyntaxString:            "#99ffe4",
			SyntaxNumber:            "#ffc799",
			SyntaxType:              "#ffc799",
			SyntaxOperator:          "#a0a0a0",
			SyntaxPunctuation:       "#fff",
		},
		Light: ThemePalette{
			Name:                    "vesper",
			Mode:                    "light",
			Primary:                 "#ffc799",
			Secondary:               "#99ffe4",
			Accent:                  "#ffc799",
			Background:              "#fff",
			BackgroundPanel:         "#f0f0f0",
			BackgroundElement:       "#e0e0e0",
			PopupBg:                 "#e0e0e0",
			Text:                    "#101010",
			TextMuted:               "#a0a0a0",
			Border:                  "#d0d0d0",
			BorderActive:            "#ffc799",
			BorderSubtle:            "#e8e8e8",
			DiffAdded:               "#99ffe4",
			DiffRemoved:             "#ff8080",
			DiffContext:             "#a0a0a0",
			DiffHunkHeader:          "#a0a0a0",
			DiffHighlightAdded:      "#99ffe4",
			DiffHighlightRemoved:    "#ff8080",
			DiffAddedBg:             "#e8f5e8",
			DiffRemovedBg:           "#f5e8e8",
			DiffContextBg:           "#f8f8f8",
			DiffLineNumber:          "#6a6a6a",
			DiffAddedLineNumberBg:   "#e8f5e8",
			DiffRemovedLineNumberBg: "#f5e8e8",
			Error:                   "#ff8080",
			Warning:                 "#ffc799",
			Success:                 "#99ffe4",
			Info:                    "#ffc799",
			MarkdownText:            "#101010",
			MarkdownHeading:         "#ffc799",
			MarkdownLink:            "#ffc799",
			MarkdownLinkText:        "#a0a0a0",
			MarkdownCode:            "#a0a0a0",
			MarkdownBlockQuote:      "#101010",
			MarkdownEmph:            "#101010",
			MarkdownStrong:          "#101010",
			MarkdownHorizontalRule:  "#65737e",
			MarkdownListItem:        "#101010",
			MarkdownListEnumeration: "#101010",
			MarkdownImage:           "#ffc799",
			MarkdownImageText:       "#a0a0a0",
			MarkdownCodeBlock:       "#101010",
			SyntaxComment:           "#8b8b8b",
			SyntaxKeyword:           "#a0a0a0",
			SyntaxFunction:          "#ffc799",
			SyntaxVariable:          "#101010",
			SyntaxString:            "#99ffe4",
			SyntaxNumber:            "#ffc799",
			SyntaxType:              "#ffc799",
			SyntaxOperator:          "#a0a0a0",
			SyntaxPunctuation:       "#101010",
		},
	},
	"zenburn": {
		Dark: ThemePalette{
			Name:                    "zenburn",
			Mode:                    "dark",
			Primary:                 "#8cd0d3",
			Secondary:               "#dc8cc3",
			Accent:                  "#93e0e3",
			Background:              "#3f3f3f",
			BackgroundPanel:         "#4f4f4f",
			BackgroundElement:       "#5f5f5f",
			PopupBg:                 "#5f5f5f",
			Text:                    "#dcdccc",
			TextMuted:               "#9f9f9f",
			Border:                  "#5f5f5f",
			BorderActive:            "#8cd0d3",
			BorderSubtle:            "#4f4f4f",
			DiffAdded:               "#7f9f7f",
			DiffRemoved:             "#cc9393",
			DiffContext:             "#9f9f9f",
			DiffHunkHeader:          "#93e0e3",
			DiffHighlightAdded:      "#8fb28f",
			DiffHighlightRemoved:    "#dca3a3",
			DiffAddedBg:             "#4f5f4f",
			DiffRemovedBg:           "#5f4f4f",
			DiffContextBg:           "#4f4f4f",
			DiffLineNumber:          "#d2d2d2",
			DiffAddedLineNumberBg:   "#4f5f4f",
			DiffRemovedLineNumberBg: "#5f4f4f",
			Error:                   "#cc9393",
			Warning:                 "#f0dfaf",
			Success:                 "#7f9f7f",
			Info:                    "#dfaf8f",
			MarkdownText:            "#dcdccc",
			MarkdownHeading:         "#f0dfaf",
			MarkdownLink:            "#8cd0d3",
			MarkdownLinkText:        "#93e0e3",
			MarkdownCode:            "#7f9f7f",
			MarkdownBlockQuote:      "#9f9f9f",
			MarkdownEmph:            "#e0cf9f",
			MarkdownStrong:          "#dfaf8f",
			MarkdownHorizontalRule:  "#9f9f9f",
			MarkdownListItem:        "#8cd0d3",
			MarkdownListEnumeration: "#93e0e3",
			MarkdownImage:           "#8cd0d3",
			MarkdownImageText:       "#93e0e3",
			MarkdownCodeBlock:       "#dcdccc",
			SyntaxComment:           "#7f9f7f",
			SyntaxKeyword:           "#f0dfaf",
			SyntaxFunction:          "#8cd0d3",
			SyntaxVariable:          "#dcdccc",
			SyntaxString:            "#cc9393",
			SyntaxNumber:            "#8fb28f",
			SyntaxType:              "#93e0e3",
			SyntaxOperator:          "#f0dfaf",
			SyntaxPunctuation:       "#dcdccc",
		},
		Light: ThemePalette{
			Name:                    "zenburn",
			Mode:                    "light",
			Primary:                 "#5f7f8f",
			Secondary:               "#8f5f8f",
			Accent:                  "#5f8f8f",
			Background:              "#ffffef",
			BackgroundPanel:         "#f5f5e5",
			BackgroundElement:       "#ebebdb",
			PopupBg:                 "#ebebdb",
			Text:                    "#3f3f3f",
			TextMuted:               "#6f6f6f",
			Border:                  "#d0d0c0",
			BorderActive:            "#5f7f8f",
			BorderSubtle:            "#e0e0d0",
			DiffAdded:               "#5f8f5f",
			DiffRemoved:             "#8f5f5f",
			DiffContext:             "#6f6f6f",
			DiffHunkHeader:          "#5f8f8f",
			DiffHighlightAdded:      "#5f8f5f",
			DiffHighlightRemoved:    "#8f5f5f",
			DiffAddedBg:             "#efffef",
			DiffRemovedBg:           "#ffefef",
			DiffContextBg:           "#f5f5e5",
			DiffLineNumber:          "#6f6f6f",
			DiffAddedLineNumberBg:   "#efffef",
			DiffRemovedLineNumberBg: "#ffefef",
			Error:                   "#8f5f5f",
			Warning:                 "#8f8f5f",
			Success:                 "#5f8f5f",
			Info:                    "#8f7f5f",
			MarkdownText:            "#3f3f3f",
			MarkdownHeading:         "#8f8f5f",
			MarkdownLink:            "#5f7f8f",
			MarkdownLinkText:        "#5f8f8f",
			MarkdownCode:            "#5f8f5f",
			MarkdownBlockQuote:      "#6f6f6f",
			MarkdownEmph:            "#8f8f5f",
			MarkdownStrong:          "#8f7f5f",
			MarkdownHorizontalRule:  "#6f6f6f",
			MarkdownListItem:        "#5f7f8f",
			MarkdownListEnumeration: "#5f8f8f",
			MarkdownImage:           "#5f7f8f",
			MarkdownImageText:       "#5f8f8f",
			MarkdownCodeBlock:       "#3f3f3f",
			SyntaxComment:           "#5f7f5f",
			SyntaxKeyword:           "#8f8f5f",
			SyntaxFunction:          "#5f7f8f",
			SyntaxVariable:          "#3f3f3f",
			SyntaxString:            "#8f5f5f",
			SyntaxNumber:            "#5f8f5f",
			SyntaxType:              "#5f8f8f",
			SyntaxOperator:          "#8f8f5f",
			SyntaxPunctuation:       "#3f3f3f",
		},
	},
}

// themeLightAliases maps legacy "-light" theme names to their base theme in light mode.
var themeLightAliases = map[string]string{
	"opencode-light":         "opencode",
	"opencode-classic-light": "opencode-classic",
	"catppuccin-latte":       "catppuccin",
	"catppuccin-light":       "catppuccin",
	"everforest-light":       "everforest",
	"flexoki-light":          "flexoki",
	"github-light":           "github",
	"gruvbox-light":          "gruvbox",
	"material-light":         "material",
	"solarized-light":        "solarized",
	"tokyonight-light":       "tokyonight",
	"rosepine-light":         "rosepine",
}

// legacyExtraThemes preserves extra community theme aliases from prior pig-opencode releases.
var legacyExtraThemes = map[string]ThemePalette{
	"alabaster": {
		Name:              "alabaster",
		Primary:           "#71ade7",
		Secondary:         "#71ade7",
		Accent:            "#cc8bc9",
		Background:        "#090d0e",
		BackgroundPanel:   "#0e1415",
		BackgroundElement: "#1d2324",
		Text:              "#cecece",
		TextMuted:         "#787a7b",
		Border:            "#3e4243",
		BorderActive:      "#5f6263",
		BorderSubtle:      "#2d3233",
		DiffAdded:         "#6abf40",
		DiffRemoved:       "#e06c65",
		DiffAddedBg:       "#1f331d",
		DiffRemovedBg:     "#342423",
		Error:             "#e06c65",
		Warning:           "#dfdf8e",
		Success:           "#95cb82",
		Info:              "#71ade7",
	},
	"amoled": {
		Name:              "amoled",
		Primary:           "#b388ff",
		Secondary:         "#18ffff",
		Accent:            "#ff4081",
		Background:        "#000000",
		BackgroundPanel:   "#000000",
		BackgroundElement: "#141414",
		Text:              "#ffffff",
		TextMuted:         "#8c8c8c",
		Border:            "#404040",
		BorderActive:      "#6b6b6b",
		BorderSubtle:      "#292929",
		DiffAdded:         "#00ff88",
		DiffRemoved:       "#ff1744",
		DiffAddedBg:       "#002e18",
		DiffRemovedBg:     "#2e040c",
		Error:             "#ff1744",
		Warning:           "#ffea00",
		Success:           "#00ff88",
		Info:              "#18ffff",
	},
	"cyberdream": {
		Name:              "cyberdream",
		Primary:           "#5ea1ff",
		Secondary:         "#5ea1ff",
		Accent:            "#bd5eff",
		Background:        "#0e1011",
		BackgroundPanel:   "#16181a",
		BackgroundElement: "#292a2c",
		Text:              "#ffffff",
		TextMuted:         "#969798",
		Border:            "#505253",
		BorderActive:      "#78797a",
		BorderSubtle:      "#3b3d3f",
		DiffAdded:         "#5eff6c",
		DiffRemoved:       "#ff6e5e",
		DiffAddedBg:       "#234229",
		DiffRemovedBg:     "#402726",
		Error:             "#ff6e5e",
		Warning:           "#f1ff5e",
		Success:           "#5eff6c",
		Info:              "#5ef1ff",
	},
	"dune": {
		Name:              "dune",
		Primary:           "#e6b450",
		Secondary:         "#e6b450",
		Accent:            "#e8835c",
		Background:        "#12100b",
		BackgroundPanel:   "#1b1811",
		BackgroundElement: "#2c2921",
		Text:              "#f0e9d6",
		TextMuted:         "#908b7d",
		Border:            "#504c42",
		BorderActive:      "#747064",
		BorderSubtle:      "#3d3931",
		DiffAdded:         "#95c76f",
		DiffRemoved:       "#eb6b5e",
		DiffAddedBg:       "#313822",
		DiffRemovedBg:     "#40271f",
		Error:             "#eb6b5e",
		Warning:           "#f2c45a",
		Success:           "#95c76f",
		Info:              "#73c4c9",
	},
	"eink": {
		Name:              "eink",
		Primary:           "#a8a8ad",
		Secondary:         "#a8a8ad",
		Accent:            "#c2c2c7",
		Background:        "#0f0f0e",
		BackgroundPanel:   "#171716",
		BackgroundElement: "#282726",
		Text:              "#e6e5e0",
		TextMuted:         "#898885",
		Border:            "#4b4a48",
		BorderActive:      "#6e6e6b",
		BorderSubtle:      "#383836",
		DiffAdded:         "#8ab89a",
		DiffRemoved:       "#cf8a8a",
		DiffAddedBg:       "#2c342e",
		DiffRemovedBg:     "#382c2b",
		Error:             "#cf8a8a",
		Warning:           "#c9b382",
		Success:           "#8ab89a",
		Info:              "#a8a8ad",
	},
	"espresso": {
		Name:              "espresso",
		Primary:           "#e09052",
		Secondary:         "#e09052",
		Accent:            "#d98ca3",
		Background:        "#140e0c",
		BackgroundPanel:   "#1e1612",
		BackgroundElement: "#2f2622",
		Text:              "#efe1d4",
		TextMuted:         "#91867d",
		Border:            "#524942",
		BorderActive:      "#766b63",
		BorderSubtle:      "#3f3631",
		DiffAdded:         "#8ec479",
		DiffRemoved:       "#e86f61",
		DiffAddedBg:       "#323525",
		DiffRemovedBg:     "#422620",
		Error:             "#e86f61",
		Warning:           "#e8bd70",
		Success:           "#8ec479",
		Info:              "#7ec2cf",
	},
	"modus": {
		Name:              "modus",
		Primary:           "#2fafff",
		Secondary:         "#2fafff",
		Accent:            "#b6a0ff",
		Background:        "#000000",
		BackgroundPanel:   "#000000",
		BackgroundElement: "#141414",
		Text:              "#ffffff",
		TextMuted:         "#8c8c8c",
		Border:            "#404040",
		BorderActive:      "#6b6b6b",
		BorderSubtle:      "#292929",
		DiffAdded:         "#44bc44",
		DiffRemoved:       "#ff5f59",
		DiffAddedBg:       "#0c220c",
		DiffRemovedBg:     "#2e1110",
		Error:             "#ff5f59",
		Warning:           "#d0bc00",
		Success:           "#44bc44",
		Info:              "#00d3d0",
	},
	"oc-2": {
		Name:              "oc-2",
		Primary:           "#fab283",
		Secondary:         "#7699fe",
		Accent:            "#a383e2",
		Background:        "#080808",
		BackgroundPanel:   "#141414",
		BackgroundElement: "#181818",
		PopupBg:           "#202020",
		SelectionBg:       "#23344b",
		SelectionBorder:   "#7699fe",
		Text:              "#ffffff",
		TextMuted:         "#808080",
		Border:            "#484848",
		BorderActive:      "#7699fe",
		BorderSubtle:      "#303030",
		DiffAdded:         "#c8ffc4",
		DiffRemoved:       "#fc533a",
		DiffAddedBg:       "#3d473d",
		DiffRemovedBg:     "#472824",
		Error:             "#ef6c6c",
		Warning:           "#f5a742",
		Success:           "#9ee77a",
		Info:              "#7699fe",
	},
	"onedark": {
		Name:              "onedark",
		Primary:           "#61afef",
		Secondary:         "#d19a66",
		Accent:            "#56b6c2",
		Background:        "#1a1d22",
		BackgroundPanel:   "#282c34",
		BackgroundElement: "#32373f",
		Text:              "#abb2bf",
		TextMuted:         "#707680",
		Border:            "#494e57",
		BorderActive:      "#5f646e",
		BorderSubtle:      "#3d414a",
		DiffAdded:         "#aad482",
		DiffRemoved:       "#e8828b",
		DiffAddedBg:       "#3f4a42",
		DiffRemovedBg:     "#4b3b44",
		Error:             "#e06c75",
		Warning:           "#e5c07b",
		Success:           "#98c379",
		Info:              "#d19a66",
	},
	"onedarkpro": {
		Name:              "onedarkpro",
		Primary:           "#61afef",
		Secondary:         "#56b6c2",
		Accent:            "#e06c75",
		Background:        "#14161b",
		BackgroundPanel:   "#1e222a",
		BackgroundElement: "#292e36",
		Text:              "#abb2bf",
		TextMuted:         "#6c717c",
		Border:            "#41464f",
		BorderActive:      "#595e69",
		BorderSubtle:      "#353942",
		DiffAdded:         "#4b815a",
		DiffRemoved:       "#b2555f",
		DiffAddedBg:       "#263333",
		DiffRemovedBg:     "#392b34",
		Error:             "#e06c75",
		Warning:           "#e5c07b",
		Success:           "#98c379",
		Info:              "#56b6c2",
	},
	"oxocarbon": {
		Name:              "oxocarbon",
		Primary:           "#33b1ff",
		Secondary:         "#33b1ff",
		Accent:            "#be95ff",
		Background:        "#0e0e0e",
		BackgroundPanel:   "#161616",
		BackgroundElement: "#282828",
		Text:              "#f2f4f8",
		TextMuted:         "#8f9092",
		Border:            "#4d4e4e",
		BorderActive:      "#727375",
		BorderSubtle:      "#393a3a",
		DiffAdded:         "#42be65",
		DiffRemoved:       "#ee5396",
		DiffAddedBg:       "#1e3424",
		DiffRemovedBg:     "#3d212d",
		Error:             "#ee5396",
		Warning:           "#f1c21b",
		Success:           "#42be65",
		Info:              "#3ddbd9",
	},
	"poimandres": {
		Name:              "poimandres",
		Primary:           "#5de4c7",
		Secondary:         "#5de4c7",
		Accent:            "#add7ff",
		Background:        "#12141a",
		BackgroundPanel:   "#1b1e28",
		BackgroundElement: "#2b2f39",
		Text:              "#e4f0fb",
		TextMuted:         "#8a929c",
		Border:            "#4d525d",
		BorderActive:      "#6f7681",
		BorderSubtle:      "#3b404a",
		DiffAdded:         "#5de4c7",
		DiffRemoved:       "#d0679d",
		DiffAddedBg:       "#274245",
		DiffRemovedBg:     "#3c2b3d",
		Error:             "#d0679d",
		Warning:           "#fffac2",
		Success:           "#5de4c7",
		Info:              "#89ddff",
	},
	"sakura": {
		Name:              "sakura",
		Primary:           "#f26cb2",
		Secondary:         "#f26cb2",
		Accent:            "#d58cff",
		Background:        "#170d14",
		BackgroundPanel:   "#24141f",
		BackgroundElement: "#352530",
		Text:              "#f9e8f1",
		TextMuted:         "#998992",
		Border:            "#594954",
		BorderActive:      "#7d6d77",
		BorderSubtle:      "#463641",
		DiffAdded:         "#7ddba6",
		DiffRemoved:       "#ff6b8b",
		DiffAddedBg:       "#343837",
		DiffRemovedBg:     "#4b2432",
		Error:             "#ff6b8b",
		Warning:           "#f5c77e",
		Success:           "#7ddba6",
		Info:              "#ffa6d8",
	},
	"shadesofpurple": {
		Name:              "shadesofpurple",
		Primary:           "#c792ff",
		Secondary:         "#7dd4ff",
		Accent:            "#ff7ac6",
		Background:        "#110a1c",
		BackgroundPanel:   "#1a102b",
		BackgroundElement: "#2c223c",
		Text:              "#f5f0ff",
		TextMuted:         "#928ba0",
		Border:            "#514860",
		BorderActive:      "#766e84",
		BorderSubtle:      "#3d344d",
		DiffAdded:         "#53c39f",
		DiffRemoved:       "#d85aa0",
		DiffAddedBg:       "#243040",
		DiffRemovedBg:     "#3c1d40",
		Error:             "#ff7ac6",
		Warning:           "#ffd580",
		Success:           "#7be0b0",
		Info:              "#7dd4ff",
	},
	"vscode": {
		Name:              "vscode",
		Primary:           "#0078d4",
		Secondary:         "#0078d4",
		Accent:            "#c586c0",
		Background:        "#141414",
		BackgroundPanel:   "#1f1f1f",
		BackgroundElement: "#2d2d2d",
		Text:              "#cccccc",
		TextMuted:         "#7e7e7e",
		Border:            "#4a4a4a",
		BorderActive:      "#686868",
		BorderSubtle:      "#3b3b3b",
		DiffAdded:         "#2ea043",
		DiffRemoved:       "#f14c4c",
		DiffAddedBg:       "#223625",
		DiffRemovedBg:     "#452727",
		Error:             "#f14c4c",
		Warning:           "#cca700",
		Success:           "#4ec9b0",
		Info:              "#3794ff",
	},
	"witchhazel": {
		Name:              "witchhazel",
		Primary:           "#ceb1ff",
		Secondary:         "#ceb1ff",
		Accent:            "#ffb8d1",
		Background:        "#1a1623",
		BackgroundPanel:   "#282236",
		BackgroundElement: "#393345",
		Text:              "#f8f8f2",
		TextMuted:         "#9a989d",
		Border:            "#5c5865",
		BorderActive:      "#7f7c85",
		BorderSubtle:      "#494454",
		DiffAdded:         "#c2ffdf",
		DiffRemoved:       "#ff6e8e",
		DiffAddedBg:       "#444a54",
		DiffRemovedBg:     "#4f3046",
		Error:             "#ff6e8e",
		Warning:           "#fff352",
		Success:           "#c2ffdf",
		Info:              "#1bc5e0",
	},
}

// builtinThemes preserves direct lookup compatibility for tests and callers.
var builtinThemes = buildLegacyThemeMap()

func buildLegacyThemeMap() map[string]ThemePalette {
	m := make(map[string]ThemePalette, len(builtinThemePairs)+len(themeLightAliases)+2)
	for k, pair := range builtinThemePairs {
		m[k] = pair.Dark
	}
	for alias, base := range themeLightAliases {
		if pair, ok := builtinThemePairs[base]; ok {
			p := pair.Light
			p.Name = alias
			m[alias] = p
		}
	}
	m["system"] = GenerateSystemTheme("", "", ThemeModeDark)
	m["catppuccin-mocha"] = builtinThemePairs["catppuccin"].Dark
	for k, v := range legacyExtraThemes {
		if _, exists := m[k]; !exists {
			m[k] = v
		}
	}
	return m
}

// ListAllThemeNames returns sorted unique theme names including "system", built-ins, and custom themes.
func ListAllThemeNames() []string {
	seen := make(map[string]struct{}, len(builtinThemePairs)+4)
	for k := range builtinThemePairs {
		seen[k] = struct{}{}
	}
	seen["system"] = struct{}{}
	customThemesMu.RLock()
	for k := range customThemes {
		seen[k] = struct{}{}
	}
	customThemesMu.RUnlock()
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i]) < strings.ToLower(out[j])
	})
	return out
}

// LookupThemeMode looks up a theme by name and mode (custom > system > built-in > legacy alias).
func LookupThemeMode(name string, mode ThemeMode) (ThemePalette, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return ThemePalette{}, false
	}
	if mode == "" {
		mode = ThemeModeDark
	}
	if key == "system" {
		return GenerateSystemTheme("", "", mode), true
	}
	customThemesMu.RLock()
	if pair, ok := customThemes[key]; ok {
		customThemesMu.RUnlock()
		return pair.ForMode(mode), true
	}
	customThemesMu.RUnlock()
	if pair, ok := builtinThemePairs[key]; ok {
		return pair.ForMode(mode), true
	}
	if base, ok := themeLightAliases[key]; ok {
		if pair, ok2 := builtinThemePairs[base]; ok2 {
			p := pair.Light
			p.Name = key
			return p, true
		}
	}
	if t, ok := builtinThemes[key]; ok {
		return t, true
	}
	return ThemePalette{}, false
}

// ResolveTheme looks up a built-in OpenCode theme by name (case-insensitive),
// falling back to the default "opencode" dark theme.
func ResolveTheme(name string) ThemePalette {
	if t, ok := LookupThemeMode(name, ThemeModeDark); ok {
		return t
	}
	return builtinThemePairs["opencode"].Dark
}

// LookupTheme returns the OpenCode theme palette for name (case-insensitive)
// without falling back to the default theme.
func LookupTheme(name string) (ThemePalette, bool) {
	return LookupThemeMode(name, ThemeModeDark)
}

// renderThemeSwatch returns a compact 5-color ANSI swatch preview (█████) using
// the theme's background, accent, primary, success, and warning colors.
// When noColor is true, returns empty string so NO_COLOR output stays plain.
func renderThemeSwatch(t ThemePalette, rowBg string, noColor bool) string {
	if noColor {
		return ""
	}
	colors := [5]string{t.Background, t.Accent, t.Primary, t.Success, t.Warning}
	bgSeq := bgHex(rowBg)
	var b strings.Builder
	b.Grow(128)
	for _, c := range colors {
		if c == "" {
			c = t.Primary
		}
		b.WriteString(fgHex(c))
		b.WriteString(bgSeq)
		b.WriteString("█")
	}
	b.WriteString(ansiReset)
	return b.String()
}

func parseHexRGB(hex string) (r, g, b uint8, ok bool) {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return 0, 0, 0, false
	}
	rv, err1 := strconv.ParseUint(s[0:2], 16, 8)
	gv, err2 := strconv.ParseUint(s[2:4], 16, 8)
	bv, err3 := strconv.ParseUint(s[4:6], 16, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return uint8(rv), uint8(gv), uint8(bv), true
}

func noColorEnabled() bool {
	return os.Getenv("NO_COLOR") != ""
}

func fgHex(hex string) string {
	r, g, b, ok := parseHexRGB(hex)
	if !ok {
		return ""
	}
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
}

func bgHex(hex string) string {
	r, g, b, ok := parseHexRGB(hex)
	if !ok {
		return ""
	}
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", r, g, b)
}

// tint blends fg over bg by factor alpha in [0, 1] and returns a #rrggbb string.
func tint(bg, fg string, alpha float64) string {
	br, bgc, bb, ok1 := parseHexRGB(bg)
	fr, fgc, fb, ok2 := parseHexRGB(fg)
	if !ok1 || !ok2 {
		return fg
	}
	if alpha < 0 {
		alpha = 0
	}
	if alpha > 1 {
		alpha = 1
	}
	mix := func(a, b uint8) uint8 {
		v := math.Round(float64(a)*(1-alpha) + float64(b)*alpha)
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v)
	}
	return fmt.Sprintf("#%02x%02x%02x", mix(br, fr), mix(bgc, fgc), mix(bb, fb))
}

func styleFg(hex, s string) string {
	if s == "" {
		return ""
	}
	return fgHex(hex) + s + ansiReset
}

func styleFgBold(hex, s string) string {
	if s == "" {
		return ""
	}
	return ansiBold + fgHex(hex) + s + ansiReset
}

func styleFgBg(fg, bg, s string) string {
	if s == "" {
		return ""
	}
	return fgHex(fg) + bgHex(bg) + s + ansiReset
}

// stripColorANSI removes ANSI color/SGR sequences when NO_COLOR is active.
func stripColorANSI(s string) string {
	return stripANSI(s)
}

// visibleWidth returns the terminal cell width of s, ignoring ANSI CSI/OSC sequences.
func visibleWidth(s string) int {
	w := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i = skipANSI(s, i)
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && sz == 1 {
			i++
			continue
		}
		w += runeWidth(r)
		i += sz
	}
	return w
}

// stripANSI removes ANSI CSI/OSC escape sequences from s.
func stripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i = skipANSI(s, i)
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func skipANSI(s string, i int) int {
	n := len(s)
	if i+1 >= n {
		return n
	}
	switch s[i+1] {
	case '[': // CSI
		j := i + 2
		for j < n && (s[j] < 0x40 || s[j] > 0x7e) {
			j++
		}
		if j < n {
			return j + 1
		}
		return n
	case ']': // OSC
		j := i + 2
		for j < n {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < n && s[j+1] == '\\' {
				return j + 2
			}
			j++
		}
		return n
	default:
		return i + 2
	}
}

func runeWidth(r rune) int {
	if r < 0x20 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	// Zero-width joiners, format controls, combining marks, and variation selectors (incl. VS16/ZWJ).
	if r == 0x00ad || r == 0x200b || r == 0x200c || r == 0x200d || r == 0x2060 || r == 0xfeff ||
		(r >= 0x0300 && r <= 0x036f) ||
		(r >= 0x1ab0 && r <= 0x1aff) ||
		(r >= 0x1dc0 && r <= 0x1dff) ||
		(r >= 0x20d0 && r <= 0x20ff) ||
		(r >= 0xfe00 && r <= 0xfe0f) ||
		(r >= 0xfe20 && r <= 0xfe2f) ||
		(r >= 0xe0100 && r <= 0xe01ef) {
		return 0
	}
	// Wide BMP emoji presentation symbols (⚡, ✅, ❌, ⭐, ✨, etc.) & East Asian Wide / Emoji ranges.
	switch r {
	case 0x231a, 0x231b, 0x2329, 0x232a, 0x23e9, 0x23ea, 0x23eb, 0x23ec, 0x23f0, 0x23f3,
		0x25fd, 0x25fe, 0x2614, 0x2615, 0x267f, 0x2693, 0x26a1, 0x26aa, 0x26ab,
		0x26bd, 0x26be, 0x26c4, 0x26c5, 0x26ce, 0x26d4, 0x26ea, 0x26f2, 0x26f3, 0x26f5, 0x26fa, 0x26fd,
		0x2705, 0x270a, 0x270b, 0x2728, 0x274c, 0x274e, 0x2753, 0x2754, 0x2755, 0x2757,
		0x2795, 0x2796, 0x2797, 0x27b0, 0x27bf, 0x2b1b, 0x2b1c, 0x2b50, 0x2b55:
		return 2
	}
	if (r >= 0x1100 && r <= 0x115f) ||
		(r >= 0x2648 && r <= 0x2653) ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xa960 && r <= 0xa97c) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f004 && r <= 0x1f0cf) ||
		(r >= 0x1f18e && r <= 0x1f1ff) ||
		(r >= 0x1f200 && r <= 0x1f251) ||
		(r >= 0x1f300 && r <= 0x1faff) ||
		(r >= 0x20000 && r <= 0x3fffd) {
		return 2
	}
	return 1
}

// clipANSI truncates s to at most maxCols visible terminal cells, preserving ANSI
// sequences and appending ansiReset if truncated while styled.
func clipANSI(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if visibleWidth(s) <= maxCols {
		return s
	}
	var b strings.Builder
	w := 0
	hasANSI := false
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			next := skipANSI(s, i)
			b.WriteString(s[i:next])
			hasANSI = true
			i = next
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		rw := runeWidth(r)
		if w+rw > maxCols {
			break
		}
		b.WriteString(s[i : i+sz])
		w += rw
		i += sz
	}
	if hasANSI {
		b.WriteString(ansiReset)
	}
	return b.String()
}

// padRightANSI pads s with spaces on the right to reach width cells.
func padRightANSI(s string, width int) string {
	w := visibleWidth(s)
	if w >= width {
		return clipANSI(s, width)
	}
	return s + strings.Repeat(" ", width-w)
}

// padRightBg pads s with bg-colored spaces on the right to reach width cells.
func padRightBg(s, bg string, width int) string {
	clipped := clipANSI(s, width)
	w := visibleWidth(clipped)
	if w >= width {
		return clipped
	}
	return clipped + bgHex(bg) + strings.Repeat(" ", width-w) + ansiReset
}

// paintRowOnBg paints line across the full cols width on the given background hex,
// ensuring internal ANSI resets restore bg instead of bleeding the terminal default.
func paintRowOnBg(line, bg string, cols int) string {
	if cols <= 0 {
		return ""
	}
	clipped := clipANSI(line, cols)
	w := visibleWidth(clipped)
	bgSeq := bgHex(bg)
	if bgSeq == "" {
		if w < cols {
			return clipped + strings.Repeat(" ", cols-w)
		}
		return clipped
	}
	if clipped == "" {
		return bgSeq + strings.Repeat(" ", cols) + ansiReset
	}
	body := strings.ReplaceAll(clipped, ansiReset, ansiReset+bgSeq)
	var b strings.Builder
	b.Grow(len(bgSeq) + len(body) + (cols - w) + 2*len(ansiReset) + len(bgSeq))
	b.WriteString(bgSeq)
	b.WriteString(body)
	if w < cols {
		b.WriteString(ansiReset)
		b.WriteString(bgSeq)
		b.WriteString(strings.Repeat(" ", cols-w))
	}
	b.WriteString(ansiReset)
	return b.String()
}

// wrapPlain wraps plain text to maxCols per line, preserving explicit newlines.
func wrapPlain(text string, maxCols int) []string {
	if maxCols <= 0 {
		maxCols = 1
	}
	rawLines := strings.Split(text, "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if line == "" {
			out = append(out, "")
			continue
		}
		for len(line) > 0 {
			if visibleWidth(line) <= maxCols {
				out = append(out, line)
				break
			}
			// Find break point at or before maxCols.
			cut := 0
			lastSpace := -1
			w := 0
			for i := 0; i < len(line); {
				r, sz := utf8.DecodeRuneInString(line[i:])
				rw := runeWidth(r)
				if w+rw > maxCols {
					break
				}
				if r == ' ' || r == '\t' {
					lastSpace = i
				}
				w += rw
				i += sz
				cut = i
			}
			if cut == 0 {
				// Single wide rune wider than maxCols; advance at least one rune.
				_, sz := utf8.DecodeRuneInString(line)
				cut = sz
			}
			if lastSpace > 0 && lastSpace < cut {
				out = append(out, strings.TrimRight(line[:lastSpace], " \t"))
				line = strings.TrimLeft(line[lastSpace+1:], " \t")
			} else {
				out = append(out, line[:cut])
				line = line[cut:]
			}
		}
	}
	return out
}

// wrapPlainUser wraps UserMessage text to match OpenTUI's word wrapping, which also
// allows breaking after '/' in long paths so URLs/paths split cleanly on path separators.
func wrapPlainUser(text string, maxCols int) []string {
	if maxCols <= 0 {
		maxCols = 1
	}
	rawLines := strings.Split(text, "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if line == "" {
			out = append(out, "")
			continue
		}
		for len(line) > 0 {
			if visibleWidth(line) <= maxCols {
				out = append(out, line)
				break
			}
			cut := 0
			lastSpace := -1
			lastBreakAfter := -1
			w := 0
			for i := 0; i < len(line); {
				r, sz := utf8.DecodeRuneInString(line[i:])
				rw := runeWidth(r)
				if w+rw > maxCols {
					break
				}
				if r == ' ' || r == '\t' {
					lastSpace = i
				} else if r == '/' {
					lastBreakAfter = i + sz
				}
				w += rw
				i += sz
				cut = i
			}
			if cut == 0 {
				_, sz := utf8.DecodeRuneInString(line)
				cut = sz
			}
			if lastBreakAfter > 0 && lastBreakAfter > lastSpace+1 && lastBreakAfter <= cut {
				out = append(out, line[:lastBreakAfter])
				line = line[lastBreakAfter:]
			} else if lastSpace > 0 && lastSpace < cut {
				out = append(out, strings.TrimRight(line[:lastSpace], " \t"))
				line = strings.TrimLeft(line[lastSpace+1:], " \t")
			} else {
				out = append(out, line[:cut])
				line = line[cut:]
			}
		}
	}
	return out
}

// StatefulColor models upstream V2 StatefulColor (`packages/theme/src/tui/resolve.ts:182`)
// with precedence: disabled > pressed > focused > selected > hovered > base.
type StatefulColor struct {
	Base     string
	Hovered  string
	Selected string
	Focused  string
	Pressed  string
	Disabled string
}

// StateFlags represents interactive widget state flags for StatefulColor resolution.
type StateFlags struct {
	Disabled bool
	Pressed  bool
	Focused  bool
	Selected bool
	Hovered  bool
}

// Resolve returns the color matching upstream precedence (disabled > pressed > focused > selected > hovered > base).
func (c StatefulColor) Resolve(f StateFlags) string {
	if f.Disabled && c.Disabled != "" {
		return c.Disabled
	}
	if f.Pressed && c.Pressed != "" {
		return c.Pressed
	}
	if f.Focused && c.Focused != "" {
		return c.Focused
	}
	if f.Selected && c.Selected != "" {
		return c.Selected
	}
	if f.Hovered && c.Hovered != "" {
		return c.Hovered
	}
	return c.Base
}

// V2ThemeTokens provides the expanded OpenCode V2 semantic token tree derived from a
// ThemePalette (matching packages/theme/src/tui/expand.ts & types.ts).
type V2ThemeTokens struct {
	TextFaint       string
	TextSelection   string
	BgSelection     string
	BgRaisedBase    string
	BgRaisedHigh    string
	BgRaisedMax     string
	ScrollbarBase   string
	FindTextCurrent string
	FindBgMatch     string
	FindBgCurrent   string

	TextActionPrimary     StatefulColor
	TextActionSecondary   StatefulColor
	TextActionDestructive StatefulColor
	TextFormfield         StatefulColor

	BgActionPrimary     StatefulColor
	BgActionSecondary   StatefulColor
	BgActionDestructive StatefulColor
	BgFormfield         StatefulColor

	TextFeedbackErrorMuted   string
	TextFeedbackWarningMuted string
	TextFeedbackSuccessMuted string
	TextFeedbackInfoMuted    string

	BgFeedbackError   string
	BgFeedbackWarning string
	BgFeedbackSuccess string
	BgFeedbackInfo    string

	Categorical []string
}

// ExpandV2Tokens derives the full V2 token set from a resolved ThemePalette.
func (t ThemePalette) ExpandV2Tokens() V2ThemeTokens {
	textFaint := tint(t.Background, t.TextMuted, 0.6)
	selBg := t.selectionBg()
	raisedBase := t.BackgroundPanel
	raisedHigh := t.BackgroundElement
	raisedMax := tint(t.BackgroundElement, t.Text, 0.08)

	return V2ThemeTokens{
		TextFaint:       textFaint,
		TextSelection:   t.Text,
		BgSelection:     selBg,
		BgRaisedBase:    raisedBase,
		BgRaisedHigh:    raisedHigh,
		BgRaisedMax:     raisedMax,
		ScrollbarBase:   t.BorderSubtle,
		FindTextCurrent: t.Background,
		FindBgMatch:     tint(t.Background, t.Warning, 0.25),
		FindBgCurrent:   t.Warning,

		TextActionPrimary: StatefulColor{
			Base:     t.Background,
			Hovered:  t.Background,
			Selected: t.Background,
			Focused:  t.Background,
			Pressed:  t.Background,
			Disabled: t.TextMuted,
		},
		TextActionSecondary: StatefulColor{
			Base:     t.Text,
			Hovered:  t.Text,
			Selected: t.Text,
			Focused:  t.Text,
			Pressed:  t.Text,
			Disabled: textFaint,
		},
		TextActionDestructive: StatefulColor{
			Base:     t.Error,
			Hovered:  t.Text,
			Selected: t.Text,
			Focused:  t.Text,
			Pressed:  t.Text,
			Disabled: tint(t.Background, t.Error, 0.45),
		},
		TextFormfield: StatefulColor{
			Base:     t.Text,
			Hovered:  t.Text,
			Selected: t.Text,
			Focused:  t.Text,
			Pressed:  t.Text,
			Disabled: textFaint,
		},

		BgActionPrimary: StatefulColor{
			Base:     t.Primary,
			Hovered:  tint(t.Primary, t.Text, 0.12),
			Selected: t.Primary,
			Focused:  t.Primary,
			Pressed:  tint(t.Primary, t.Background, 0.15),
			Disabled: t.BackgroundElement,
		},
		BgActionSecondary: StatefulColor{
			Base:     t.BackgroundElement,
			Hovered:  raisedMax,
			Selected: selBg,
			Focused:  selBg,
			Pressed:  t.BackgroundPanel,
			Disabled: t.BackgroundPanel,
		},
		BgActionDestructive: StatefulColor{
			Base:     tint(t.Background, t.Error, 0.18),
			Hovered:  t.Error,
			Selected: t.Error,
			Focused:  t.Error,
			Pressed:  tint(t.Error, t.Background, 0.2),
			Disabled: t.BackgroundPanel,
		},
		BgFormfield: StatefulColor{
			Base:     t.BackgroundElement,
			Hovered:  raisedMax,
			Selected: selBg,
			Focused:  t.BackgroundElement,
			Pressed:  t.BackgroundPanel,
			Disabled: t.BackgroundPanel,
		},

		TextFeedbackErrorMuted:   tint(t.Background, t.Error, 0.65),
		TextFeedbackWarningMuted: tint(t.Background, t.Warning, 0.65),
		TextFeedbackSuccessMuted: tint(t.Background, t.Success, 0.65),
		TextFeedbackInfoMuted:    tint(t.Background, t.Info, 0.65),

		BgFeedbackError:   tint(t.Background, t.Error, 0.15),
		BgFeedbackWarning: tint(t.Background, t.Warning, 0.15),
		BgFeedbackSuccess: tint(t.Background, t.Success, 0.15),
		BgFeedbackInfo:    tint(t.Background, t.Info, 0.15),

		Categorical: []string{
			t.Primary, t.Secondary, t.Accent, t.Info, t.Success, t.Warning, t.Error,
		},
	}
}
