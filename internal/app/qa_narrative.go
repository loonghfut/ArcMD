package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// qaNarrativeRow renders pre-tool text archived on StepDone in a quiet
// secondary style so intermediate explanations stay visible in timeline order.
func (a *App) qaNarrativeRow(c *ui.Context, turn *qaTurn, index int) {
	if turn == nil || index < 0 || index >= len(turn.narratives) {
		return
	}
	text := strings.TrimSpace(turn.narratives[index].text)
	if text == "" {
		return
	}
	t := c.Theme()
	ui.Row(c.Key("narrative")).Gap(8).Padding(1, 2, 1, 2).AlignItems(ui.Stretch).Children(func() {
		ui.Box(c.Key("rail")).Width(2).Radius(1).Margin(3, 0, 3, 0).Background(t.Border.Alpha(0.65)).Shrink(0)
		ui.Text(c.Key("text"), text).FontSize(13).LineHeight(1.6).TextColor(t.TextMuted).Selectable().Shrink(1).MinWidth(0)
	})
}
