package ui

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Theme is one colour scheme; t cycles through them and the choice is saved.
type Theme struct {
	Name     string
	Bg, Fg   color.Color
	Dim      color.Color
	Line     color.Color
	Accent   color.Color
	AccentBg color.Color // selected row in the focused pane
	Sel      color.Color // selected row elsewhere
	StatusBg color.Color
	StatusFg color.Color
	You      color.Color
	Claude   color.Color
	Tool     color.Color
	Edit     color.Color
	Err      color.Color
	HlBg     color.Color
	HlFg     color.Color
	Code     color.Color
	// Mono themes (ink, paper) tell kinds apart by weight and underline instead of colour.
	Mono bool
	// Chips draws pane titles as filled labels instead of text cut into the border.
	Chips bool
}

func c(hex string) color.Color { return lipgloss.Color(hex) }

// Themes in the order t cycles through them.
var Themes = []Theme{
	{Name: "modern", Bg: c("#15161A"), Fg: c("#DCDFE6"), Dim: c("#7D8290"), Line: c("#2A2D35"), Accent: c("#FF8AA6"), AccentBg: c("#3A2530"), Sel: c("#23262E"), StatusBg: c("#1E2026"), StatusFg: c("#DCDFE6"),
		You: c("#8FB4FF"), Claude: c("#C9CDD6"), Tool: c("#5B606C"), Edit: c("#6EE7A8"), Err: c("#FF6B6B"), HlBg: c("#FF8AA6"), HlFg: c("#15161A"), Code: c("#FFC48A"), Chips: true},
	{Name: "basalt", Bg: c("#1D2125"), Fg: c("#D3D8DD"), Dim: c("#7E8790"), Line: c("#3B434B"), Accent: c("#E2B15B"), AccentBg: c("#3A3325"), Sel: c("#2A3036"), StatusBg: c("#2C3238"), StatusFg: c("#D3D8DD"),
		You: c("#86A9E6"), Claude: c("#C3C9D0"), Tool: c("#69727C"), Edit: c("#80C79B"), Err: c("#E7887A"), HlBg: c("#6B5520"), HlFg: c("#FFF3D6"), Code: c("#E9C98E")},
	{Name: "basalt-light", Bg: c("#EDEFEB"), Fg: c("#23292F"), Dim: c("#69717A"), Line: c("#B8BFC4"), Accent: c("#A36A00"), AccentBg: c("#F4E2BF"), Sel: c("#E0E4DF"), StatusBg: c("#DCE0DB"), StatusFg: c("#23292F"),
		You: c("#2C55B1"), Claude: c("#3E4650"), Tool: c("#8E969E"), Edit: c("#2D7A4D"), Err: c("#B53A2A"), HlBg: c("#F2D27A"), HlFg: c("#23292F"), Code: c("#8A5A00")},
	{Name: "phosphor", Bg: c("#06100A"), Fg: c("#63E08A"), Dim: c("#2F8A4E"), Line: c("#1A4A2B"), Accent: c("#B8FFCB"), AccentBg: c("#123D22"), Sel: c("#0D2416"), StatusBg: c("#0F2A19"), StatusFg: c("#63E08A"),
		You: c("#D2FFDD"), Claude: c("#63E08A"), Tool: c("#2A7444"), Edit: c("#39FF7A"), Err: c("#FFB547"), HlBg: c("#39FF7A"), HlFg: c("#06100A"), Code: c("#A6FFBF")},
	{Name: "ink", Bg: c("#000000"), Fg: c("#FFFFFF"), Dim: c("#8C8C8C"), Line: c("#4D4D4D"), Accent: c("#FFFFFF"), AccentBg: c("#333333"), Sel: c("#1A1A1A"), StatusBg: c("#FFFFFF"), StatusFg: c("#000000"),
		You: c("#FFFFFF"), Claude: c("#BFBFBF"), Tool: c("#6E6E6E"), Edit: c("#FFFFFF"), Err: c("#FFFFFF"), HlBg: c("#FFFFFF"), HlFg: c("#000000"), Code: c("#FFFFFF"), Mono: true},
	{Name: "paper", Bg: c("#FFFFFF"), Fg: c("#000000"), Dim: c("#6B6B6B"), Line: c("#B3B3B3"), Accent: c("#000000"), AccentBg: c("#DDDDDD"), Sel: c("#EEEEEE"), StatusBg: c("#000000"), StatusFg: c("#FFFFFF"),
		You: c("#000000"), Claude: c("#404040"), Tool: c("#8F8F8F"), Edit: c("#000000"), Err: c("#000000"), HlBg: c("#000000"), HlFg: c("#FFFFFF"), Code: c("#000000"), Mono: true},
}

func themeIndex(name string) int {
	for i, t := range Themes {
		if t.Name == name {
			return i
		}
	}
	return 0
}
