// Package game holds the authoritative Time Fronts simulation. It knows
// nothing about networking: the server drives Tick and calls the command
// methods under the room's lock.
//
// Every city holds a pool of time (in minutes) that refills while you own
// it. Players send streams of time between cities; a stream larger than a
// hostile city's pool captures it. Time spent on upgrades and trade routes is
// time you cannot send or hold.
package game

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
)

// Tuning. Time is in minutes; Now and durations are in real seconds.
const (
	PhaseCount   = 5
	PhaseLen     = 100.0
	MaxPlayers   = 4
	HQStart      = 40.0
	HQRate       = 1.1 // HQs ignore zone yield so no seat starts richer
	CityRate     = 0.7
	BankRate     = 1.4
	CityCap      = 120.0
	BankCap      = 240.0
	OverCapBleed = 0.02 // share of the excess above cap lost per second
	NeutralRegen = 0.12

	FleetSpeed    = 8.0
	RelaySpeed    = 0.3   // +30% speed per relay tier
	TransitDecay  = 0.015 // share of a stream lost per second in transit
	RelayDecayCut = 0.004
	BulwarkCut    = 0.15 // hostile arrivals shrink 15% per bulwark tier
	CapitalCut    = 0.25 // capitals absorb a further 25% of hostile arrivals
	MintBoost     = 0.5  // +50% production per mint tier
	UpkeepPerTier = 0.05
	MaxTier       = 3

	RouteBonus       = 0.3
	RouteCost        = 15.0
	RouteRange       = 45.0
	MaxRoutesPerNode = 2
	RouteCutRadius   = 1.2

	StimulusAmount   = 45.0
	MaxStimulus      = 3
	StimulusInterest = 0.2

	LucidityRegen    = 0.35
	LieLucidity      = 45.0
	PhantomLucidity  = 25.0
	CaptureLucidity  = -3.0
	CutLucidity      = -5.0
	StimulusLucidity = -10.0
)

// UpgradeCost is paid from the upgraded city's own pool.
var UpgradeCost = [MaxTier]float64{20, 40, 80}

// PhaseDecay is the share of every non-bank pool lost as each phase begins:
// the Ministry's inflation.
var PhaseDecay = [PhaseCount]float64{0, 0.08, 0.12, 0.16, 0.20}

var playerColors = []string{"#4dffb8", "#ff5a4d", "#ffc94d", "#b48cff"}

type Status string

const (
	StatusLobby   Status = "lobby"
	StatusRunning Status = "running"
	StatusOver    Status = "over"
)

type Event struct {
	T    float64 `json:"t"`
	Kind string  `json:"kind"` // good, bad, info, ministry, trace
	Text string  `json:"text"`
}

type Player struct {
	ID          int
	Name        string
	Color       string
	IsAI        bool
	Personality string
	Alive       bool
	HQ          int
	Lucidity    float64
	Debt        float64
	Stimulus    int
	DiedAt      float64
	events      []Event
	nextThink   float64
}

type Node struct {
	NodeDef
	Owner   int
	Time    float64
	Base    float64 // neutral garrison it regrows toward
	Mint    int
	Bulwark int
	Relay   int
}

type Fleet struct {
	ID       int
	Owner    int
	From, To int
	Amount   float64
	Progress float64 // 0..1 along the straight line From->To
	Dist     float64
	Speed    float64
	Decay    float64
}

type Route struct {
	ID    int
	Owner int
	A, B  int
}

type Game struct {
	rng       *rand.Rand
	Status    Status
	Now       float64
	Phase     int
	Nodes     []*Node
	Players   []*Player
	Fleets    []*Fleet
	Routes    []*Route
	Winner    int
	Broadcast string
	nextID    int
	nextNews  float64
}

func New(seed int64) *Game {
	g := &Game{rng: rand.New(rand.NewSource(seed)), Status: StatusLobby, Winner: -1}
	for _, d := range NodeDefs {
		y := Zones[d.Zone].Yield
		base := math.Round((8 + g.rng.Float64()*14) * y)
		if d.Kind == KindBank {
			base = math.Round(45 * y)
		}
		g.Nodes = append(g.Nodes, &Node{NodeDef: d, Owner: -1, Time: base, Base: base})
	}
	g.Broadcast = "STAND BY FOR ALLOCATION."
	return g
}

func (g *Game) id() int { g.nextID++; return g.nextID }

// AddPlayer seats a player at the next headquarters.
func (g *Game) AddPlayer(name string, ai bool, personality string) (*Player, error) {
	if g.Status != StatusLobby {
		return nil, errors.New("match already started")
	}
	if len(g.Players) >= MaxPlayers {
		return nil, errors.New("grid is full")
	}
	pid := len(g.Players)
	p := &Player{ID: pid, Name: name, Color: playerColors[pid], IsAI: ai, Personality: personality,
		Alive: true, HQ: HQs[pid], Lucidity: 100}
	g.Players = append(g.Players, p)
	hq := g.Nodes[p.HQ]
	hq.Owner, hq.Time, hq.Base = pid, HQStart, HQStart
	return p, nil
}

func (g *Game) Start() error {
	if g.Status != StatusLobby {
		return errors.New("match already started")
	}
	if len(g.Players) < 2 {
		return errors.New("need at least two controllers")
	}
	g.Status = StatusRunning
	g.Broadcast = phaseLines[0]
	g.everyone("ministry", "%s", phaseLines[0])
	g.nextNews = 25
	for _, p := range g.Players {
		p.nextThink = 2 + g.rng.Float64()
	}
	return nil
}

func (p *Player) push(e Event) {
	p.events = append(p.events, e)
	if len(p.events) > 40 {
		p.events = p.events[len(p.events)-40:]
	}
}

func (g *Game) event(pid int, kind, format string, a ...any) {
	if pid < 0 || pid >= len(g.Players) {
		return
	}
	g.Players[pid].push(Event{g.Now, kind, fmt.Sprintf(format, a...)})
}

func (g *Game) everyone(kind, format string, a ...any) {
	for _, p := range g.Players {
		g.event(p.ID, kind, format, a...)
	}
}

func (g *Game) isHQ(n *Node) bool {
	return n.Owner >= 0 && g.Players[n.Owner].HQ == n.ID
}

// Cap is the pool size above which a city stops producing and bleeds.
func (n *Node) Cap() float64 {
	c := CityCap
	if n.Kind == KindBank {
		c = BankCap
	}
	return c * (1 + 0.25*float64(n.Mint))
}

func (g *Game) routesAt(node int) int {
	c := 0
	for _, r := range g.Routes {
		if r.A == node || r.B == node {
			c++
		}
	}
	return c
}

// Rate is a city's net production per second (before the cap).
func (g *Game) Rate(n *Node) float64 {
	if n.Owner < 0 {
		return 0
	}
	base := CityRate * Zones[n.Zone].Yield
	if n.Kind == KindBank {
		base = BankRate * Zones[n.Zone].Yield
	}
	if g.isHQ(n) {
		base = HQRate
	}
	r := base * (1 + MintBoost*float64(n.Mint)) * (1 + RouteBonus*float64(g.routesAt(n.ID)))
	return r - UpkeepPerTier*float64(n.Mint+n.Bulwark+n.Relay)
}

// Absorb is the share of a hostile stream that actually lands on a city.
func (g *Game) Absorb(n *Node) float64 {
	a := 1 - BulwarkCut*float64(n.Bulwark)
	if g.isHQ(n) {
		a *= 1 - CapitalCut
	}
	return a
}

// Tick advances the simulation by dt real seconds.
func (g *Game) Tick(dt float64) {
	if g.Status != StatusRunning {
		return
	}
	g.Now += dt
	if ph := int(g.Now / PhaseLen); ph != g.Phase {
		if ph >= PhaseCount {
			g.finish()
			return
		}
		g.Phase = ph
		g.onPhase()
	}

	g.produce(dt)
	g.moveFleets(dt)
	for _, p := range g.Players {
		if p.Alive {
			p.Lucidity = math.Min(100, p.Lucidity+LucidityRegen*dt)
		}
	}
	g.checkEliminations()
	for _, p := range g.Players {
		if p.Alive && p.IsAI && g.Now >= p.nextThink {
			g.think(p)
			p.nextThink = g.Now + 1.3 + g.rng.Float64()*0.8
		}
	}
	if g.Now >= g.nextNews {
		g.Broadcast = ministryNews[g.rng.Intn(len(ministryNews))]
		g.nextNews = g.Now + 20 + g.rng.Float64()*12
	}
	alive := 0
	for _, p := range g.Players {
		if p.Alive {
			alive++
		}
	}
	if alive <= 1 {
		g.finish()
	}
}

func (g *Game) produce(dt float64) {
	for _, n := range g.Nodes {
		if n.Owner < 0 {
			if n.Time < n.Base {
				n.Time = math.Min(n.Base, n.Time+NeutralRegen*dt)
			}
			continue
		}
		cap := n.Cap()
		if n.Time > cap {
			n.Time -= (n.Time - cap) * OverCapBleed * dt
			continue
		}
		n.Time = math.Max(0, math.Min(cap, n.Time+g.Rate(n)*dt))
	}
}

func (g *Game) moveFleets(dt float64) {
	keep := g.Fleets[:0]
	for _, f := range g.Fleets {
		f.Progress += f.Speed * dt / f.Dist
		f.Amount *= 1 - f.Decay*dt
		if f.Progress >= 1 {
			g.arrive(f)
			continue
		}
		g.cutRoutes(f)
		keep = append(keep, f)
	}
	g.Fleets = keep
}

// FleetPos is a stream's position on the ground plane.
func (g *Game) FleetPos(f *Fleet) (float64, float64) {
	a, b := g.Nodes[f.From], g.Nodes[f.To]
	return a.X + (b.X-a.X)*f.Progress, a.Z + (b.Z-a.Z)*f.Progress
}

func segDist(px, pz, ax, az, bx, bz float64) float64 {
	dx, dz := bx-ax, bz-az
	l2 := dx*dx + dz*dz
	t := 0.0
	if l2 > 0 {
		t = math.Max(0, math.Min(1, ((px-ax)*dx+(pz-az)*dz)/l2))
	}
	return dist(px, pz, ax+t*dx, az+t*dz)
}

// cutRoutes severs any rival trade route a stream passes over.
func (g *Game) cutRoutes(f *Fleet) {
	x, z := g.FleetPos(f)
	keep := g.Routes[:0]
	for _, r := range g.Routes {
		a, b := g.Nodes[r.A], g.Nodes[r.B]
		near := dist(x, z, a.X, a.Z) < 3 || dist(x, z, b.X, b.Z) < 3
		if r.Owner != f.Owner && !near && segDist(x, z, a.X, a.Z, b.X, b.Z) < RouteCutRadius {
			cutter := g.Players[f.Owner]
			cutter.Lucidity = math.Max(0, cutter.Lucidity+CutLucidity)
			g.event(f.Owner, "good", "YOU CUT THE ROUTE %s–%s.", a.Name, b.Name)
			g.event(r.Owner, "trace", "%s CUT YOUR ROUTE %s–%s.", cutter.Name, a.Name, b.Name)
			continue
		}
		keep = append(keep, r)
	}
	g.Routes = keep
}

func (g *Game) arrive(f *Fleet) {
	n := g.Nodes[f.To]
	if n.Owner == f.Owner {
		n.Time += f.Amount
		return
	}
	hit := f.Amount * g.Absorb(n)
	n.Time -= hit
	if n.Time >= 0 {
		if n.Owner >= 0 {
			g.event(n.Owner, "info", "%s HELD AGAINST %s.", n.Name, g.Players[f.Owner].Name)
		}
		return
	}
	prev := n.Owner
	n.Owner, n.Time = f.Owner, -n.Time
	g.dropRoutes(n.ID)
	p := g.Players[f.Owner]
	if prev < 0 {
		p.Lucidity = math.Max(0, p.Lucidity+CaptureLucidity)
		g.event(f.Owner, "good", "%s IS YOURS.", n.Name)
		return
	}
	upgrades := ""
	if n.Mint+n.Bulwark+n.Relay > 0 {
		upgrades = " ITS UPGRADES ARE YOURS NOW."
	}
	g.event(f.Owner, "good", "YOU TOOK %s FROM %s.%s", n.Name, g.Players[prev].Name, upgrades)
	g.event(prev, "bad", "%s TOOK %s.", p.Name, n.Name)
	if g.Players[prev].HQ == n.ID {
		g.everyone("ministry", "%s'S CAPITAL HAS FALLEN TO %s.", g.Players[prev].Name, p.Name)
	}
}

func (g *Game) dropRoutes(node int) {
	keep := g.Routes[:0]
	for _, r := range g.Routes {
		if r.A != node && r.B != node {
			keep = append(keep, r)
		}
	}
	g.Routes = keep
}

func (g *Game) onPhase() {
	line := phaseLines[g.Phase]
	g.Broadcast = line
	g.everyone("ministry", "%s", line)
	decay := PhaseDecay[g.Phase]
	if decay > 0 {
		for _, n := range g.Nodes {
			if n.Kind != KindBank {
				n.Time *= 1 - decay
			}
		}
		g.everyone("bad", "INFLATION: EVERY POOL OUTSIDE A BANK LOST %d%%.", int(decay*100))
	}
	for _, p := range g.Players {
		if p.Alive && p.Debt > 0 {
			p.Debt *= 1 + StimulusInterest
			g.event(p.ID, "bad", "INTEREST APPLIED. YOU OWE THE MINISTRY %s.", Fmt(p.Debt))
		}
	}
}

func (g *Game) checkEliminations() {
	for _, p := range g.Players {
		if !p.Alive {
			continue
		}
		has := false
		for _, n := range g.Nodes {
			if n.Owner == p.ID {
				has = true
				break
			}
		}
		for _, f := range g.Fleets {
			if !has && f.Owner == p.ID {
				has = true
			}
		}
		if !has {
			p.Alive, p.DiedAt = false, g.Now
			g.everyone("bad", "%s HAS NO TIME LEFT ANYWHERE.", p.Name)
		}
	}
}

func (g *Game) finish() {
	if g.Status == StatusOver {
		return
	}
	g.Status = StatusOver
	best, bestScore := -1, math.Inf(-1)
	for _, p := range g.Players {
		if s := g.Score(p); s > bestScore {
			best, bestScore = p.ID, s
		}
	}
	g.Winner = best
	g.Broadcast = "ALLOCATION COMPLETE. THANK YOU FOR YOUR TIME."
	if best >= 0 {
		g.everyone("ministry", "%s IS DECLARED CONTINUOUS.", g.Players[best].Name)
	}
}

// Total is all the time a player holds: city pools plus streams in flight.
func (g *Game) Total(pid int) float64 {
	t := 0.0
	for _, n := range g.Nodes {
		if n.Owner == pid {
			t += n.Time
		}
	}
	for _, f := range g.Fleets {
		if f.Owner == pid {
			t += f.Amount
		}
	}
	return t
}

// Score ranks survivors by time held minus debt, the fallen by how long they lasted.
func (g *Game) Score(p *Player) float64 {
	if p.Alive {
		return 1e9 + g.Total(p.ID) - p.Debt
	}
	return p.DiedAt
}

// ---------- commands ----------

func (g *Game) livePlayer(pid int) (*Player, error) {
	if g.Status != StatusRunning {
		return nil, errors.New("match is not running")
	}
	if pid < 0 || pid >= len(g.Players) || !g.Players[pid].Alive {
		return nil, errors.New("you have no time left")
	}
	return g.Players[pid], nil
}

func (g *Game) ownNode(pid, id int) (*Node, error) {
	if id < 0 || id >= len(g.Nodes) {
		return nil, errors.New("no such city")
	}
	n := g.Nodes[id]
	if n.Owner != pid {
		return nil, errors.New("that city is not yours")
	}
	return n, nil
}

// Send streams a fraction of a city's pool toward another city.
func (g *Game) Send(pid, from, to int, frac float64) error {
	if _, err := g.livePlayer(pid); err != nil {
		return err
	}
	src, err := g.ownNode(pid, from)
	if err != nil {
		return err
	}
	if to < 0 || to >= len(g.Nodes) || to == from {
		return errors.New("pick a different destination")
	}
	frac = math.Max(0.1, math.Min(1, frac))
	amt := math.Floor(src.Time * frac)
	if amt < 1 {
		return errors.New("not enough time in that city")
	}
	src.Time -= amt
	dst := g.Nodes[to]
	g.Fleets = append(g.Fleets, &Fleet{
		ID: g.id(), Owner: pid, From: from, To: to, Amount: amt,
		Dist:  math.Max(1, dist(src.X, src.Z, dst.X, dst.Z)),
		Speed: FleetSpeed * (1 + RelaySpeed*float64(src.Relay)),
		Decay: math.Max(0.002, TransitDecay-RelayDecayCut*float64(src.Relay)),
	})
	return nil
}

// Upgrade buys the next tier of mint, bulwark or relay with the city's own time.
func (g *Game) Upgrade(pid, id int, kind string) error {
	if _, err := g.livePlayer(pid); err != nil {
		return err
	}
	n, err := g.ownNode(pid, id)
	if err != nil {
		return err
	}
	var tier *int
	switch kind {
	case "mint":
		tier = &n.Mint
	case "bulwark":
		tier = &n.Bulwark
	case "relay":
		tier = &n.Relay
	default:
		return errors.New("unknown upgrade")
	}
	if *tier >= MaxTier {
		return errors.New("already at the highest tier")
	}
	cost := UpgradeCost[*tier]
	if n.Time < cost {
		return fmt.Errorf("%s needs %s to upgrade", n.Name, Fmt(cost))
	}
	n.Time -= cost
	*tier++
	return nil
}

// Link opens a trade route between two of a player's cities.
func (g *Game) Link(pid, a, b int) error {
	if _, err := g.livePlayer(pid); err != nil {
		return err
	}
	na, err := g.ownNode(pid, a)
	if err != nil {
		return err
	}
	nb, err := g.ownNode(pid, b)
	if err != nil {
		return err
	}
	if a == b {
		return errors.New("a route needs two cities")
	}
	if dist(na.X, na.Z, nb.X, nb.Z) > RouteRange {
		return errors.New("too far apart for a route")
	}
	for _, r := range g.Routes {
		if (r.A == a && r.B == b) || (r.A == b && r.B == a) {
			return errors.New("already linked")
		}
	}
	if g.routesAt(a) >= MaxRoutesPerNode || g.routesAt(b) >= MaxRoutesPerNode {
		return errors.New("a city can hold only two routes")
	}
	if na.Time < RouteCost {
		return fmt.Errorf("a route costs %s", Fmt(RouteCost))
	}
	na.Time -= RouteCost
	g.Routes = append(g.Routes, &Route{ID: g.id(), Owner: pid, A: a, B: b})
	return nil
}

// stimulusTarget is the capital if still held, else the fullest city.
func (g *Game) stimulusTarget(p *Player) *Node {
	if n := g.Nodes[p.HQ]; n.Owner == p.ID {
		return n
	}
	var best *Node
	for _, n := range g.Nodes {
		if n.Owner == p.ID && (best == nil || n.Time > best.Time) {
			best = n
		}
	}
	return best
}

func (g *Game) TakeStimulus(pid int) error {
	p, err := g.livePlayer(pid)
	if err != nil {
		return err
	}
	if p.Stimulus >= MaxStimulus {
		return errors.New("the ministry has extended all the credit you will ever receive")
	}
	n := g.stimulusTarget(p)
	if n == nil {
		return errors.New("you hold no city to receive it")
	}
	p.Stimulus++
	p.Debt += StimulusAmount
	n.Time += StimulusAmount
	p.Lucidity = math.Max(0, p.Lucidity+StimulusLucidity)
	g.event(pid, "ministry", "STIMULUS: +%s TO %s. INTEREST %d%% PER PHASE.", Fmt(StimulusAmount), n.Name, int(StimulusInterest*100))
	return nil
}

func (g *Game) Repay(pid int) error {
	p, err := g.livePlayer(pid)
	if err != nil {
		return err
	}
	if p.Debt <= 0 {
		return errors.New("you owe nothing. for now")
	}
	n := g.stimulusTarget(p)
	if n == nil || n.Time < p.Debt {
		return errors.New("your fullest city cannot cover the debt")
	}
	n.Time -= p.Debt
	g.event(pid, "good", "DEBT OF %s SETTLED FROM %s.", Fmt(p.Debt), n.Name)
	p.Debt = 0
	return nil
}

// Fmt renders minutes as H:MM.
func Fmt(m float64) string {
	neg := ""
	if m < 0 {
		neg, m = "-", -m
	}
	t := int(math.Round(m))
	return fmt.Sprintf("%s%d:%02d", neg, t/60, t%60)
}
