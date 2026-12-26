package app

import (
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/lyrics"
	"github.com/nya-owo/cloudy/internal/music"
)

func lyricFollowTester() (*app, *ui.Tester) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.NpCalm = false
	a.nowPlaying, a.motion = true, motionFull
	a.pl.Cue([]music.Track{fixtureTrack(1, music.Track{Name: "lyrics", Duration: 400000})})
	var lines []lyrics.Line
	for i := range 30 {
		lines = append(lines, lyrics.Line{At: time.Duration(i) * 10 * time.Second, Text: fmt.Sprintf("Line %02d", i), Translation: "翻译"})
	}
	a.pl.SetLyrics(lines)
	a.pl.Seek(50 * time.Second)
	tt := ui.NewTester(func() {
		a.liveHere()
		a.npK = ui.NewAnimated(1, npOpening)
		size := ui.Current().Size()
		a.lyricsPane(&npView{tr: now(a.pl.Current), h: func() float32 { return size.Get().Height }})
	}, 600, 600)
	tt.SetScale(0.3)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	return a, tt
}

// Wheel scrolling must resume following after 1.5 seconds even when the sung line has not changed.
func TestLyricManualScrollReturnsToSameLine(t *testing.T) {
	_, tt := lyricFollowTester()
	before := lyricY(t, tt)
	tt.Wheel(ui.Point{X: 300, Y: 300}, 0, 180, true, 0)
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if lyricY(t, tt) >= before-20 {
		t.Fatal("wheel did not take over the lyrics")
	}
	held := lyricY(t, tt)
	tt.Advance(800 * time.Millisecond)
	tt.Frame()
	if abs32(lyricY(t, tt)-held) > 1 {
		t.Fatal("lyrics followed before manual reading ended")
	}
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if abs32(lyricY(t, tt)-before) > 2 {
		t.Fatalf("same line did not return after reading: got %v, want %v", lyricY(t, tt), before)
	}
}

// Switching sources with the same song ID clears both the previous scroll hold and its lyric offset.
func TestLyricFollowSeekAndTrackReset(t *testing.T) {
	a, tt := lyricFollowTester()
	a.settings.LyricShift = savedMap[int]{neteaseRef(1): 250}
	a.redraw()
	tt.Frame()
	if err := tt.Click("Line 06"); err != nil {
		t.Fatal(err)
	}
	if got := a.pl.Position(); got != 60*time.Second-250*time.Millisecond {
		t.Fatalf("lyric click sought to %v", got)
	}
	tt.Wheel(ui.Point{X: 300, Y: 300}, 0, 120, true, 0)
	tt.Frame()
	next := music.Track{Source: "other", ID: "1", Name: "next", Duration: 100000}
	a.pl.Cue([]music.Track{next})
	a.pl.Hold(0) // Cue alone retains the last paused position.
	a.pl.SetLyrics(lyrics.Build("[00:00]Next track\n[00:10]Next line", "", ""))
	a.redraw()
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if line, ok := tt.Find("Next track"); !ok || abs32(line.Center().Y-600*0.38) > 3 {
		t.Fatalf("track changed with line %+v found=%t, position=%v, text=%v", line, ok, a.pl.Position(), tt.Texts())
	}
	if err := tt.Click("Next line"); err != nil {
		t.Fatal(err)
	}
	if got := a.pl.Position(); got != 10*time.Second {
		t.Fatalf("another source inherited the old lyric offset: got %v", got)
	}
}

// Dragging lyrics scrolls the list without seeking, and a held pointer keeps manual reading active.
func TestLyricDragTakesOver(t *testing.T) {
	a, tt := lyricFollowTester()
	r, ok := tt.Find("Line 05")
	if !ok {
		t.Fatal("active lyric is missing")
	}
	before := lyricY(t, tt)
	x, y := r.X+r.W/2, r.Y+r.H/2
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x, Y: y - 70})
	tt.Frame()
	if lyricY(t, tt) >= before-20 || a.pl.Position() != 50*time.Second {
		t.Fatal("drag did not scroll independently of seeking")
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if lyricY(t, tt) >= before-20 {
		t.Fatal("held drag stopped manual reading")
	}
	tt.Release(ui.Point{X: x, Y: y - 70})
	tt.Advance(1600 * time.Millisecond)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if abs32(lyricY(t, tt)-before) > 2 {
		t.Fatal("lyrics did not follow after releasing the drag")
	}
}

// A wheel interrupting an automatic glide must start at the visible row, not at its hidden target.
func TestLyricWheelCatchesMovingLine(t *testing.T) {
	a, tt := lyricFollowTester()
	a.pl.Seek(60 * time.Second)
	a.redraw()
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	before, _ := tt.Find("Line 06")
	tt.Wheel(ui.Point{X: 300, Y: 300}, 0, 48, true, 0)
	tt.Frame()
	after, _ := tt.Find("Line 06")
	if moved := before.Y - after.Y; abs32(moved-48) > 3 {
		t.Fatalf("interrupting the spring moved the row %v DIPs, want 48", moved)
	}
}

// Interrupting a stagger after rapid seeks must carry every row from where it shows, including delayed neighbors.
func TestLyricWheelCatchesStaggeredRows(t *testing.T) {
	a, tt := lyricFollowTester()
	a.pl.Seek(60 * time.Second)
	a.redraw()
	tt.Frame()
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	a.pl.Seek(70 * time.Second)
	a.redraw()
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	before := map[string]ui.Rect{}
	for _, label := range []string{"Line 05", "Line 06", "Line 07", "Line 08"} {
		before[label], _ = tt.Find(label)
	}
	tt.Wheel(ui.Point{X: 300, Y: 300}, 0, 48, true, 0)
	tt.Frame()
	for label, r := range before {
		after, _ := tt.Find(label)
		if moved := r.Y - after.Y; abs32(moved-48) > 3 {
			t.Errorf("interrupting stagger moved %s by %v DIPs, want 48", label, moved)
		}
	}
}

// Taking over a long seek used to freeze overlapping rows mid-stagger.
func TestLyricLongSeekKeepsRowsApart(t *testing.T) {
	a, tt := lyricFollowTester()
	for _, target := range []time.Duration{160 * time.Second, 50 * time.Second} {
		a.pl.Seek(target)
		a.redraw()
		tt.Frame()
		tt.Advance(240 * time.Millisecond)
		tt.Frame()
		tt.Wheel(ui.Point{X: 300, Y: 300}, 0, 24, true, 0)
		tt.Frame()
		var prev ui.Rect
		checked := 0
		for i := 0; i < 22; i++ {
			r, ok := tt.Find(fmt.Sprintf("Line %02d", i))
			if !ok || r.Y < 1 || r.Y+r.H >= 599 {
				continue
			}
			if prev.H > 0 && r.Y-prev.Y < prev.H*0.65 {
				t.Fatalf("seek to %v: row %d at %.1f overlaps previous row at %.1f (height %.1f)", target, i, r.Y, prev.Y, prev.H)
			}
			prev = r
			checked++
		}
		if checked < 2 {
			t.Fatalf("seek to %v: only %d complete rows visible", target, checked)
		}
		tt.Advance(2 * time.Second)
		tt.Frame()
		tt.Advance(2 * time.Second)
		tt.Frame()
	}
}

// A drag during a stagger catches all rows before painting and must not apply the old parent lag again.
func TestLyricDragCatchesMovingRows(t *testing.T) {
	a, tt := lyricFollowTester()
	a.pl.Seek(60 * time.Second)
	a.redraw()
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	r, _ := tt.Find("Line 06")
	x, y := r.X+r.W/2, r.Y+r.H/2
	tt.Press(ui.Point{X: x, Y: y}, 0)
	// Press advances the frame clock. Capture the last frame before the drag.
	before := map[string]ui.Rect{}
	for _, label := range []string{"Line 05", "Line 06", "Line 07"} {
		before[label], _ = tt.Find(label)
	}
	tt.MoveTo(ui.Point{X: x, Y: y - 48})
	tt.Frame()
	for label, r := range before {
		after, _ := tt.Find(label)
		if moved := r.Y - after.Y; abs32(moved-48) > 3 {
			t.Errorf("dragging the spring moved %s by %v DIPs, want 48", label, moved)
		}
	}
	tt.Release(ui.Point{X: x, Y: y - 48})
	if a.pl.Position() != 60*time.Second {
		t.Fatal("dragging a moving lyric also sought")
	}
}

// The portrait drum keeps dragging separate from seeking, resumes following, and still seeks after reflow.
func TestLyricPortraitDragResumesAndSeeks(t *testing.T) {
	a, tt := lyricFollowTester()
	a.settings.LyricPerspective = true
	a.more.npPortrait = true
	a.redraw()
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	a.pl.Seek(60 * time.Second)
	a.redraw()
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	r, ok := tt.Find("Line 06")
	if !ok {
		t.Fatal("active lyric is missing")
	}
	x, y := r.X+r.W/2, r.Y+r.H/2
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x, Y: y - 48})
	tt.Frame()
	after, ok := tt.Find("Line 06")
	if !ok || r.Y-after.Y < 20 {
		t.Fatal("drag did not move the lyrics")
	}
	tt.Release(ui.Point{X: x, Y: y - 48})
	if a.pl.Position() != 60*time.Second {
		t.Fatal("dragging the drum also sought")
	}
	tt.Advance(1600 * time.Millisecond)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	r, ok = tt.Find("Line 06")
	if !ok || abs32(r.Center().Y-(600-npPortraitFoot)*npDrumFocus) > 3 {
		t.Fatal("portrait lyrics did not return to the focus band")
	}
	tt.Resize(650, 750)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if err := tt.Click("Line 07"); err != nil {
		t.Fatal(err)
	}
	if a.pl.Position() != 70*time.Second {
		t.Fatal("portrait lyric click sought to the wrong time after reflow")
	}
}

// NM_FRAMES previews focus, stagger, bilingual wrapping, native word highlighting and manual reading using synthetic lyrics.
func TestLyricFollowFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip("set NM_FRAMES to a directory to save frames")
	}
	a := newTestApp()
	a.settings = defaultSettings()
	a.nowPlaying, a.motion = true, motionFull
	a.pl.Cue([]music.Track{fixtureTrack(1, music.Track{Name: "Synthetic lyrics", Duration: 200000})})
	texts := []string{"The city lights are fading", "在晚风中轻轻唱起", "Every word finds its way home", "让时间停在这一刻", "And every little moment carries us along the winding road", "把所有温柔留在今晚", "We keep on singing softly", "直到星光落入眼底"}
	var lines []lyrics.Line
	for i, text := range texts {
		at := time.Duration(i) * 8 * time.Second
		lines = append(lines, lyrics.Line{At: at, End: at + 6*time.Second, Text: text, Translation: "那些微小的瞬间，沿着蜿蜒的路陪伴我们。", Timed: true,
			Words: lyrics.SpreadWords(text, at, at+6*time.Second)})
	}
	a.pl.SetLyrics(lines)
	a.pl.Seek(35 * time.Second)
	tt := ui.NewTester(func() {
		a.liveHere()
		a.npK = ui.NewAnimated(1, npOpening)
		ui.Column().Style(s.Grow(1), s.Padding(24), s.Background(s.RGB(24, 34, 53))).Children(func() {
			a.lyricsPane(&npView{tr: now(a.pl.Current), h: just(float32(760))})
		})
	}, 620, 760)
	tt.SetDark(true)
	save := func(name string) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		tt.Frame()
		tt.Advance(2 * time.Second)
	}
	save("lyrics-focus-sweep")
	a.motion = motionLite
	a.redraw()
	tt.Frame()
	save("lyrics-focus-native-words")
	a.motion = motionFull
	a.redraw()
	tt.Frame()
	a.pl.Seek(41 * time.Second)
	a.redraw()
	tt.Frame()
	save("lyrics-newly-active")
	for _, ms := range []int{35, 120, 240, 600} {
		tt.Advance(time.Duration(ms) * time.Millisecond)
		tt.Frame()
		save(fmt.Sprintf("lyrics-wave-%03d", ms))
	}
	tt.Wheel(ui.Point{X: 300, Y: 400}, 0, -120, true, 0)
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	save("lyrics-manual")
	tt.Advance(2 * time.Second)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	save("lyrics-resumed")
}

func lyricY(t *testing.T, tt *ui.Tester) float32 {
	t.Helper()
	row, ok := tt.Find("Line 05")
	if !ok {
		t.Fatal("lyric not found")
	}
	return row.Center().Y
}

// The arc keeps the sung line in the upper focus band and tilted rows still seek after reflow.
func TestLyricPerspectiveSeeksAfterReflow(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.LyricPerspective = true
	// Left still it would calm, and a click would only wake it.
	a.settings.NpCalm = false
	a.nowPlaying = true
	a.pl.Cue([]music.Track{fixtureTrack(1, music.Track{Name: "x", Duration: 60000})})
	a.pl.SetLyrics(lyrics.Build("[00:00]第一句歌词\n[00:05]第二句歌词\n[00:10]最后一句歌词", "[00:10]翻译", ""))
	tt := ui.NewTester(a.view, 1100, 760)
	tt.SetScale(0.25) // Geometry and input stay in DIPs; render fewer pixels.
	settle := func() {
		tt.Frame()
		tt.Advance(2 * time.Second)
		tt.Frame()
	}
	checkFocus := func(text string) {
		t.Helper()
		settle()
		line, ok := tt.Find(text)
		pane, found := tt.Find("歌词列表")
		// The flat list extends above the visible pane for the glow.
		if a.settings.LyricTilt == 0 {
			room := lyricGlowRoom(30 * a.lyricScale() * npLyricGrow(a.more.npPaneW))
			pane.Y, pane.H = pane.Y+room, pane.H-room
		}
		if !ok || !found || abs32(line.Center().Y-(pane.Y+pane.H*0.38)) > 3 {
			t.Fatalf("%q did not settle in the lyric band: %+v, pane: %+v", text, line, pane)
		}
	}
	seek := func(text string, want time.Duration) {
		t.Helper()
		settle()
		if err := tt.Click(text); err != nil {
			t.Fatal(err)
		}
		if pos := a.pl.Position(); pos != want {
			t.Fatalf("clicking %q sought to %v, want %v", text, pos, want)
		}
	}
	checkFocus("第一句歌词")
	seek("最后一句歌词", 10*time.Second)
	tt.Resize(1300, 860)
	checkFocus("最后一句歌词")
	seek("第二句歌词", 5*time.Second)
	a.settings.LyricScale = 1.5
	a.settings.LyricTrans = false
	a.redraw()
	seek("最后一句歌词", 10*time.Second)
	a.settings.LyricTilt = 0
	a.redraw()
	checkFocus("最后一句歌词")
	a.settings.LyricTilt = 0.8
	a.redraw()
	checkFocus("最后一句歌词")
}

// Old settings keep the original arc, and setting either slider to zero
// must survive reopening the app.
func TestLyricPerspectiveSettingsKeepZero(t *testing.T) {
	s := defaultSettings()
	if err := json.Unmarshal([]byte(`{"lyricPerspective":true}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.LyricTilt != 0.5 {
		t.Fatalf("the old arc loaded at %v tilt, want 0.5", s.LyricTilt)
	}
	s.LyricTilt, s.LyricBounce = 0, 0
	s.path = filepath.Join(t.TempDir(), "settings.json")
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	loaded := loadSettingsFrom(s.path)
	if loaded.LyricTilt != 0 || loaded.LyricBounce != 0 {
		t.Fatalf("zero settings reloaded as tilt %v, bounce %v", loaded.LyricTilt, loaded.LyricBounce)
	}
}

// The spring can overshoot the sung line, while zero strength approaches
// the line from the same side throughout the animation.
func TestLyricGlideBounce(t *testing.T) {
	overshoot := func(strength float32) float64 {
		var peak float64
		var glide *lyricGlide
		tt := ui.NewTester(func() {
			glide = newLyricGlide()
			glide.to(100, strength, false)
			for i := 0; i <= 100; i++ {
				lag, _ := glide.value(glide.start.Add(time.Duration(i) * 10 * time.Millisecond))
				peak = max(peak, lag)
			}
		}, 100, 100)
		tt.Frame()
		if !glide.on {
			t.Fatal("the glide did not set off")
		}
		return peak
	}
	if peak := overshoot(0); peak != 0 {
		t.Errorf("the smooth scroll overshot by %v DIPs", peak)
	}
	mid, full := overshoot(0.5), overshoot(1)
	if mid <= 1 || full <= mid || full > 20 {
		t.Errorf("unexpected overshoot at 50%% and 100%%: %v, %v DIPs", mid, full)
	}
}

// The wheel over the middle values makes fine adjustments, kept once it
// rests, while clicking them still resets what was set either way.
func TestLyricToolsWheelValues(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.path = filepath.Join(t.TempDir(), "settings.json")
	a.npPointer = true
	const id = 1
	tt := ui.NewTester(func() {
		a.liveHere()
		a.lyricTools(just(neteaseRef(id)), just(ui.Rect{X: 20, Y: 60, W: 430, H: 32}), just(lyricToolsAll))
	}, 470, 160)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	wheel := func(label string, notches int) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q button", label)
		}
		before := loadSettingsFrom(a.settings.path)
		for range max(notches, -notches) {
			dy := float32(-100)
			if notches < 0 {
				dy = 100
			}
			tt.Wheel(r.Center(), 0, dy, true, 0)
		}
		tt.Frame()
		during := loadSettingsFrom(a.settings.path)
		if during.LyricScale != before.LyricScale || during.LyricShift[neteaseRef(id)] != before.LyricShift[neteaseRef(id)] {
			t.Fatal("the wheel saved settings before it rested")
		}
		a.lyricWheelAt = time.Now().Add(-lyricWheelRest)
		a.redraw()
		tt.Frame()
	}
	click("歌词字号增大")
	wheel("恢复歌词字号", -3)
	if got := a.lyricScale(); math.Abs(float64(got)-1.07) > 0.00001 {
		t.Errorf("the wheel set scale to %v, want 107%%", got)
	}
	click("恢复歌词字号")
	if got := a.lyricScale(); got != 1 {
		t.Errorf("click reset scale to %v, want 100%%", got)
	}
	click("歌词提前 0.1 秒")
	wheel("恢复歌词时间", 3)
	if got := a.lyricShift(neteaseRef(id)); got != 130*time.Millisecond {
		t.Errorf("the wheel shifted lyrics by %v, want 130 ms", got)
	}
	if got := loadSettingsFrom(a.settings.path).LyricShift[neteaseRef(id)]; got != 130 {
		t.Errorf("saved shift is %d ms, want 130 ms", got)
	}
	click("恢复歌词时间")
	if got := a.lyricShift(neteaseRef(id)); got != 0 {
		t.Errorf("click reset shift to %v, want 0", got)
	}
}
