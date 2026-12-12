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

func humanGame(t *testing.T) *Game {
	t.Helper()
	g := New(7)
	g.AddPlayer("YOU", false, "")
	g.AddPlayer("RIVAL", false, "")
	if err := g.Start(); err != nil {
		t.Fatal(err)
	}
	return g
}

func run(g *Game, seconds float64) {
	for i := 0; i < int(seconds*10) && g.Status == StatusRunning; i++ {
		g.Tick(0.1)
	}
}

func TestStartNeedsTwo(t *testing.T) {
	g := New(1)
	g.AddPlayer("SOLO", false, "")
	if err := g.Start(); err == nil {
		t.Fatal("expected error starting with one player")
	}
}

func TestSendCapturesNeutral(t *testing.T) {
	g := humanGame(t)
	hq := g.Nodes[g.Players[0].HQ]
	target := g.Nodes[1] // LISK, near HALDANE
	target.Time, target.Base = 5, 5
	if err := g.Send(0, hq.ID, target.ID, 0.5); err != nil {
		t.Fatal(err)
	}
	if hq.Time != HQStart-20 {
		t.Fatalf("hq kept %v", hq.Time)
	}
	run(g, 5)
	if target.Owner != 0 {
		t.Fatalf("expected capture, owner %d time %v", target.Owner, target.Time)
	}
	if target.Time <= 0 || target.Time > 25 {
		t.Fatalf("captured pool %v", target.Time)
	}
}

func TestBulwarkHolds(t *testing.T) {
	g := humanGame(t)
	target := g.Nodes[1]
	target.Owner, target.Time, target.Bulwark = 1, 20, 3
	g.Nodes[0].Time = 100
	g.Send(0, 0, 1, 0.3) // 30 minutes, 45% absorbed on arrival
	run(g, 5)
	if target.Owner != 1 {
		t.Fatal("bulwark should have held")
	}
}

func TestUpgradeAndRoute(t *testing.T) {
	g := humanGame(t)
	hq := g.Nodes[0]
	if err := g.Upgrade(0, 0, "mint"); err != nil {
		t.Fatal(err)
	}
	if hq.Mint != 1 || hq.Time != HQStart-UpgradeCost[0] {
		t.Fatalf("mint %d time %v", hq.Mint, hq.Time)
	}
	if err := g.Upgrade(0, 0, "mint"); err == nil {
		t.Fatal("second tier should be unaffordable")
	}
	if err := g.Upgrade(0, 15, "mint"); err == nil {
		t.Fatal("upgrading a rival city should fail")
	}
	g.Nodes[1].Owner = 0
	hq.Time = 50
	before := g.Rate(hq)
	if err := g.Link(0, 0, 1); err != nil {
		t.Fatal(err)
	}
	if g.Rate(hq) <= before {
		t.Fatal("route should raise production")
	}
	if err := g.Link(0, 0, 15); err == nil {
		t.Fatal("linking to a rival city should fail")
	}
}

func TestStreamCutsRivalRoute(t *testing.T) {
	g := humanGame(t)
	// rival route SALTMARSH (8) - VIGIL (10); a stream CENTRAL RESERVE (6) -> OBOL (7) crosses it
	for _, id := range []int{8, 10} {
		g.Nodes[id].Owner, g.Nodes[id].Time = 1, 50
	}
	if err := g.Link(1, 8, 10); err != nil {
		t.Fatal(err)
	}
	g.Nodes[6].Owner, g.Nodes[6].Time = 0, 60
	if err := g.Send(0, 6, 7, 0.5); err != nil {
		t.Fatal(err)
	}
	run(g, 4)
	if len(g.Routes) != 0 {
		t.Fatal("stream should have cut the rival route")
	}
}

func TestStimulusAndInterest(t *testing.T) {
	g := humanGame(t)
	if err := g.TakeStimulus(0); err != nil {
		t.Fatal(err)
	}
	p := g.Players[0]
	if p.Debt != StimulusAmount || p.Lucidity >= 100 {
		t.Fatalf("debt %v lucidity %v", p.Debt, p.Lucidity)
	}
	run(g, PhaseLen+1)
	if p.Debt <= StimulusAmount {
		t.Fatalf("interest not applied: %v", p.Debt)
	}
}

func TestEliminationAndWinner(t *testing.T) {
	g := humanGame(t)
	g.Nodes[15].Owner = 0 // rival loses its only city
	g.Tick(0.1)
	if g.Players[1].Alive || g.Status != StatusOver || g.Winner != 0 {
		t.Fatalf("alive=%v status=%s winner=%d", g.Players[1].Alive, g.Status, g.Winner)
	}
}

func TestMatchesEnd(t *testing.T) {
	for seed := int64(1); seed <= 15; seed++ {
		g := newAIGame(t, seed, 4)
		run(g, PhaseCount*PhaseLen+5)
		if g.Status != StatusOver || g.Winner < 0 {
			t.Fatalf("seed %d: status %s winner %d", seed, g.Status, g.Winner)
		}
	}
}

func TestViewSerializes(t *testing.T) {
	g := newAIGame(t, 5, 3)
	run(g, 60)
	g.Players[0].Lucidity = 10
	b, err := json.Marshal(g.View(0))
	if err != nil || len(b) < 100 {
		t.Fatalf("view: %v %d", err, len(b))
	}
	lobby, _ := json.Marshal(New(1).View(0))
	for _, f := range []string{`"fleets":[]`, `"routes":[]`, `"players":[]`} {
		if !strings.Contains(string(lobby), f) {
			t.Fatalf("empty view should encode %s", f)
		}
	}
}

// TestBalance reports how AI-only matches play out; run with -v.
func TestBalance(t *testing.T) {
	for n := 2; n <= 4; n++ {
		surv, early, nodes, ups, routes, length := 0, 0, 0, 0, 0, 0.0
		const games = 30
		for seed := int64(100); seed < 100+games; seed++ {
			g := newAIGame(t, seed, n)
			run(g, PhaseCount*PhaseLen+5)
			if g.Now < PhaseCount*PhaseLen-1 {
				early++
			}
			for _, p := range g.Players {
				if p.Alive {
					surv++
				}
			}
			for _, nd := range g.Nodes {
				if nd.Owner >= 0 {
					nodes++
					ups += nd.Mint + nd.Bulwark + nd.Relay
				}
			}
			routes += len(g.Routes)
			length += g.Now
		}
		t.Logf("players=%d length %.0fs, survivors %.2f, decided early %d/%d, owned cities %.1f, upgrade tiers %.1f, routes %.1f",
			n, length/games, float64(surv)/games, early, games, float64(nodes)/games, float64(ups)/games, float64(routes)/games)
	}
}
