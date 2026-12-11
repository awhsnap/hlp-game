package game

import "math"

// Zone is a vertical band of the map. Tasks in faster zones cost more and
// pay more ("Drain" is the zone's stake and payout multiplier).
type Zone struct {
	ID    int     `json:"id"`
	Name  string  `json:"name"`
	Drain float64 `json:"drain"`
	MinX  float64 `json:"minX"`
	MaxX  float64 `json:"maxX"`
}

// NodeKind distinguishes ordinary cities from Time Banks.
type NodeKind string

const (
	KindCity NodeKind = "city"
	KindBank NodeKind = "bank"
)

// NodeDef is the static description of a map node.
type NodeDef struct {
	ID   int      `json:"id"`
	Name string   `json:"name"`
	X    float64  `json:"x"`
	Z    float64  `json:"z"`
	Kind NodeKind `json:"kind"`
	Zone int      `json:"zone"`
}

// Map extents (world units). X runs west to east, Z north to south.
const (
	MapMinX = -60.0
	MapMaxX = 60.0
	MapMinZ = -30.0
	MapMaxZ = 30.0
)

var Zones = []Zone{
	{0, "AURORA", 0.80, -60, -40},
	{1, "VESPER", 0.90, -40, -20},
	{2, "MERIDIAN", 1.00, -20, 0},
	{3, "NOCTURNE", 1.15, 0, 20},
	{4, "ECHO", 1.30, 20, 40},
	{5, "TERMINUS", 1.50, 40, 60},
}

func zoneOf(x float64) int {
	z := int(math.Floor((x - MapMinX) / 20))
	if z < 0 {
		z = 0
	}
	if z >= len(Zones) {
		z = len(Zones) - 1
	}
	return z
}

func node(id int, name string, x, z float64, kind NodeKind) NodeDef {
	return NodeDef{ID: id, Name: name, X: x, Z: z, Kind: kind, Zone: zoneOf(x)}
}

// NodeDefs is the fixed prototype map.
var NodeDefs = []NodeDef{
	node(0, "HALDANE", -52, -14, KindCity),
	node(1, "LISK", -44, 4, KindCity),
	node(2, "CORVO", -50, 18, KindCity),
	node(3, "ASTER BANK", -34, -8, KindBank),
	node(4, "PENUMBRA", -30, 14, KindCity),
	node(5, "MERCER", -14, -18, KindCity),
	node(6, "CENTRAL RESERVE", -4, -2, KindBank),
	node(7, "OBOL", 4, 14, KindCity),
	node(8, "SALTMARSH", -16, 8, KindCity),
	node(9, "KESTREL", 12, -16, KindCity),
	node(10, "VIGIL", 16, 2, KindCity),
	node(11, "ROOK", 27, -18, KindCity),
	node(12, "SABLE", 33, 0, KindCity),
	node(13, "CALYX", 29, 19, KindCity),
	node(14, "TERMINUS VAULT", 45, -6, KindBank),
	node(15, "NINEFOLD", 52, 12, KindCity),
	node(16, "DROSS", 55, -21, KindCity),
	node(17, "TALLOW", -24, -22, KindCity),
}

// HQs lists headquarters node IDs in the order players are seated.
var HQs = []int{0, 15, 7, 11}

func dist(ax, az, bx, bz float64) float64 {
	return math.Hypot(ax-bx, az-bz)
}
