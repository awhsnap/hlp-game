package game

import (
	"encoding/json"
	"strings"
	"testing"
)

func newAIGame(t *testing.T, seed int64, n int) *Game {
	t.Helper()
	g := New(seed)
	for i := 0; i < n; i++ {
		r := AIRoster[i]
		if _, err := g.AddPlayer(r.Name, true, r.Personality); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.Start(); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestStartNeedsTwo(t *testing.T) {
	g := New(1)
	g.AddPlayer("SOLO", false, "")
	if err := g.Start(); err == nil {
		t.Fatal("expected error starting with one player")
	}
}

func TestMatchEnds(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		g := newAIGame(t, seed, 4)
		for i := 0; i < 20000 && g.Status == StatusRunning; i++ {
			g.Tick(0.1)
		}
		if g.Status != StatusOver {
			t.Fatalf("seed %d: match did not end", seed)
		}
		if g.Winner < 0 {
			t.Fatalf("seed %d: no winner", seed)
		}
	}
}

func TestDispatchStakesTime(t *testing.T) {
	g := New(7)
	g.AddPlayer("YOU", false, "")
	g.AddPlayer("RIVAL", true, "bursar")
	g.Start()
	var task *Task
	for _, tk := range g.Tasks {
		if tk.Kind != "sabotage" || g.Nodes[tk.Node].Owner != 0 {
			task = tk
			break
		}
	}
	before := g.Players[0].Clock
	if err := g.Dispatch(0, task.ID); err != nil {
		t.Fatal(err)
	}
	if got := before - g.Players[0].Clock; got != task.Cost {
		t.Fatalf("stake %v, want %v", got, task.Cost)
	}
	if err := g.Dispatch(0, task.ID); err == nil {
		t.Fatal("expected double dispatch to fail")
	}
}

func TestLoanAndInterest(t *testing.T) {
	g := newAIGame(t, 3, 2)
	p := g.Players[0]
	p.IsAI = false
	if err := g.TakeLoan(0); err != nil {
		t.Fatal(err)
	}
	if p.Debt != LoanAmount {
		t.Fatalf("debt %v", p.Debt)
	}
	for g.Phase == 0 {
		g.Tick(0.1)
	}
	if p.Debt <= LoanAmount {
		t.Fatalf("interest not applied: %v", p.Debt)
	}
}

func TestViewSerializes(t *testing.T) {
	g := newAIGame(t, 5, 3)
	for i := 0; i < 600; i++ {
		g.Tick(0.1)
	}
	g.Players[0].Lucidity = 10
	b, err := json.Marshal(g.View(0))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 100 {
		t.Fatal("view too small")
	}
	lobby, _ := json.Marshal(New(1).View(0))
	for _, f := range []string{`"agents":[]`, `"tasks":[]`, `"players":[]`} {
		if !strings.Contains(string(lobby), f) {
			t.Fatalf("empty view should encode %s, got %s", f, lobby)
		}
	}
}

// TestBalance prints how AI-only matches play out; run with -v to inspect.
func TestBalance(t *testing.T) {
	survivors, ends := 0, 0.0
	for seed := int64(100); seed < 140; seed++ {
		g := newAIGame(t, seed, 4)
		for g.Status == StatusRunning {
			g.Tick(0.1)
		}
		ends += g.Now
		for _, p := range g.Players {
			if p.Alive {
				survivors++
			}
		}
	}
	t.Logf("avg match length %.0fs, avg survivors %.2f of 4", ends/40, float64(survivors)/40)
}
