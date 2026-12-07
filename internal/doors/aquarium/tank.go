package aquarium

import (
	"errors"
	"math"
	"math/rand/v2"
	"strings"
)

// Tank size in cells. It is the same for every viewer, so the tank is
// fixed and small enough for an 80×24 terminal.
const (
	TankW = 60
	TankH = 15

	MaxFish = 12
	MaxFood = 24
)

// Errors returned to the player as a one-line note.
var (
	ErrTankFull = errors.New("в аквариуме уже тесно: 12 рыб")
	ErrTooMuch  = errors.New("корма и так полно, подожди, пока доедят")
)

// Class is the colour of a cell; each viewer maps it to a style.
type Class uint8

const (
	ClsWater Class = iota
	ClsSurface
	ClsSand
	ClsWeed
	ClsBubble
	ClsFood
	ClsFish0 // ClsFish0+n for fish colour n
)

const fishColors = 4

// Cell is one character of the rendered tank.
type Cell struct {
	R rune
	C Class
}

// species are the fish sprites, facing right and left.
var species = []struct{ right, left string }{
	{"><>", "<><"},
	{"><(((o>", "<o)))><"},
	{">))o>", "<o((<"},
	{"><{{o>", "<o}}><"},
	{"><=o>", "<o=><"},
}

// Fish swims along a row and turns at the glass.
type Fish struct {
	X, Y  float64 // left edge of the sprite, row
	Dir   int     // +1 right, -1 left
	Speed float64 // cells per step
	Kind  int
	Color int
	Owner string
	Fed   int
}

func (f *Fish) sprite() string {
	if f.Dir > 0 {
		return species[f.Kind].right
	}
	return species[f.Kind].left
}

func (f *Fish) len() float64 { return float64(len(f.sprite())) }

// mouth is the column of the fish's head.
func (f *Fish) mouth() float64 {
	if f.Dir > 0 {
		return f.X + f.len() - 1
	}
	return f.X
}

// Bubble rises and grows: . → o → O.
type Bubble struct {
	X, Y float64
	Age  int
}

// Food sinks, lies on the bottom for a while and then dissolves.
type Food struct {
	X, Y float64
	Rest int
}

// Weed sways at the bottom: a column of alternating ( and ).
type Weed struct {
	X, H int
}

// Tank is the whole simulation. It is not safe for concurrent use; see Shared.
type Tank struct {
	Fish    []Fish
	Bubbles []Bubble
	Food    []Food
	Weeds   []Weed
	Steps   int
	Eaten   int // food pellets eaten since start
	rng     *rand.Rand
}

// NewTank stocks a tank with a few fish and weeds.
func NewTank(seed uint64) *Tank {
	t := &Tank{rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
	for _, x := range []int{6, 19, 33, 47, 55} {
		t.Weeds = append(t.Weeds, Weed{X: x + t.rng.IntN(3), H: 2 + t.rng.IntN(4)})
	}
	for range 3 {
		t.addFish("")
	}
	return t
}

// AddFish releases a new fish signed by owner.
func (t *Tank) AddFish(owner string) (*Fish, error) {
	if len(t.Fish) >= MaxFish {
		return nil, ErrTankFull
	}
	return t.addFish(owner), nil
}

func (t *Tank) addFish(owner string) *Fish {
	f := Fish{
		Kind:  t.rng.IntN(len(species)),
		Color: t.rng.IntN(fishColors),
		Dir:   1 - 2*t.rng.IntN(2),
		Speed: 0.15 + t.rng.Float64()*0.2,
		Y:     float64(2 + t.rng.IntN(TankH-5)),
		Owner: owner,
	}
	f.X = t.rng.Float64() * (TankW - f.len())
	t.Fish = append(t.Fish, f)
	return &t.Fish[len(t.Fish)-1]
}

// Feed drops a pinch of food at column x.
func (t *Tank) Feed(x int) error {
	if len(t.Food) >= MaxFood {
		return ErrTooMuch
	}
	for range 3 {
		fx := float64(x) + t.rng.Float64()*4 - 2
		t.Food = append(t.Food, Food{X: clamp(fx, 0, TankW-1), Y: 1 + t.rng.Float64()})
	}
	return nil
}

// Burst lets a stream of bubbles out of the bottom.
func (t *Tank) Burst() {
	x := float64(2 + t.rng.IntN(TankW-4))
	for i := range 6 {
		t.Bubbles = append(t.Bubbles, Bubble{X: x + t.rng.Float64() - 0.5, Y: float64(TankH-2) + float64(i)*0.8})
	}
}

// Step advances the tank by one tick.
func (t *Tank) Step() {
	t.Steps++
	for i := range t.Fish {
		t.swim(&t.Fish[i])
	}

	// food sinks, rests, dissolves
	food := t.Food[:0]
	for _, f := range t.Food {
		if f.Y < TankH-2 {
			f.Y = math.Min(f.Y+0.12, TankH-2)
			f.X = clamp(f.X+(t.rng.Float64()-0.5)*0.2, 0, TankW-1)
		} else {
			f.Rest++
		}
		if f.Rest < 400 {
			food = append(food, f)
		}
	}
	t.Food = food

	// bubbles rise and pop at the surface
	bubbles := t.Bubbles[:0]
	for _, b := range t.Bubbles {
		b.Y -= 0.22
		b.Age++
		if t.rng.IntN(4) == 0 {
			b.X = clamp(b.X+t.rng.Float64()-0.5, 0, TankW-1)
		}
		if b.Y >= 1 {
			bubbles = append(bubbles, b)
		}
	}
	t.Bubbles = bubbles

	// now and then a bubble comes up from the weeds
	if len(t.Weeds) > 0 && t.rng.IntN(25) == 0 {
		w := t.Weeds[t.rng.IntN(len(t.Weeds))]
		t.Bubbles = append(t.Bubbles, Bubble{X: float64(w.X), Y: float64(TankH - 2 - w.H)})
	}
}

func (t *Tank) swim(f *Fish) {
	speed := f.Speed
	if food := t.nearestFood(f); food >= 0 {
		p := &t.Food[food]
		speed *= 1.6
		if dx := p.X - f.mouth(); math.Abs(dx) > 0.5 {
			f.Dir = sign(dx)
		}
		f.Y += clamp(p.Y-f.Y, -0.15, 0.15)
		if math.Abs(p.X-f.mouth()) < 1.2 && math.Abs(p.Y-f.Y) < 0.8 {
			t.Food = append(t.Food[:food], t.Food[food+1:]...)
			f.Fed++
			t.Eaten++
			t.Bubbles = append(t.Bubbles, Bubble{X: f.mouth(), Y: f.Y - 1})
		}
	} else {
		if t.rng.IntN(150) == 0 {
			f.Dir = -f.Dir
		}
		if t.rng.IntN(60) == 0 {
			f.Y += float64(t.rng.IntN(3) - 1)
		}
		// a fish breathes too
		if t.rng.IntN(120) == 0 {
			t.Bubbles = append(t.Bubbles, Bubble{X: f.mouth(), Y: f.Y - 1})
		}
	}
	f.Y = clamp(f.Y, 1, TankH-2)
	f.X += float64(f.Dir) * speed
	if f.X <= 0 {
		f.X, f.Dir = 0, 1
	}
	if right := TankW - f.len(); f.X >= right {
		f.X, f.Dir = right, -1
	}
}

// nearestFood is the index of the pellet a fish goes for, or -1. A fish
// notices food within 25 columns and 6 rows.
func (t *Tank) nearestFood(f *Fish) int {
	best, bestD := -1, math.Inf(1)
	for i, p := range t.Food {
		dx, dy := p.X-f.mouth(), p.Y-f.Y
		if math.Abs(dx) > 25 || math.Abs(dy) > 6 {
			continue
		}
		if d := dx*dx + 4*dy*dy; d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

// Render draws the tank into a TankH×TankW grid. feeder is the column of
// the viewer's feeder on the surface, or -1.
func (t *Tank) Render(feeder int) [][]Cell {
	g := make([][]Cell, TankH)
	for y := range g {
		g[y] = make([]Cell, TankW)
		for x := range g[y] {
			g[y][x] = Cell{' ', ClsWater}
		}
	}
	put := func(x, y int, r rune, c Class) {
		if y >= 0 && y < TankH && x >= 0 && x < TankW {
			g[y][x] = Cell{r, c}
		}
	}

	// surface ripples slowly to the right
	shift := t.Steps / 6
	for x := range TankW {
		r := '~'
		if (x+shift)%7 == 0 {
			r = '-'
		}
		put(x, 0, r, ClsSurface)
	}
	if feeder >= 0 {
		put(feeder, 0, 'v', ClsFood)
	}

	// sand
	for x := range TankW {
		r := '.'
		if (x*7)%5 == 0 {
			r = ','
		}
		put(x, TankH-1, r, ClsSand)
	}

	// weeds sway: each one flips every ~0.8 s, out of step with the others
	for i, w := range t.Weeds {
		phase := (t.Steps/8 + i) % 2
		for h := range w.H {
			r := '('
			if (h+phase)%2 == 1 {
				r = ')'
			}
			put(w.X, TankH-2-h, r, ClsWeed)
		}
	}

	for _, p := range t.Food {
		r := '*'
		if p.Rest > 300 {
			r = '.'
		}
		put(round(p.X), round(p.Y), r, ClsFood)
	}

	for _, b := range t.Bubbles {
		r := '.'
		switch {
		case b.Age > 30:
			r = 'O'
		case b.Age > 10:
			r = 'o'
		}
		put(round(b.X), round(b.Y), r, ClsBubble)
	}

	for i := range t.Fish {
		f := &t.Fish[i]
		x0, y := round(f.X), round(f.Y)
		for j, r := range f.sprite() {
			put(x0+j, y, r, ClsFish0+Class(f.Color))
		}
	}
	return g
}

// String renders the tank as plain text (tests, debugging).
func (t *Tank) String() string {
	var b strings.Builder
	for _, row := range t.Render(-1) {
		for _, c := range row {
			b.WriteRune(c.R)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(v, hi)) }

func round(v float64) int { return int(math.Round(v)) }

func sign(v float64) int {
	if v < 0 {
		return -1
	}
	return 1
}
