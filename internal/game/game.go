// Package game holds the authoritative simulation. It has no knowledge of
// networking: the server package drives Tick and calls the command methods,
// always from a single goroutine or under the room's lock.
package game

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
)

// Tuning. Clocks and payouts are in game-seconds; Now and durations are in
// real seconds. At a drain multiplier of 1, one real second costs TimeScale
// game-seconds.
const (
	TimeScale       = 78.0
	StartClock      = 3 * 3600.0
	PhaseCount      = 5
	PhaseLen        = 90.0
	AgentsPerPlayer = 3
	AgentSpeed      = 7.0
	MaxLoans        = 3
	LoanAmount      = 3600.0
	LoanInterest    = 0.20
	LucidityRegen   = 0.3
	GhostLucidity   = 45.0
	PhantomLucidity = 25.0
	CityIncome      = 4.0
	BankIncome      = 14.0
	FreezeTime      = 45.0
	SabotageSteal   = 1500.0
	CourierDecay    = 0.02
	MaxPlayers      = 4
	StakeMargin     = 300.0
	AIReaction      = 2.5 // AI ignores tasks younger than this, so humans get a fair look
)

// PhaseDrain multiplies everyone's drain as the Global Reserve collapses.
var PhaseDrain = [PhaseCount]float64{1.0, 1.25, 1.55, 2.0, 2.7}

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
	Clock       float64
	Lucidity    float64
	Debt        float64
	Loans       int
	Alive       bool
	HQ          int
	DiedAt      float64
	events      []Event
	nextThink   float64
}

type Node struct {
	NodeDef
	Owner       int
	Reserve     float64
	MaxReserve  float64
	FrozenUntil float64
	Ghost       bool
}

type Agent struct {
	ID     int
	Owner  int
	X, Z   float64
	State  string // idle, out, work, carry, home
	TaskID int
	TX, TZ float64
	Work   float64
}

type Task struct {
	ID        int
	Kind      string
	Node      int
	Target    int
	Cost      float64
	Payout    float64
	Duration  float64
	Lucidity  float64
	Born      float64
	Expires   float64
	ClaimedBy int
	Private   int // -1 public, else visible only to that player
	Fake      bool
}

type Game struct {
	rng       *rand.Rand
	Status    Status
	Now       float64
	Phase     int
	Nodes     []*Node
	Players   []*Player
	Agents    []*Agent
	Tasks     []*Task
	Winner    int
	Broadcast string
	nextID    int
	nextSpawn float64
	nextNews  float64
}

func New(seed int64) *Game {
	g := &Game{rng: rand.New(rand.NewSource(seed)), Status: StatusLobby, Winner: -1}
	for _, d := range NodeDefs {
		r := 7200 + g.rng.Float64()*7200
		if d.Kind == KindBank {
			r = 12 * 3600
		}
		g.Nodes = append(g.Nodes, &Node{NodeDef: d, Owner: -1, Reserve: r, MaxReserve: r})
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
	p := &Player{
		ID: pid, Name: name, Color: playerColors[pid], IsAI: ai, Personality: personality,
		Clock: StartClock, Lucidity: 100, Alive: true, HQ: HQs[pid],
	}
	g.Players = append(g.Players, p)
	hq := g.Nodes[p.HQ]
	hq.Owner = pid
	hq.Reserve, hq.MaxReserve = 4*3600, 4*3600
	for i := 0; i < AgentsPerPlayer; i++ {
		g.Agents = append(g.Agents, &Agent{ID: g.id(), Owner: pid, X: hq.X, Z: hq.Z, State: "idle"})
	}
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
	for _, p := range g.Players {
		p.push(Event{0, "ministry", phaseLines[0]})
	}
	for i := 0; i < 6; i++ {
		g.spawnTask()
	}
	g.nextNews = 20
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

// DrainRate is game-seconds lost per real second for a player right now.
// It is the same for everyone so no seat starts at a disadvantage; zones
// change what tasks cost and pay instead.
func (g *Game) DrainRate(p *Player) float64 {
	ph := g.Phase
	if ph >= PhaseCount {
		ph = PhaseCount - 1
	}
	return TimeScale * PhaseDrain[ph]
}

// IncomeRate is game-seconds gained per real second from owned nodes.
func (g *Game) IncomeRate(p *Player) float64 {
	sum := 0.0
	for _, n := range g.Nodes {
		if n.Owner == p.ID && !n.Ghost && g.Now >= n.FrozenUntil {
			if n.Kind == KindBank {
				sum += BankIncome
			} else {
				sum += CityIncome
			}
		}
	}
	return sum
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

	for _, p := range g.Players {
		if !p.Alive {
			continue
		}
		p.Clock -= g.DrainRate(p) * dt
		p.Lucidity = math.Min(100, p.Lucidity+LucidityRegen*dt)
	}
	g.income(dt)
	g.moveAgents(dt)
	g.tickTasks()
	for _, p := range g.Players {
		if p.Alive && p.Clock <= 0 {
			g.eliminate(p)
		}
	}
	for _, p := range g.Players {
		if p.Alive && p.IsAI && g.Now >= p.nextThink {
			g.think(p)
			p.nextThink = g.Now + 1.0 + g.rng.Float64()*0.8
		}
	}
	if g.Now >= g.nextNews {
		g.Broadcast = ministryNews[g.rng.Intn(len(ministryNews))]
		g.nextNews = g.Now + 18 + g.rng.Float64()*12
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

func (g *Game) income(dt float64) {
	for _, n := range g.Nodes {
		if n.Owner < 0 || n.Ghost || g.Now < n.FrozenUntil {
			continue
		}
		rate := CityIncome
		if n.Kind == KindBank {
			rate = BankIncome
		}
		amt := math.Min(rate*dt, n.Reserve)
		n.Reserve -= amt
		g.Players[n.Owner].Clock += amt
		if n.Reserve <= 0 {
			g.ghost(n)
		}
	}
}

func (g *Game) ghost(n *Node) {
	if n.Ghost {
		return
	}
	n.Ghost, n.Reserve = true, 0
	g.everyone("info", "%s HAS RUN OUT OF TIME. SIGNAL LOST.", n.Name)
}

func (g *Game) onPhase() {
	line := phaseLines[g.Phase]
	g.Broadcast = line
	g.everyone("ministry", "%s", line)
	for _, p := range g.Players {
		if p.Alive && p.Debt > 0 {
			p.Debt *= 1 + LoanInterest
			g.event(p.ID, "bad", "INTEREST APPLIED. YOU OWE THE MINISTRY %s.", Fmt(p.Debt))
		}
	}
}

func (g *Game) eliminate(p *Player) {
	p.Alive, p.Clock, p.DiedAt = false, 0, g.Now
	g.everyone("bad", "%s'S CLOCK HAS STOPPED.", p.Name)
	for _, n := range g.Nodes {
		if n.Owner == p.ID {
			n.Owner = -1
		}
	}
	keep := g.Agents[:0]
	for _, a := range g.Agents {
		if a.Owner != p.ID {
			keep = append(keep, a)
		}
	}
	g.Agents = keep
	for _, t := range g.Tasks {
		if t.ClaimedBy == p.ID {
			t.Expires = 0
			t.ClaimedBy = -2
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
		s := g.Score(p)
		if s > bestScore {
			best, bestScore = p.ID, s
		}
	}
	g.Winner = best
	g.Broadcast = "ALLOCATION COMPLETE. THANK YOU FOR YOUR TIME."
	if best >= 0 {
		g.everyone("ministry", "%s IS DECLARED CONTINUOUS.", g.Players[best].Name)
	}
}

// Score ranks players: survivors by clock minus debt, the fallen by how long
// they lasted.
func (g *Game) Score(p *Player) float64 {
	if p.Alive {
		return 1e9 + p.Clock - p.Debt
	}
	return p.DiedAt
}

// Dispatch sends one of the player's idle agents to work a task.
func (g *Game) Dispatch(pid, taskID int) error {
	p, err := g.livePlayer(pid)
	if err != nil {
		return err
	}
	t := g.task(taskID)
	if t == nil || (t.Private >= 0 && t.Private != pid) {
		return errors.New("task no longer exists")
	}
	if t.ClaimedBy != -1 {
		return errors.New("task already claimed")
	}
	n := g.Nodes[t.Node]
	if t.Kind == "sabotage" && n.Owner == pid {
		return errors.New("you cannot sabotage yourself")
	}
	if t.Kind == "claim" && n.Owner != -1 {
		return errors.New("node is already held")
	}
	if p.Clock <= t.Cost+StakeMargin {
		return errors.New("the ministry will not let you stake your last minutes")
	}
	var agent *Agent
	for _, a := range g.Agents {
		if a.Owner == pid && a.State == "idle" {
			agent = a
			break
		}
	}
	if agent == nil {
		return errors.New("no idle agents")
	}
	p.Clock -= t.Cost
	t.ClaimedBy = pid
	agent.State, agent.TaskID, agent.TX, agent.TZ = "out", t.ID, n.X, n.Z
	return nil
}

func (g *Game) TakeLoan(pid int) error {
	p, err := g.livePlayer(pid)
	if err != nil {
		return err
	}
	if p.Loans >= MaxLoans {
		return errors.New("the ministry has extended all the credit you will ever receive")
	}
	p.Loans++
	p.Clock += LoanAmount
	p.Debt += LoanAmount
	g.event(pid, "ministry", "LOAN APPROVED: +%s. INTEREST %d%% PER PHASE.", Fmt(LoanAmount), int(LoanInterest*100))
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
	if p.Clock <= p.Debt+60 {
		return errors.New("repaying would stop your clock")
	}
	p.Clock -= p.Debt
	g.event(pid, "good", "DEBT OF %s SETTLED.", Fmt(p.Debt))
	p.Debt = 0
	return nil
}

func (g *Game) livePlayer(pid int) (*Player, error) {
	if g.Status != StatusRunning {
		return nil, errors.New("match is not running")
	}
	if pid < 0 || pid >= len(g.Players) || !g.Players[pid].Alive {
		return nil, errors.New("your clock has stopped")
	}
	return g.Players[pid], nil
}

func (g *Game) task(id int) *Task {
	for _, t := range g.Tasks {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func (g *Game) moveAgents(dt float64) {
	for _, a := range g.Agents {
		switch a.State {
		case "idle":
			continue
		case "work":
			a.Work -= dt
			if a.Work <= 0 {
				g.finishWork(a)
			}
			continue
		}
		d := dist(a.X, a.Z, a.TX, a.TZ)
		step := AgentSpeed * dt
		if t := g.task(a.TaskID); t != nil && a.State == "carry" {
			t.Payout *= 1 - CourierDecay*dt
		}
		if d > step {
			a.X += (a.TX - a.X) / d * step
			a.Z += (a.TZ - a.Z) / d * step
			continue
		}
		a.X, a.Z = a.TX, a.TZ
		g.arrive(a)
	}
}

func (g *Game) sendHome(a *Agent) {
	hq := g.Nodes[g.Players[a.Owner].HQ]
	a.State, a.TX, a.TZ = "home", hq.X, hq.Z
}

func (g *Game) arrive(a *Agent) {
	t := g.task(a.TaskID)
	switch a.State {
	case "home":
		a.State, a.TaskID = "idle", 0
		return
	case "out":
		if t == nil {
			g.sendHome(a)
			return
		}
		if t.Fake {
			p := g.Players[a.Owner]
			p.Lucidity = math.Max(0, p.Lucidity-6)
			g.event(a.Owner, "bad", "THERE WAS NOTHING AT %s. THERE WAS NEVER ANYTHING THERE.", g.Nodes[t.Node].Name)
			g.removeTask(t.ID)
			g.sendHome(a)
			return
		}
		a.State, a.Work = "work", t.Duration
	case "carry":
		if t != nil {
			g.Players[a.Owner].Clock += t.Payout
			g.event(a.Owner, "good", "DELIVERED TO %s: +%s.", g.Nodes[t.Target].Name, Fmt(t.Payout))
			g.removeTask(t.ID)
		}
		g.sendHome(a)
	}
}

func (g *Game) finishWork(a *Agent) {
	t := g.task(a.TaskID)
	if t == nil {
		g.sendHome(a)
		return
	}
	if t.Kind == "courier" {
		dst := g.Nodes[t.Target]
		a.State, a.TX, a.TZ = "carry", dst.X, dst.Z
		g.event(a.Owner, "info", "CAPSULE COLLECTED. IT IS LOSING VALUE IN TRANSIT.")
		return
	}
	g.resolve(a.Owner, t)
	g.removeTask(t.ID)
	g.sendHome(a)
}

func (g *Game) removeTask(id int) {
	for i, t := range g.Tasks {
		if t.ID == id {
			g.Tasks = append(g.Tasks[:i], g.Tasks[i+1:]...)
			return
		}
	}
}

// Fmt renders game-seconds as H:MM:SS for event text.
func Fmt(s float64) string {
	neg := ""
	if s < 0 {
		neg, s = "-", -s
	}
	t := int(s)
	return fmt.Sprintf("%s%d:%02d:%02d", neg, t/3600, t/60%60, t%60)
}
