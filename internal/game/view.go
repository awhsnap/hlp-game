package game

import (
	"hash/fnv"
	"math"
)

// InitView is the static information a client needs once.
type InitView struct {
	You       int        `json:"you"`
	HQ        int        `json:"hq"`
	Zones     []Zone     `json:"zones"`
	Nodes     []NodeDef  `json:"nodes"`
	PhaseLen  float64    `json:"phaseLen"`
	Phases    int        `json:"phases"`
	MapBounds [4]float64 `json:"bounds"`
}

func (g *Game) Init(pid int) InitView {
	hq := 0
	if pid >= 0 && pid < len(g.Players) {
		hq = g.Players[pid].HQ
	}
	return InitView{You: pid, HQ: hq, Zones: Zones, Nodes: NodeDefs, PhaseLen: PhaseLen, Phases: PhaseCount,
		MapBounds: [4]float64{MapMinX, MapMaxX, MapMinZ, MapMaxZ}}
}

type YouView struct {
	Clock    float64 `json:"clock"`
	Drain    float64 `json:"drain"`
	Income   float64 `json:"income"`
	Lucidity float64 `json:"lucidity"`
	Debt     float64 `json:"debt"`
	Loans    int     `json:"loans"`
	MaxLoans int     `json:"maxLoans"`
	Agents   int     `json:"agentsIdle"`
	Alive    bool    `json:"alive"`
	HQ       int     `json:"hq"`
}

type PlayerView struct {
	ID    int     `json:"id"`
	Name  string  `json:"name"`
	Color string  `json:"color"`
	AI    bool    `json:"ai"`
	Alive bool    `json:"alive"`
	Clock float64 `json:"clock"` // rounded for rivals: intelligence is imperfect
	HQ    int     `json:"hq"`
	Nodes int     `json:"nodes"`
}

type NodeView struct {
	ID      int     `json:"id"`
	Owner   int     `json:"owner"`
	Reserve float64 `json:"reserve"`
	Max     float64 `json:"max"`
	Ghost   bool    `json:"ghost"`
	Frozen  bool    `json:"frozen"`
}

type TaskView struct {
	ID        int     `json:"id"`
	Kind      string  `json:"kind"`
	Node      int     `json:"node"`
	Target    int     `json:"target"`
	Cost      float64 `json:"cost"`
	Payout    float64 `json:"payout"`
	Duration  float64 `json:"duration"`
	Lucidity  float64 `json:"lucidity"`
	ExpiresIn float64 `json:"expiresIn"`
	ClaimedBy int     `json:"claimedBy"`
}

type AgentView struct {
	ID    int     `json:"id"`
	Owner int     `json:"owner"`
	X     float64 `json:"x"`
	Z     float64 `json:"z"`
	TX    float64 `json:"tx"`
	TZ    float64 `json:"tz"`
	State string  `json:"state"`
	Task  int     `json:"task"`
}

type View struct {
	Status    Status       `json:"status"`
	Now       float64      `json:"now"`
	Phase     int          `json:"phase"`
	PhaseLeft float64      `json:"phaseLeft"`
	Broadcast string       `json:"broadcast"`
	Winner    int          `json:"winner"`
	You       YouView      `json:"you"`
	Players   []PlayerView `json:"players"`
	Nodes     []NodeView   `json:"nodes"`
	Tasks     []TaskView   `json:"tasks"`
	Agents    []AgentView  `json:"agents"`
	Events    []Event      `json:"events"`
}

func hash(parts ...int) uint32 {
	h := fnv.New32a()
	for _, p := range parts {
		h.Write([]byte{byte(p), byte(p >> 8), byte(p >> 16), byte(p >> 24)})
	}
	return h.Sum32()
}

// View builds what one player is allowed to see. Low lucidity makes the
// interface lie: phantom agents appear and node ownership is misreported.
func (g *Game) View(pid int) View {
	v := View{Status: g.Status, Now: g.Now, Phase: g.Phase, Broadcast: g.Broadcast, Winner: g.Winner,
		Players: []PlayerView{}, Nodes: []NodeView{}, Tasks: []TaskView{}, Agents: []AgentView{}, Events: []Event{}}
	v.PhaseLeft = math.Max(0, float64(g.Phase+1)*PhaseLen-g.Now)
	if g.Status == StatusLobby {
		v.PhaseLeft = PhaseLen
	}

	var me *Player
	if pid >= 0 && pid < len(g.Players) {
		me = g.Players[pid]
		idle := 0
		for _, a := range g.Agents {
			if a.Owner == pid && a.State == "idle" {
				idle++
			}
		}
		drain := 0.0
		if g.Status == StatusRunning && me.Alive {
			drain = g.DrainRate(me)
		}
		v.You = YouView{Clock: me.Clock, Drain: drain, Income: g.IncomeRate(me), Lucidity: me.Lucidity,
			Debt: me.Debt, Loans: me.Loans, MaxLoans: MaxLoans, Agents: idle, Alive: me.Alive, HQ: me.HQ}
		v.Events = append(v.Events, me.events...)
	}
	lucid := 100.0
	if me != nil {
		lucid = me.Lucidity
	}
	window := int(g.Now / 5)

	for _, p := range g.Players {
		owned := 0
		for _, n := range g.Nodes {
			if n.Owner == p.ID {
				owned++
			}
		}
		clock := p.Clock
		if p.ID != pid {
			clock = math.Round(clock/600) * 600
		}
		v.Players = append(v.Players, PlayerView{ID: p.ID, Name: p.Name, Color: p.Color, AI: p.IsAI,
			Alive: p.Alive, Clock: clock, HQ: p.HQ, Nodes: owned})
	}

	for _, n := range g.Nodes {
		owner := n.Owner
		if lucid < PhantomLucidity && len(g.Players) > 1 && !g.isHQ(n.ID) && hash(n.ID, window, pid)%7 == 0 {
			owner = int(hash(n.ID, window) % uint32(len(g.Players)))
		}
		v.Nodes = append(v.Nodes, NodeView{ID: n.ID, Owner: owner, Reserve: n.Reserve, Max: n.MaxReserve,
			Ghost: n.Ghost, Frozen: g.Now < n.FrozenUntil})
	}

	for _, t := range g.Tasks {
		if t.Private >= 0 && t.Private != pid {
			continue
		}
		v.Tasks = append(v.Tasks, TaskView{ID: t.ID, Kind: t.Kind, Node: t.Node, Target: t.Target,
			Cost: t.Cost, Payout: t.Payout, Duration: t.Duration, Lucidity: t.Lucidity,
			ExpiresIn: math.Max(0, t.Expires-g.Now), ClaimedBy: t.ClaimedBy})
	}

	for _, a := range g.Agents {
		if a.State == "idle" {
			continue
		}
		av := AgentView{ID: a.ID, Owner: a.Owner, X: a.X, Z: a.Z, TX: a.TX, TZ: a.TZ, State: a.State}
		if a.Owner == pid {
			av.Task = a.TaskID
		}
		v.Agents = append(v.Agents, av)
	}
	if lucid < PhantomLucidity && len(g.Players) > 1 {
		for i := 0; i < 3; i++ {
			ang := g.Now*0.15 + float64(i)*2.1
			owner := (pid + 1 + i) % len(g.Players)
			v.Agents = append(v.Agents, AgentView{ID: -1 - i, Owner: owner,
				X: math.Cos(ang) * (20 + float64(i)*12), Z: math.Sin(ang*1.3) * 18,
				TX: math.Cos(ang+0.3) * 30, TZ: math.Sin(ang+0.3) * 18, State: "out"})
		}
	}
	return v
}
