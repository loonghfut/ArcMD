package app

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
)

// modalTransition is how every dialog's panel comes in, as the settings'.
var modalTransition = ui.ElementTransition{
	Duration: 120 * time.Millisecond,
	Colors:   true,
	Enter:    &ui.Motion{Opacity: 0.92, Scale: 0.97, Y: 6},
}

// styleModalBackdrop dims the window behind every dialog (modalScrim)
// without a full-window realtime backdrop blur, so hover and typing inside
// dialogs do not trigger full-window backdrop re-blurring every frame.
func styleModalBackdrop(backdrop ui.Element, t *ui.Theme, l spaceLook) {
	backdrop.Background(modalScrim(l.Dark || t.Dark))
}

func (a *App) useGlassBlur() bool {
	return !isMobileOS(runtime.GOOS) && !a.mobileUI
}

func safeWindowBox(c *ui.Context) (top, right, bottom, left, availW, availH float32) {
	w, h := c.Size()
	top, right, bottom, left = c.SafeArea()
	availW = max(0, w-left-right)
	availH = max(0, h-top-bottom)
	return top, right, bottom, left, availW, availH
}

func modalBodyWidth(c *ui.Context, desired float32) float32 {
	_, _, _, _, availW, _ := safeWindowBox(c)
	pad := float32(40)
	if availW < 420 {
		pad = 28
	}
	return min(desired, max(220, availW-24-pad))
}

func modalBodyHeight(c *ui.Context, desired float32) float32 {
	_, _, _, _, availW, availH := safeWindowBox(c)
	pad := float32(40)
	if availW < 420 {
		pad = 28
	}
	return min(desired, max(200, availH-24-pad))
}

// button is every dialog's and toolbar's text button, as the settings
// draw theirs: sbtnSecondary is a raised face, sbtnPrimary the space's
// accent, sbtnGhost a quiet one and sbtnDanger a red one. It follows the
// lightness of the surface it is on.
func (a *App) button(c *ui.Context, key, label string, variant int, disabled bool) ui.Element {
	t := c.Theme()
	l := a.look
	l.Dark = t.Dark
	return settingsBtn(c, settingsColors(t, l), key, label, variant, disabled)
}
