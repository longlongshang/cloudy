package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// Each row starts a little later than the sung one. Only its offset from
// the column is applied to the row, and it stays put while reading.
type lyricRowGlide struct {
	a, v  float64
	delay time.Duration
	shift *ui.Signal[float32]
}

func lyricSpringAt(a, b, decay, frequency, t float64) (lag, v float64) {
	e := math.Exp(-decay * t)
	if frequency == 0 {
		lag := a + b*t
		return lag * e, (b - decay*lag) * e
	}
	sin, cos := math.Sincos(frequency * t)
	lag = a*cos + b*sin
	return lag * e, (frequency*(b*cos-a*sin) - decay*lag) * e
}

func (g *lyricGlide) rowAt(now time.Time, i int) (lag, v float64) {
	if !g.on {
		return -float64(g.rows[i].shift.Peek()), 0
	}
	r := g.rows[i]
	t := max(0, now.Sub(g.start).Seconds())
	delay := r.delay.Seconds()
	// During the delay, carry the old velocity with drag instead of
	// stopping a row abruptly when the singer moves on quickly.
	drag := math.Exp(-10 * min(t, delay))
	a, v := r.a+r.v*(1-drag)/10, r.v*drag
	if t < delay {
		return a, v
	}
	b := v + g.decay*a
	if g.frequency > 0 {
		b /= g.frequency
	}
	return lyricSpringAt(a, b, g.decay, g.frequency, t-delay)
}

// Keep the old position and velocity on rapid changes. Shorten the delay
// on long seeks so neighbouring lines never catch up with one another.
func (g *lyricGlide) retargetRows(now time.Time, target float32, travel float64) {
	stagger := min(1, 4*float64(g.size)/max(1, travel))
	for i := range g.rows {
		lag, v := g.rowAt(now, i)
		delay := min(time.Duration(abs32(float32(i-g.line)))*35*time.Millisecond, 200*time.Millisecond)
		r := &g.rows[i]
		r.a, r.v = float64(g.set.Peek()-target)+lag, v
		r.delay = time.Duration(float64(delay) * stagger)
	}
}

func (g *lyricGlide) shifted() bool {
	for _, r := range g.rows {
		if r.shift.Peek() != 0 {
			return true
		}
	}
	return false
}

func (g *lyricGlide) clearRows() {
	for _, r := range g.rows {
		r.shift.Set(0)
	}
}

const lyricReadHold = 1500 * time.Millisecond

// take catches the position actually painted, including the column lag.
// The row shifts stay frozen until the same or a new line is followed again.
func (g *lyricGlide) take(y float32) {
	g.stop()
	g.frames.Stop()
	g.on = false
	y = max(0, min(y+g.lag.Peek(), ui.Untrack(g.scroll.MaxY)))
	g.lag.Set(0)
	g.goes(y)
	g.scroll.ScrollTo(0, y)
	g.reading.Set(true)
	if !g.dragging {
		g.stop = g.c.After(lyricReadHold, func() {
			g.reading.Set(false)
			g.again()
		})
	}
}

// The wheel can catch a moving column even when its destination is
// already at the end of the scroll range.
func (g *lyricGlide) wheel(ev ui.ScrollEvent) bool {
	if ev.DY == 0 {
		return false
	}
	g.take(g.set.Peek() + ev.DY)
	return true
}

// Pointer capture keeps a row drag separate from a click to seek. Use
// window coordinates because the row itself follows the pointer.
func (g *lyricGlide) panLine(line ui.Element, seek func()) {
	var pressed, dragged bool
	var y float32
	line.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			pressed, dragged, y = ev.Button == 0, false, ev.Window.Y
		case ui.PointerMove:
			if !pressed || !dragged && abs32(ev.Window.Y-y) < 3 {
				return
			}
			dragged, g.dragging = true, true
			g.take(g.set.Peek() + y - ev.Window.Y)
			y = ev.Window.Y
		case ui.PointerRelease, ui.PointerCancel:
			pressed = false
			if dragged {
				g.dragging = false
				g.take(g.set.Peek())
				// The release may still deliver a click in the same event.
				g.c.Post(func() { dragged = false })
			}
		}
	})
	line.OnClick(func() {
		if !dragged {
			seek()
		}
	})
}
