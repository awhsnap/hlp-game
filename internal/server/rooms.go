package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math/big"
	"sync"
	"time"

	"github.com/awhsnap/hlp-game/internal/game"
)

const (
	tickInterval  = 100 * time.Millisecond
	idleTimeout   = 2 * time.Minute
	overRetention = 5 * time.Minute
	maxRooms      = 200
)

// Room wraps one match. All access to the game goes through the room's lock.
type Room struct {
	mu       sync.Mutex
	Code     string
	Game     *game.Game
	Host     int
	Solo     bool
	tokens   map[string]int
	subs     int
	lastSeen time.Time
	overAt   time.Time
	stop     chan struct{}
}

type Hub struct {
	mu    sync.Mutex
	rooms map[string]*Room
}

func NewHub() *Hub {
	h := &Hub{rooms: map[string]*Room{}}
	go h.reap()
	return h
}

const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func randomCode() string {
	b := make([]byte, 5)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(codeAlphabet))))
		b[i] = codeAlphabet[n.Int64()]
	}
	return string(b)
}

func randomToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (h *Hub) Create(solo bool) (*Room, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.rooms) >= maxRooms {
		return nil, errors.New("the grid is at capacity, try again shortly")
	}
	code := randomCode()
	for h.rooms[code] != nil {
		code = randomCode()
	}
	seed, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	r := &Room{Code: code, Game: game.New(seed.Int64()), Solo: solo, tokens: map[string]int{},
		lastSeen: time.Now(), stop: make(chan struct{})}
	h.rooms[code] = r
	go r.run()
	return r, nil
}

func (h *Hub) Get(code string) *Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.rooms[code]
}

func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.rooms)
}

func (h *Hub) reap() {
	for range time.Tick(15 * time.Second) {
		h.mu.Lock()
		for code, r := range h.rooms {
			r.mu.Lock()
			idle := r.subs == 0 && time.Since(r.lastSeen) > idleTimeout
			expired := !r.overAt.IsZero() && time.Since(r.overAt) > overRetention
			r.mu.Unlock()
			if idle || expired {
				close(r.stop)
				delete(h.rooms, code)
			}
		}
		h.mu.Unlock()
	}
}

// Speed lets developers fast-forward matches (HLP_SPEED=4). Defaults to 1.
var Speed = 1.0

func (r *Room) run() {
	t := time.NewTicker(tickInterval)
	defer t.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-t.C:
			r.mu.Lock()
			r.Game.Tick(tickInterval.Seconds() * Speed)
			if r.Game.Status == game.StatusOver && r.overAt.IsZero() {
				r.overAt = time.Now()
			}
			r.mu.Unlock()
		}
	}
}

// Join seats a human and returns their secret token. Caller holds no lock.
func (r *Room) Join(name string) (string, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.Game.AddPlayer(name, false, "")
	if err != nil {
		return "", 0, err
	}
	tok := randomToken()
	r.tokens[tok] = p.ID
	r.lastSeen = time.Now()
	return tok, p.ID, nil
}

// AddAI seats the next unused computer rival.
func (r *Room) AddAI() error {
	used := map[string]bool{}
	for _, p := range r.Game.Players {
		used[p.Name] = true
	}
	for _, ai := range game.AIRoster {
		if !used[ai.Name] {
			_, err := r.Game.AddPlayer(ai.Name, true, ai.Personality)
			return err
		}
	}
	return errors.New("no rivals left to wake")
}

func (r *Room) player(token string) (int, bool) {
	pid, ok := r.tokens[token]
	return pid, ok
}
