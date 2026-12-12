package game

import "math"

// personality tunes how an AI spends its time.
type personality struct {
	aggression float64 // weight on hostile (player-held) targets vs neutrals
	economy    float64 // appetite for mints and routes
	defense    float64 // appetite for bulwarks
	relay      float64 // appetite for relays
	reserve    float64 // share of a pool it keeps home when attacking
}

var personalities = map[string]personality{
	"bursar":   {aggression: 0.7, economy: 1.5, defense: 0.8, relay: 0.3, reserve: 0.35},
	"widow":    {aggression: 1.6, economy: 0.8, defense: 0.6, relay: 1.2, reserve: 0.2},
	"orpheus":  {aggression: 0.8, economy: 1.1, defense: 1.6, relay: 0.5, reserve: 0.4},
	"cardinal": {aggression: 1.1, economy: 1.1, defense: 1.0, relay: 0.8, reserve: 0.3},
}

// AIRoster gives names and personalities for computer rivals, in seat order.
var AIRoster = []struct{ Name, Personality string }{
	{"THE BURSAR", "bursar"},
	{"WIDOW KESSLER", "widow"},
	{"ORPHEUS-9", "orpheus"},
	{"CARDINAL NULL", "cardinal"},
}

func (g *Game) think(p *Player) {
	pers, ok := personalities[p.Personality]
	if !ok {
		pers = personalities["cardinal"]
	}
	var mine []*Node
	for _, n := range g.Nodes {
		if n.Owner == p.ID {
			mine = append(mine, n)
		}
	}
	if len(mine) == 0 {
		return
	}

	if g.Total(p.ID) < 25 && p.Stimulus < MaxStimulus && g.Phase >= 1 {
		_ = g.TakeStimulus(p.ID)
	}
	if p.Debt > 0 && g.Phase >= 3 {
		_ = g.Repay(p.ID)
	}

	if g.defend(p, mine) {
		return
	}
	if g.rng.Float64() < 0.45 && g.invest(p, pers, mine) {
		return
	}
	g.attack(p, pers, mine)
}

// threat is the largest hostile pool within striking distance of a city.
func (g *Game) threat(n *Node, pid int) float64 {
	t := 0.0
	for _, m := range g.Nodes {
		if m.Owner >= 0 && m.Owner != pid && dist(n.X, n.Z, m.X, m.Z) < 32 {
			t = math.Max(t, m.Time)
		}
	}
	return t
}

// defend reinforces a city that is about to be overrun by incoming streams.
func (g *Game) defend(p *Player, mine []*Node) bool {
	for _, n := range mine {
		incoming := 0.0
		for _, f := range g.Fleets {
			if f.To == n.ID && f.Owner != p.ID {
				incoming += f.Amount * g.Absorb(n)
			}
		}
		if incoming < n.Time*0.9 {
			continue
		}
		var best *Node
		for _, m := range mine {
			if m != n && m.Time > 10 && (best == nil || m.Time/dist(m.X, m.Z, n.X, n.Z) > best.Time/dist(best.X, best.Z, n.X, n.Z)) {
				best = m
			}
		}
		if best != nil {
			return g.Send(p.ID, best.ID, n.ID, 0.6) == nil
		}
	}
	return false
}

func (g *Game) invest(p *Player, pers personality, mine []*Node) bool {
	for _, n := range mine {
		threat := g.threat(n, p.ID)
		pick := ""
		switch {
		case threat > n.Time*0.6 && n.Bulwark < MaxTier && g.rng.Float64() < 0.5*pers.defense:
			pick = "bulwark"
		case n.Mint < MaxTier && g.rng.Float64() < 0.45*pers.economy && (n.Mint < 2 || g.Phase >= 2):
			pick = "mint"
		case n.Relay < 2 && g.rng.Float64() < 0.25*pers.relay:
			pick = "relay"
		}
		if pick == "" {
			continue
		}
		tier := map[string]int{"mint": n.Mint, "bulwark": n.Bulwark, "relay": n.Relay}[pick]
		if n.Time > UpgradeCost[tier]*1.6+10 && g.Upgrade(p.ID, n.ID, pick) == nil {
			return true
		}
	}
	if g.rng.Float64() < 0.5*pers.economy {
		for _, a := range mine {
			if a.Time < RouteCost+20 || g.routesAt(a.ID) >= MaxRoutesPerNode {
				continue
			}
			var best *Node
			for _, b := range mine {
				d := dist(a.X, a.Z, b.X, b.Z)
				if b == a || d > RouteRange*0.8 || g.routesAt(b.ID) >= MaxRoutesPerNode || g.linked(a.ID, b.ID) {
					continue
				}
				if best == nil || d < dist(a.X, a.Z, best.X, best.Z) {
					best = b
				}
			}
			if best != nil && g.Link(p.ID, a.ID, best.ID) == nil {
				return true
			}
		}
	}
	return false
}

func (g *Game) linked(a, b int) bool {
	for _, r := range g.Routes {
		if (r.A == a && r.B == b) || (r.A == b && r.B == a) {
			return true
		}
	}
	return false
}

// attack picks the most valuable target it can actually take from one city.
func (g *Game) attack(p *Player, pers personality, mine []*Node) {
	leader, top := -1, -1.0
	for _, q := range g.Players {
		if q.Alive && q.ID != p.ID {
			if t := g.Total(q.ID); t > top {
				leader, top = q.ID, t
			}
		}
	}
	type option struct {
		from, to int
		frac     float64
		score    float64
	}
	var best *option
	for _, src := range mine {
		spare := src.Time * (1 - pers.reserve)
		if spare < 8 {
			continue
		}
		speed := FleetSpeed * (1 + RelaySpeed*float64(src.Relay))
		decay := math.Max(0.002, TransitDecay-RelayDecayCut*float64(src.Relay))
		for _, dst := range g.Nodes {
			if dst.Owner == p.ID {
				continue
			}
			d := dist(src.X, src.Z, dst.X, dst.Z)
			travel := d / speed
			pending := 0.0
			for _, f := range g.Fleets {
				if f.To == dst.ID && f.Owner == p.ID {
					pending += f.Amount
				}
			}
			defense := dst.Time + math.Max(0, g.Rate(dst))*travel
			need := defense/g.Absorb(dst) - pending
			need = need*1.1 + 3
			arrive := spare * (1 - decay*travel)
			if pending > 0 && need <= 3 {
				continue
			}
			if arrive < need {
				continue
			}
			value := CityRate * Zones[dst.Zone].Yield
			if dst.Kind == KindBank {
				value *= 2.2
			}
			value *= 1 + 0.3*float64(dst.Mint)
			if dst.Owner >= 0 {
				value *= pers.aggression
				if dst.Owner == leader {
					value *= 1.3
				}
				if g.Players[dst.Owner].HQ == dst.ID {
					value *= 1.4
				}
			}
			score := value / (need + d*0.4)
			if best == nil || score > best.score {
				frac := math.Min(1, need/(1-decay*travel)/src.Time)
				best = &option{src.ID, dst.ID, math.Max(frac, 0.1), score}
			}
		}
	}
	if best != nil {
		_ = g.Send(p.ID, best.from, best.to, best.frac)
	}
}
