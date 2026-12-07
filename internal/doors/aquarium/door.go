// Package aquarium is a door with a shared ASCII fish tank: everyone who
// comes in sees the same fish, can feed them and release new ones.
package aquarium

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Virviil/drill/internal/core"
	"github.com/Virviil/drill/internal/hub"
	"github.com/Virviil/drill/internal/tui"
)

// Tick is one simulation step and one frame.
const Tick = 100 * time.Millisecond

// maxCatchUp limits how many steps the tank simulates after a pause, so a
// tank nobody watched for an hour does not spin for a minute.
const maxCatchUp = 50

// Event is a line in the tank's log.
type Event struct {
	At   time.Time
	Text string
}

// Shared is the one tank of the server. The simulation advances by wall
// clock whenever a viewer asks for a frame, so ten viewers do not make the
// fish swim ten times faster and an empty room costs nothing.
type Shared struct {
	mu     sync.Mutex
	tank   *Tank
	last   time.Time
	events []Event
}

// NewShared builds a tank whose clock starts at now.
func NewShared(seed uint64, now time.Time) *Shared {
	return &Shared{tank: NewTank(seed), last: now}
}

func (s *Shared) advance(now time.Time) {
	n := int(now.Sub(s.last) / Tick)
	if n <= 0 {
		return
	}
	if n > maxCatchUp {
		n, s.last = maxCatchUp, now
	} else {
		s.last = s.last.Add(time.Duration(n) * Tick)
	}
	for range n {
		s.tank.Step()
	}
}

func (s *Shared) log(now time.Time, text string) {
	s.events = append(s.events, Event{At: now, Text: text})
	if len(s.events) > 3 {
		s.events = s.events[len(s.events)-3:]
	}
}

// Frame is what a viewer draws.
type Frame struct {
	Grid   [][]Cell
	Fish   int
	Food   int
	Eaten  int
	Events []Event
}

// Frame advances the tank to now and renders it.
func (s *Shared) Frame(now time.Time, feeder int) Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance(now)
	return Frame{
		Grid:   s.tank.Render(feeder),
		Fish:   len(s.tank.Fish),
		Food:   len(s.tank.Food),
		Eaten:  s.tank.Eaten,
		Events: append([]Event(nil), s.events...),
	}
}

// Feed drops food at column x on behalf of nick.
func (s *Shared) Feed(now time.Time, nick string, x int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance(now)
	if err := s.tank.Feed(x); err != nil {
		return err
	}
	s.log(now, nick+" покормил рыб")
	return nil
}

// AddFish releases a fish signed by nick.
func (s *Shared) AddFish(now time.Time, nick string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance(now)
	f, err := s.tank.AddFish(nick)
	if err != nil {
		return err
	}
	s.log(now, nick+" запустил рыбку "+species[f.Kind].right)
	return nil
}

// Burst lets bubbles out.
func (s *Shared) Burst(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance(now)
	s.tank.Burst()
}

// Door is the aquarium as a hub door.
type Door struct {
	tank *Shared
	now  func() time.Time
}

// NewDoor builds the door with a fresh tank.
func NewDoor() *Door {
	now := time.Now()
	return &Door{tank: NewShared(uint64(now.UnixNano()), now), now: time.Now}
}

func (d *Door) ID() string        { return "aquarium" }
func (d *Door) Title() string     { return "Аквариум" }
func (d *Door) Hint() string      { return "перерыв: покорми рыб, запусти свою" }
func (d *Door) Migrations() fs.FS { return nil }

// Summary is the line on the hub's home screen.
func (d *Door) Summary(context.Context, *core.User) string {
	f := d.tank.Frame(d.now(), -1)
	return fmt.Sprintf("рыб %d · съедено корма %d", f.Fish, f.Eaten)
}

// generation tells ticks of the current visit from those of an earlier one,
// so leaving and coming back quickly does not double the frame rate.
var generation atomic.Int64

// Open starts the door for one session.
func (d *Door) Open(_ context.Context, s *hub.Session) tea.Model {
	return &model{
		d: d, sess: s, st: tui.NewStyles(s.Renderer), cls: classStyles(s.Renderer),
		w: s.Width, h: s.Height, gen: generation.Add(1), feeder: TankW / 2,
	}
}

type tickMsg struct{ gen int64 }

type model struct {
	d    *Door
	sess *hub.Session
	st   tui.Styles
	cls  map[Class]lipgloss.Style

	w, h   int
	gen    int64
	feeder int
	note   string
	frame  Frame
}

func (m *model) tick() tea.Cmd {
	gen := m.gen
	return tea.Tick(Tick, func(time.Time) tea.Msg { return tickMsg{gen} })
}

func (m *model) Init() tea.Cmd {
	m.frame = m.d.tank.Frame(m.d.now(), m.feeder)
	return m.tick()
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		m.frame = m.d.tank.Frame(m.d.now(), m.feeder)
		return m, m.tick()
	case tea.KeyMsg:
		if keys, ok := tui.SplitRunes(msg); ok {
			var cmds []tea.Cmd
			for _, k := range keys {
				_, cmd := m.Update(k)
				cmds = append(cmds, cmd)
			}
			return m, tea.Batch(cmds...)
		}
		return m, m.key(msg)
	}
	return m, nil
}

func (m *model) key(k tea.KeyMsg) tea.Cmd {
	now, nick := m.d.now(), m.sess.User.Nick
	m.note = ""
	switch k.String() {
	case "ctrl+c":
		return tea.Quit
	case "q", "esc":
		return hub.Back
	case "h", "left":
		m.feeder = max(0, m.feeder-2)
	case "l", "right":
		m.feeder = min(TankW-1, m.feeder+2)
	case "f", " ", "space":
		if err := m.d.tank.Feed(now, nick, m.feeder); err != nil {
			m.note = err.Error()
		}
	case "a":
		if err := m.d.tank.AddFish(now, nick); err != nil {
			m.note = err.Error()
		}
	case "b":
		m.d.tank.Burst(now)
	default:
		return nil
	}
	m.frame = m.d.tank.Frame(now, m.feeder)
	return nil
}

func (m *model) View() string {
	var b strings.Builder
	for y, row := range m.frame.Grid {
		if y > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(m.renderRow(row))
	}
	tank := m.st.Box.Render(b.String())

	f := m.frame
	status := m.st.Dim.Render(fmt.Sprintf("рыб %d/%d · корм в воде %d · съедено %d", f.Fish, MaxFish, f.Food, f.Eaten))
	lines := []string{tank, status}
	loc := m.sess.User.Location()
	for _, e := range f.Events {
		lines = append(lines, m.st.Dim.Render(e.At.In(loc).Format("15:04")+" ")+e.Text)
	}
	body := strings.Join(lines, "\n")
	if m.w > 0 {
		body = tui.PadBlock(body, m.w, strings.Count(body, "\n")+1)
	}
	right := m.st.Dim.Render(m.sess.User.Nick)
	help := "h/l — кормушка · f — покормить · a — запустить рыбку · b — пузыри · q — в хаб"
	return tui.Frame(m.st, m.w, m.h, "аквариум", right, body, m.note, help)
}

// renderRow styles runs of cells of the same class in one go.
func (m *model) renderRow(row []Cell) string {
	var b, run strings.Builder
	cur := Class(255)
	flush := func() {
		if run.Len() > 0 {
			b.WriteString(m.cls[cur].Render(run.String()))
			run.Reset()
		}
	}
	for _, c := range row {
		if c.C != cur {
			flush()
			cur = c.C
		}
		run.WriteRune(c.R)
	}
	flush()
	return b.String()
}

// classStyles is the tank palette: blues and cyans, like a glowing sign
// behind glass, with warm food so it stands out.
func classStyles(r *lipgloss.Renderer) map[Class]lipgloss.Style {
	ad := func(light, dark string) lipgloss.Style {
		return r.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: light, Dark: dark})
	}
	return map[Class]lipgloss.Style{
		ClsWater:     r.NewStyle(),
		ClsSurface:   ad("#7287fd", "#3e5c8a"),
		ClsSand:      ad("#bcc0cc", "#4b5263"),
		ClsWeed:      ad("#179299", "#2bbac5"),
		ClsBubble:    ad("#209fb5", "#8be9fd"),
		ClsFood:      ad("#fe640b", "#e5c07b").Bold(true),
		ClsFish0:     ad("#1e66f5", "#61afef").Bold(true),
		ClsFish0 + 1: ad("#04a5e5", "#56b6c2").Bold(true),
		ClsFish0 + 2: ad("#209fb5", "#00d7ff").Bold(true),
		ClsFish0 + 3: ad("#7287fd", "#5f87ff").Bold(true),
	}
}
