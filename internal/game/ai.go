package game

import "math"

// AI personalities weight task kinds differently.
var personalities = map[string]map[string]float64{
	"bursar":   {"harvest": 1.4, "courier": 1.0, "claim": 1.2, "sabotage": 0.6, "mercy": 0.5, "contract": 0.8},
	"widow":    {"harvest": 0.9, "courier": 0.9, "claim": 1.0, "sabotage": 1.8, "mercy": 0.6, "contract": 1.0},
	"orpheus":  {"harvest": 0.7, "courier": 1.2, "claim": 1.4, "sabotage": 0.7, "mercy": 1.6, "contract": 1.2},
	"cardinal": {"harvest": 1.1, "courier": 1.1, "claim": 1.1, "sabotage": 1.1, "mercy": 1.0, "contract": 1.4},
}

// AIRoster gives names and personalities for computer rivals, in seat order.
var AIRoster = []struct{ Name, Personality string }{
	{"THE BURSAR", "bursar"},
	{"WIDOW KESSLER", "widow"},
	{"ORPHEUS-9", "orpheus"},
	{"CARDINAL NULL", "cardinal"},
}

func (g *Game) think(p *Player) {
	remaining := float64(PhaseCount)*PhaseLen - g.Now

	if p.Clock < 1800 && p.Loans < MaxLoans {
		_ = g.TakeLoan(p.ID)
	}
	if p.Debt > 0 && g.Phase >= 3 && p.Clock > p.Debt*3 {
		_ = g.Repay(p.ID)
	}

	var agent *Agent
	for _, a := range g.Agents {
		if a.Owner == p.ID && a.State == "idle" {
			agent = a
			break
		}
	}
	if agent == nil {
		return
	}

	weights := personalities[p.Personality]
	if weights == nil {
		weights = personalities["cardinal"]
	}
	var best *Task
	bestVal := 0.0
	for _, t := range g.Tasks {
		if t.ClaimedBy != -1 || (t.Private >= 0 && t.Private != p.ID) || g.Now-t.Born < AIReaction {
			continue
		}
		n := g.Nodes[t.Node]
		if p.Clock < t.Cost+900 {
			continue
		}
		if t.Kind == "sabotage" && n.Owner == p.ID {
			continue
		}
		travel := dist(agent.X, agent.Z, n.X, n.Z) / AgentSpeed
		if t.Expires-g.Now < 2 {
			continue
		}
		var gain float64
		total := travel*2 + t.Duration
		switch t.Kind {
		case "harvest":
			gain = math.Min(n.Reserve, t.Payout)
		case "courier":
			dst := g.Nodes[t.Target]
			carry := dist(n.X, n.Z, dst.X, dst.Z) / AgentSpeed
			gain = t.Payout * (1 - CourierDecay*carry)
			total += carry
		case "claim":
			rate := CityIncome
			if n.Kind == KindBank {
				rate = BankIncome
			}
			gain = math.Min(n.Reserve, rate*remaining) * 0.7
		case "sabotage":
			gain = t.Payout
			if leader := g.leader(); leader >= 0 && n.Owner == leader && leader != p.ID {
				gain *= 1.5
			}
		case "mercy":
			gain = 300
			if p.Lucidity < 55 {
				gain = 2400
			}
		case "contract":
			gain = t.Cost * 1.8
		}
		if t.Lucidity < 0 && p.Lucidity+t.Lucidity < 30 {
			gain *= 0.3
		}
		val := (gain - t.Cost) / total * weights[t.Kind] * (0.85 + g.rng.Float64()*0.3)
		if val > bestVal {
			best, bestVal = t, val
		}
	}
	if best != nil {
		_ = g.Dispatch(p.ID, best.ID)
	}
}

func (g *Game) leader() int {
	best, top := -1, -1.0
	for _, p := range g.Players {
		if p.Alive && p.Clock > top {
			best, top = p.ID, p.Clock
		}
	}
	return best
}
