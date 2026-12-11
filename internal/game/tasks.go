package game

import "math"

// Task kinds:
//   harvest  - drain a node's reserve into your clock; costs lucidity
//   courier  - collect a capsule and carry it; payout decays in transit
//   claim    - annex a neutral node for steady income
//   sabotage - freeze a rival node's income and skim their clock; leaves a trace
//   mercy    - give time away; restores lucidity, neutral nodes join you
//   contract - anonymous job with an unknown outcome

func (g *Game) tickTasks() {
	keep := g.Tasks[:0]
	for _, t := range g.Tasks {
		if t.ClaimedBy == -2 || (t.ClaimedBy == -1 && g.Now >= t.Expires) {
			continue
		}
		keep = append(keep, t)
	}
	g.Tasks = keep

	if g.Now >= g.nextSpawn {
		public := 0
		for _, t := range g.Tasks {
			if t.Private < 0 && t.ClaimedBy == -1 {
				public++
			}
		}
		if public < 6+len(g.Players) {
			g.spawnTask()
		}
		alive := 0
		for _, p := range g.Players {
			if p.Alive {
				alive++
			}
		}
		// Roughly constant task flow per surviving controller.
		g.nextSpawn = g.Now + (16.0+g.rng.Float64()*6.0)/float64(alive+1)
	}

	for _, p := range g.Players {
		if !p.Alive || p.Lucidity >= GhostLucidity {
			continue
		}
		fakes := 0
		for _, t := range g.Tasks {
			if t.Private == p.ID {
				fakes++
			}
		}
		chance := (GhostLucidity - p.Lucidity) / GhostLucidity * 0.04
		if fakes < 3 && g.rng.Float64() < chance {
			g.spawnFake(p.ID)
		}
	}
}

func (g *Game) scale(n *Node) float64 {
	ph := math.Min(float64(g.Phase), PhaseCount-1)
	return Zones[n.Zone].Drain * math.Pow(PhaseDrain[int(ph)], 0.8)
}

func (g *Game) openOn(node int, kind string) bool {
	for _, t := range g.Tasks {
		if t.Node == node && t.Kind == kind {
			return true
		}
	}
	return false
}

func (g *Game) pickNode(ok func(n *Node) bool) *Node {
	var c []*Node
	for _, n := range g.Nodes {
		if ok(n) {
			c = append(c, n)
		}
	}
	if len(c) == 0 {
		return nil
	}
	return c[g.rng.Intn(len(c))]
}

func (g *Game) spawnTask() {
	kinds := []struct {
		k string
		w int
	}{{"harvest", 30}, {"courier", 20}, {"claim", 15}, {"sabotage", 14}, {"mercy", 11}, {"contract", 10}}
	for attempt := 0; attempt < 8; attempt++ {
		roll := g.rng.Intn(100)
		kind := "harvest"
		for _, k := range kinds {
			if roll < k.w {
				kind = k.k
				break
			}
			roll -= k.w
		}
		if t := g.makeTask(kind); t != nil {
			g.Tasks = append(g.Tasks, t)
			return
		}
	}
}

func (g *Game) isHQ(id int) bool {
	for _, p := range g.Players {
		if p.HQ == id && p.Alive {
			return true
		}
	}
	return false
}

func (g *Game) makeTask(kind string) *Task {
	t := &Task{ID: g.id(), Kind: kind, Target: -1, ClaimedBy: -1, Private: -1, Born: g.Now,
		Expires: g.Now + 40 + g.rng.Float64()*25}
	free := func(n *Node) bool { return !n.Ghost && !g.openOn(n.ID, kind) }
	var n *Node
	switch kind {
	case "harvest":
		n = g.pickNode(func(n *Node) bool { return free(n) && n.Reserve > 1200 && !g.isHQ(n.ID) })
		if n == nil {
			return nil
		}
		s := g.scale(n)
		t.Cost, t.Duration, t.Lucidity = 600*s, 7, -10
		t.Payout = (1500 + g.rng.Float64()*1200) * s
		if n.Kind == KindBank {
			t.Payout *= 1.6
			t.Lucidity = -14
		}
	case "courier":
		n = g.pickNode(free)
		if n == nil {
			return nil
		}
		dst := g.pickNode(func(m *Node) bool { return !m.Ghost && dist(n.X, n.Z, m.X, m.Z) > 25 })
		if dst == nil {
			return nil
		}
		t.Target = dst.ID
		s := g.scale(dst)
		t.Cost, t.Duration = 900*s, 3
		t.Payout = (2700 + dist(n.X, n.Z, dst.X, dst.Z)*25) * s
	case "claim":
		n = g.pickNode(func(n *Node) bool { return free(n) && n.Owner == -1 })
		if n == nil {
			return nil
		}
		t.Cost, t.Duration = 1800*g.scale(n), 9
		if n.Kind == KindBank {
			t.Cost *= 2.2
			t.Duration = 14
		}
	case "sabotage":
		n = g.pickNode(func(n *Node) bool { return free(n) && n.Owner >= 0 })
		if n == nil {
			return nil
		}
		t.Cost, t.Duration, t.Lucidity = 1200*g.scale(n), 6, -6
		t.Payout = SabotageSteal * 0.66
	case "mercy":
		n = g.pickNode(func(n *Node) bool { return free(n) && n.Kind == KindCity })
		if n == nil {
			return nil
		}
		t.Cost, t.Duration, t.Lucidity = 1200*g.scale(n), 4, 18
	case "contract":
		n = g.pickNode(free)
		if n == nil {
			return nil
		}
		t.Cost, t.Duration = 1500*g.scale(n), 8
	}
	t.Node = n.ID
	return t
}

// spawnFake plants a hallucinated task that only one player can see.
func (g *Game) spawnFake(pid int) {
	n := g.pickNode(func(n *Node) bool { return !n.Ghost })
	if n == nil {
		return
	}
	kind := "harvest"
	if g.rng.Intn(2) == 0 {
		kind = "contract"
	}
	s := g.scale(n)
	t := &Task{ID: g.id(), Kind: kind, Node: n.ID, Target: -1, ClaimedBy: -1, Private: pid, Fake: true, Born: g.Now,
		Expires: g.Now + 25 + g.rng.Float64()*15, Cost: 600 * s, Duration: 6, Lucidity: -10}
	if kind == "harvest" {
		t.Payout = 7200 * s
	} else {
		t.Cost = 1500 * s
	}
	g.Tasks = append(g.Tasks, t)
}

func (g *Game) resolve(pid int, t *Task) {
	p := g.Players[pid]
	n := g.Nodes[t.Node]
	p.Lucidity = math.Max(0, math.Min(100, p.Lucidity+t.Lucidity))
	switch t.Kind {
	case "harvest":
		amt := math.Min(n.Reserve, t.Payout)
		n.Reserve -= amt
		p.Clock += amt
		g.event(pid, "good", "HARVESTED %s FROM %s. THEY WILL NOT MISS IT.", Fmt(amt), n.Name)
		if n.Owner >= 0 && n.Owner != pid {
			g.event(n.Owner, "trace", "%s WAS HARVESTED BY %s.", n.Name, p.Name)
		}
		if n.Reserve <= 1 {
			g.ghost(n)
		}
	case "claim":
		if n.Owner != -1 || n.Ghost {
			p.Clock += t.Cost / 2
			g.event(pid, "bad", "%s WAS TAKEN BEFORE YOU ARRIVED. HALF YOUR STAKE RETURNED.", n.Name)
			return
		}
		n.Owner = pid
		g.event(pid, "good", "%s NOW TITHES TO YOU.", n.Name)
	case "sabotage":
		if n.Owner < 0 || n.Owner == pid {
			g.event(pid, "info", "%s CHANGED HANDS. THE SABOTAGE WAS WASTED.", n.Name)
			return
		}
		v := g.Players[n.Owner]
		steal := math.Min(SabotageSteal, math.Max(0, v.Clock))
		v.Clock -= steal
		p.Clock += steal * 0.66
		n.FrozenUntil = g.Now + FreezeTime
		g.event(pid, "good", "%s FROZEN. SKIMMED %s.", n.Name, Fmt(steal*0.66))
		g.event(n.Owner, "trace", "TRACE: %s SABOTAGED %s. YOU LOST %s.", p.Name, n.Name, Fmt(steal))
	case "mercy":
		if n.Owner == -1 && !n.Ghost {
			n.Owner = pid
			g.event(pid, "good", "THE PEOPLE OF %s REMEMBER YOUR KINDNESS. THEY JOIN YOU.", n.Name)
		} else {
			g.event(pid, "good", "YOU GAVE TIME AWAY. YOUR MIND FEELS CLEARER.")
		}
	case "contract":
		r := g.rng.Float64()
		switch {
		case r < 0.55:
			amt := t.Cost * (1.6 + g.rng.Float64()*0.6)
			p.Clock += amt
			g.event(pid, "good", "CONTRACT FULFILLED. DO NOT ASK WHAT WAS INSIDE. +%s.", Fmt(amt))
		case r < 0.85:
			p.Lucidity = math.Max(0, p.Lucidity-15)
			g.event(pid, "bad", "THE PACKAGE WAS EMPTY. SOMEONE WAS WATCHING YOU OPEN IT.")
		default:
			p.Clock += t.Cost
			g.event(pid, "info", "%s", loreLines[g.rng.Intn(len(loreLines))])
		}
	}
}
