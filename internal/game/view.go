package game

import (
	"hash/fnv"
	"math"
)

// InitView is the static information a client needs once.
type InitView struct {
	You         int               `json:"you"`
	HQ          int               `json:"hq"`
	Zones       []Zone            `json:"zones"`
	Nodes       []NodeDef         `json:"nodes"`
	PhaseLen    float64           `json:"phaseLen"`
	Phases      int               `json:"phases"`
	Bounds      [4]float64        `json:"bounds"`
	UpgradeCost []float64         `json:"upgradeCost"`
	MaxTier     int               `json:"maxTier"`
	RouteCost   float64           `json:"routeCost"`
	RouteRange  float64           `json:"routeRange"`
	MaxRoutes   int               `json:"maxRoutes"`
	Stimulus    float64           `json:"stimulus"`
	Upgrades    map[string]string `json:"upgrades"`
}

func (g *Game) Init(pid int) InitView {
	hq := 0
	if pid >= 0 && pid < len(g.Players) {
		hq = g.Players[pid].HQ
	}
	return InitView{You: pid, HQ: hq, Zones: Zones, Nodes: NodeDefs, PhaseLen: PhaseLen, Phases: PhaseCount,
		Bounds: [4]float64{MapMinX, MapMaxX, MapMinZ, MapMaxZ}, UpgradeCost: UpgradeCost[:], MaxTier: MaxTier,
		RouteCost: RouteCost, RouteRange: RouteRange, MaxRoutes: MaxRoutesPerNode, Stimulus: StimulusAmount,
		Upgrades: map[string]string{
			"mint":    "+50% production per tier",
			"bulwark": "hostile streams shrink 15% per tier",
			"relay":   "streams from here fly faster and rot slower",
		}}
}

type YouView struct {
	Lucidity    float64 `json:"lucidity"`
	Debt        float64 `json:"debt"`
	Stimulus    int     `json:"stimulus"`
	MaxStimulus int     `json:"maxStimulus"`
	Alive       bool    `json:"alive"`
	Total       float64 `json:"total"`
	Rate        float64 `json:"rate"`
	Nodes       int     `json:"nodes"`
}

type PlayerView struct {
	ID    int     `json:"id"`
	Name  string  `json:"name"`
	Color string  `json:"color"`
	AI    bool    `json:"ai"`
	Alive bool    `json:"alive"`
	Total float64 `json:"total"`
	HQ    int     `json:"hq"`
	Nodes int     `json:"nodes"`
}

type NodeView struct {
	ID      int     `json:"id"`
	Owner   int     `json:"owner"`
	Time    float64 `json:"time"`
	Cap     float64 `json:"cap"`
	Rate    float64 `json:"rate"`
	Mint    int     `json:"mint"`
	Bulwark int     `json:"bulwark"`
	Relay   int     `json:"relay"`
	Routes  int     `json:"routes"`
}

type FleetView struct {
	ID       int     `json:"id"`
	Owner    int     `json:"owner"`
	From     int     `json:"from"`
	To       int     `json:"to"`
	Progress float64 `json:"p"`
	Speed    float64 `json:"v"` // progress per second, for smooth client motion
	Amount   float64 `json:"amount"`
}

type RouteView struct {
	ID    int `json:"id"`
	Owner int `json:"owner"`
	A     int `json:"a"`
	B     int `json:"b"`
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
	Fleets    []FleetView  `json:"fleets"`
	Routes    []RouteView  `json:"routes"`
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
// terminal lie: below 45 rival and neutral pools are misreported; below 25
// ownership flickers and phantom streams head for your cities.
func (g *Game) View(pid int) View {
	v := View{Status: g.Status, Now: g.Now, Phase: g.Phase, Broadcast: g.Broadcast, Winner: g.Winner,
		Players: []PlayerView{}, Nodes: []NodeView{}, Fleets: []FleetView{}, Routes: []RouteView{}, Events: []Event{}}
	v.PhaseLeft = math.Max(0, float64(g.Phase+1)*PhaseLen-g.Now)
	if g.Status == StatusLobby {
		v.PhaseLeft = PhaseLen
	}

	lucid := 100.0
	if pid >= 0 && pid < len(g.Players) {
		me := g.Players[pid]
		lucid = me.Lucidity
		v.You = YouView{Lucidity: me.Lucidity, Debt: me.Debt, Stimulus: me.Stimulus, MaxStimulus: MaxStimulus,
			Alive: me.Alive, Total: g.Total(pid)}
		for _, n := range g.Nodes {
			if n.Owner == pid {
				v.You.Nodes++
				if n.Time < n.Cap() {
					v.You.Rate += g.Rate(n)
				}
			}
		}
		v.Events = append(v.Events, me.events...)
	}
	window := int(g.Now / 3)

	for _, p := range g.Players {
		owned := 0
		for _, n := range g.Nodes {
			if n.Owner == p.ID {
				owned++
			}
		}
		total := g.Total(p.ID)
		if p.ID != pid {
			total = math.Round(total/10) * 10
		}
		v.Players = append(v.Players, PlayerView{ID: p.ID, Name: p.Name, Color: p.Color, AI: p.IsAI,
			Alive: p.Alive, Total: total, HQ: p.HQ, Nodes: owned})
	}

	for _, n := range g.Nodes {
		nv := NodeView{ID: n.ID, Owner: n.Owner, Time: n.Time, Cap: n.Cap(), Rate: g.Rate(n),
			Mint: n.Mint, Bulwark: n.Bulwark, Relay: n.Relay, Routes: g.routesAt(n.ID)}
		if n.Owner != pid && lucid < LieLucidity {
			// the lower your lucidity, the wilder the misreport
			spread := (LieLucidity - lucid) / LieLucidity * 0.7
			r := float64(hash(n.ID, window, pid)%1000)/1000*2 - 1
			nv.Time = math.Max(1, n.Time*(1+r*spread))
		}
		if lucid < PhantomLucidity && n.Owner != pid && len(g.Players) > 1 && hash(n.ID, window/2, pid)%6 == 0 {
			nv.Owner = int(hash(n.ID, window) % uint32(len(g.Players)))
		}
		v.Nodes = append(v.Nodes, nv)
	}

	for _, f := range g.Fleets {
		v.Fleets = append(v.Fleets, FleetView{ID: f.ID, Owner: f.Owner, From: f.From, To: f.To,
			Progress: f.Progress, Speed: f.Speed / f.Dist, Amount: f.Amount})
	}
	if lucid < PhantomLucidity && pid >= 0 && len(g.Players) > 1 {
		// phantom streams aimed at your own cities
		var targets []int
		for _, n := range g.Nodes {
			if n.Owner == pid {
				targets = append(targets, n.ID)
			}
		}
		for i := 0; i < 2 && len(targets) > 0; i++ {
			cycle := int(g.Now/8) + i*7
			to := targets[int(hash(cycle, pid)%uint32(len(targets)))]
			from := int(hash(cycle, pid, 3) % uint32(len(g.Nodes)))
			if from == to {
				continue
			}
			owner := (pid + 1 + i) % len(g.Players)
			d := dist(g.Nodes[from].X, g.Nodes[from].Z, g.Nodes[to].X, g.Nodes[to].Z)
			v.Fleets = append(v.Fleets, FleetView{ID: -1 - i, Owner: owner, From: from, To: to,
				Progress: math.Mod(g.Now, 8) / 8, Speed: 1.0 / 8, Amount: math.Round(20 + d)})
		}
	}

	for _, r := range g.Routes {
		v.Routes = append(v.Routes, RouteView{ID: r.ID, Owner: r.Owner, A: r.A, B: r.B})
	}
	return v
}
