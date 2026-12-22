package ui

import "github.com/egoist/mygo/ui"

// All colours and sizes of the application are in this file.

// colors are those that MyGo's theme does not have.
type colors struct {
	// Listening, Problem and Idle are the three states, always shown with a shape or text too.
	Listening, Problem, Idle ui.Color
	// Card is behind a group of controls.
	Card ui.Color
	// Notice is behind a message.
	Notice ui.Color

	// The overlay stands on any video, so it has its own background and strong contrast.
	Panel, PanelText, PanelDim, PanelProblem ui.Color
}

var (
	lightColors = colors{
		Listening: ui.Hex("#0f9d6b"), Problem: ui.Hex("#b45309"), Idle: ui.Hex("#8a8f98"),
		Card: ui.Hex("#ffffff"), Notice: ui.Hex("#fdf1dc"),
		Panel: ui.Hex("#fbfbfa"), PanelText: ui.Hex("#0b0d10"), PanelDim: ui.Hex("#4a5058"), PanelProblem: ui.Hex("#92400e"),
	}
	darkColors = colors{
		Listening: ui.Hex("#34d399"), Problem: ui.Hex("#fbbf24"), Idle: ui.Hex("#8a8f98"),
		Card: ui.Hex("#202226"), Notice: ui.Hex("#3a2c10"),
		Panel: ui.Hex("#0d0f12"), PanelText: ui.Hex("#ffffff"), PanelDim: ui.Hex("#b4bac4"), PanelProblem: ui.Hex("#fcd34d"),
	}
)

func colorsOf(c *ui.Context) colors {
	if c.Theme().Dark {
		return darkColors
	}
	return lightColors
}

// accented is the theme of the system with the colour of the application.
func accented(c *ui.Context) *ui.Theme {
	if c.Theme().Dark {
		return c.Theme().WithAccent(ui.Hex("#0d9488"))
	}
	return c.Theme().WithAccent(ui.Hex("#0f766e"))
}

// applyTheme sets the look of the main window. It follows the appearance of the system.
func applyTheme(c *ui.Context) {
	background := "#f4f4f2"
	if c.Theme().Dark {
		background = "#17181b"
	}
	t := *accented(c)
	t.Background = ui.Hex(background)
	if t.Dark {
		t.Surface, t.SurfaceHover, t.SurfacePressed = ui.Hex("#2b2e33"), ui.Hex("#363a40"), ui.Hex("#41464d")
		t.Border = ui.Hex("#3d4148")
	} else {
		t.TextMuted = ui.Hex("#5b6068")
		// The chosen part of a segmented control is white, on this.
		t.Surface, t.SurfaceHover, t.SurfacePressed = ui.Hex("#ebecee"), ui.Hex("#e0e2e5"), ui.Hex("#d5d8dc")
		t.Border = ui.Hex("#d3d6da")
	}
	t.InactiveAccent = t.Accent
	t.Radius = 8
	t.FontSize = 14
	c.SetTheme(&t)
	c.Root().Background(t.Background)
}

// Text sizes of the main window.
const (
	sizeTitle = 22
	sizeHead  = 15
	sizeSmall = 12.5
)

// metrics are the sizes of the overlay for a text size.
type metrics struct {
	Big, BigLine     float32
	Small, SmallLine float32
	PadX, PadY, Gap  float32
	Radius           float32
}

func metricsOf(textSize int) metrics {
	big := float32(textSize)
	small := max(12, big*0.6)
	return metrics{
		Big: big, BigLine: round(big * 1.3), Small: small, SmallLine: round(small * 1.4),
		PadX: 18, PadY: 10, Gap: 6, Radius: 12,
	}
}

func round(v float32) float32 { return float32(int(v + 0.5)) }
