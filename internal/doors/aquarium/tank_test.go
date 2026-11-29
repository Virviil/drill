package aquarium

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Virviil/drill/internal/core"
	"github.com/Virviil/drill/internal/hub"
)

func TestFishStayInTank(t *testing.T) {
	tk := NewTank(1)
	for range 9 {
		if _, err := tk.AddFish("x"); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 5000 {
		if i%200 == 0 {
			_ = tk.Feed(i % TankW)
		}
		tk.Step()
		for _, f := range tk.Fish {
			if f.X < 0 || f.X+f.len() > TankW || f.Y < 1 || f.Y > TankH-2 {
				t.Fatalf("step %d: fish out of the tank: %+v", i, f)
			}
		}
	}
}

func TestFishEatFood(t *testing.T) {
	tk := NewTank(2)
	if err := tk.Feed(TankW / 2); err != nil {
		t.Fatal(err)
	}
	for range 3000 {
		tk.Step()
		if len(tk.Food) == 0 {
			break
		}
	}
	if tk.Eaten == 0 {
		t.Fatalf("nobody ate in 5 minutes; food left %d", len(tk.Food))
	}
}

func TestFoodDissolves(t *testing.T) {
	tk := NewTank(3)
	tk.Fish = nil
	_ = tk.Feed(10)
	for range 1000 {
		tk.Step()
	}
	if len(tk.Food) != 0 {
		t.Fatalf("food should dissolve on the bottom, %d left", len(tk.Food))
	}
}

func TestBubblesPop(t *testing.T) {
	tk := NewTank(4)
	tk.Fish, tk.Weeds = nil, nil
	tk.Burst()
	if len(tk.Bubbles) == 0 {
		t.Fatal("burst made no bubbles")
	}
	for range 200 {
		tk.Step()
	}
	if len(tk.Bubbles) != 0 {
		t.Fatalf("bubbles should reach the surface, %d left", len(tk.Bubbles))
	}
}

func TestLimits(t *testing.T) {
	tk := NewTank(5)
	for len(tk.Fish) < MaxFish {
		if _, err := tk.AddFish("x"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tk.AddFish("x"); !errors.Is(err, ErrTankFull) {
		t.Fatalf("want ErrTankFull, got %v", err)
	}
	var err error
	for range MaxFood {
		if err = tk.Feed(5); err != nil {
			break
		}
	}
	if !errors.Is(err, ErrTooMuch) {
		t.Fatalf("want ErrTooMuch, got %v", err)
	}
}

func TestRender(t *testing.T) {
	tk := NewTank(6)
	s := tk.String()
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if len(lines) != TankH {
		t.Fatalf("rows: %d", len(lines))
	}
	for i, l := range lines {
		if n := len([]rune(l)); n != TankW {
			t.Fatalf("row %d has %d cells", i, n)
		}
	}
	if strings.Trim(lines[0], "~-") != "" {
		t.Errorf("no surface: %q", lines[0])
	}
	if !strings.ContainsAny(s, "()") {
		t.Error("no weeds")
	}
	if !strings.Contains(s, ">") && !strings.Contains(s, "<") {
		t.Error("no fish")
	}
	if g := tk.Render(7); g[0][7].R != 'v' {
		t.Errorf("feeder not drawn: %q", g[0][7].R)
	}
}

func TestSharedClock(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	s := NewShared(7, t0)
	s.Frame(t0.Add(1050*time.Millisecond), -1)
	if got := s.tank.Steps; got != 10 {
		t.Fatalf("1.05 s = 10 steps, got %d", got)
	}
	// a second viewer at the same moment does not speed the fish up
	s.Frame(t0.Add(1050*time.Millisecond), -1)
	if got := s.tank.Steps; got != 10 {
		t.Fatalf("same moment twice: %d steps", got)
	}
	// after a long pause the tank catches up only a little
	s.Frame(t0.Add(time.Hour), -1)
	if got := s.tank.Steps; got != 10+maxCatchUp {
		t.Fatalf("after an hour: %d steps", got)
	}
}

func TestModelKeys(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	d := &Door{tank: NewShared(8, t0), now: func() time.Time { return t0 }}
	sess := &hub.Session{User: &core.User{Nick: "neo"}, Renderer: lipgloss.NewRenderer(nil), Width: 80, Height: 24}
	m := d.Open(t.Context(), sess)
	m.Init()

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("af")})
	f := d.tank.Frame(t0, -1)
	if f.Fish != 4 || f.Food != 3 {
		t.Fatalf("fish %d food %d", f.Fish, f.Food)
	}
	if len(f.Events) != 2 || !strings.HasPrefix(f.Events[0].Text, "neo запустил") {
		t.Fatalf("events: %+v", f.Events)
	}

	view := m.View()
	if n := strings.Count(view, "\n") + 1; n != 24 {
		t.Errorf("view is %d lines, want 24", n)
	}
	if !strings.Contains(view, "аквариум") {
		t.Error("no title")
	}

	// ticks from an earlier visit are ignored
	if _, cmd := m.Update(tickMsg{gen: -1}); cmd != nil {
		t.Error("stale tick restarted the timer")
	}

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Fatal("q returned no command")
	}
	if _, ok := cmd().(hub.BackMsg); !ok {
		t.Fatal("q should go back to the hub")
	}
}
