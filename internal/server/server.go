// Package server exposes the game over HTTP: JSON commands in, a
// Server-Sent Events stream of per-player views out, and the static client.
package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/awhsnap/hlp-game/internal/game"
)

const streamInterval = 200 * time.Millisecond

type Server struct {
	hub *Hub
	mux *http.ServeMux
}

func New(static fs.FS) *Server {
	s := &Server{hub: NewHub(), mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "ok rooms=%d\n", s.hub.Count())
	})
	s.mux.HandleFunc("POST /api/skirmish", s.skirmish)
	s.mux.HandleFunc("POST /api/rooms", s.createRoom)
	s.mux.HandleFunc("POST /api/rooms/{code}/join", s.join)
	s.mux.HandleFunc("POST /api/rooms/{code}/command", s.command)
	s.mux.HandleFunc("GET /api/rooms/{code}/stream", s.stream)
	files := http.FileServerFS(static)
	s.mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".js") || strings.HasSuffix(r.URL.Path, ".css") || r.URL.Path == "/" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.mux.ServeHTTP(w, r)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decode(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 4096)
	return json.NewDecoder(r.Body).Decode(v)
}

// cleanName keeps callsigns short, printable and uppercase.
func cleanName(s string) string {
	var b strings.Builder
	for _, c := range strings.ToUpper(strings.TrimSpace(s)) {
		if b.Len() >= 16 {
			break
		}
		if unicode.IsLetter(c) || unicode.IsDigit(c) || c == ' ' || c == '-' || c == '_' || c == '.' {
			b.WriteRune(c)
		}
	}
	if out := strings.TrimSpace(b.String()); out != "" {
		return out
	}
	return "CITIZEN"
}

type joinReply struct {
	Room   string `json:"room"`
	Token  string `json:"token"`
	Player int    `json:"player"`
}

func (s *Server) skirmish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string `json:"name"`
		Rivals int    `json:"rivals"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	if req.Rivals < 1 || req.Rivals > game.MaxPlayers-1 {
		req.Rivals = 2
	}
	room, err := s.hub.Create(true)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	tok, pid, err := room.Join(cleanName(req.Name))
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	room.mu.Lock()
	for i := 0; i < req.Rivals; i++ {
		_ = room.AddAI()
	}
	err = room.Game.Start()
	room.mu.Unlock()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, joinReply{room.Code, tok, pid})
}

func (s *Server) createRoom(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	room, err := s.hub.Create(false)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	tok, pid, err := room.Join(cleanName(req.Name))
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	room.mu.Lock()
	room.Host = pid
	room.mu.Unlock()
	writeJSON(w, http.StatusOK, joinReply{room.Code, tok, pid})
}

func (s *Server) join(w http.ResponseWriter, r *http.Request) {
	room := s.hub.Get(strings.ToUpper(r.PathValue("code")))
	if room == nil || room.Solo {
		fail(w, http.StatusNotFound, "no grid with that code")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	tok, pid, err := room.Join(cleanName(req.Name))
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, joinReply{room.Code, tok, pid})
}

func (s *Server) command(w http.ResponseWriter, r *http.Request) {
	room := s.hub.Get(strings.ToUpper(r.PathValue("code")))
	if room == nil {
		fail(w, http.StatusNotFound, "grid not found")
		return
	}
	var req struct {
		Token string  `json:"token"`
		Type  string  `json:"type"`
		From  int     `json:"from"`
		To    int     `json:"to"`
		Frac  float64 `json:"frac"`
		Node  int     `json:"node"`
		Kind  string  `json:"kind"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	room.mu.Lock()
	defer room.mu.Unlock()
	pid, ok := room.player(req.Token)
	if !ok {
		fail(w, http.StatusForbidden, "unknown controller")
		return
	}
	room.lastSeen = time.Now()
	g := room.Game
	var err error
	switch req.Type {
	case "send":
		err = g.Send(pid, req.From, req.To, req.Frac)
	case "upgrade":
		err = g.Upgrade(pid, req.Node, req.Kind)
	case "route":
		err = g.Link(pid, req.From, req.To)
	case "stimulus":
		err = g.TakeStimulus(pid)
	case "repay":
		err = g.Repay(pid)
	case "add_ai", "start":
		if pid != room.Host || room.Solo {
			err = fmt.Errorf("only the host can do that")
		} else if req.Type == "add_ai" {
			if g.Status != game.StatusLobby {
				err = fmt.Errorf("match already started")
			} else {
				err = room.AddAI()
			}
		} else {
			err = g.Start()
		}
	default:
		err = fmt.Errorf("unknown command")
	}
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type roomInfo struct {
	Code string `json:"code"`
	Host bool   `json:"host"`
	Solo bool   `json:"solo"`
}

type stateMsg struct {
	Room roomInfo `json:"room"`
	game.View
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	room := s.hub.Get(strings.ToUpper(r.PathValue("code")))
	if room == nil {
		fail(w, http.StatusNotFound, "grid not found")
		return
	}
	room.mu.Lock()
	pid, ok := room.player(r.URL.Query().Get("token"))
	if !ok {
		room.mu.Unlock()
		fail(w, http.StatusForbidden, "unknown controller")
		return
	}
	room.subs++
	init := room.Game.Init(pid)
	room.mu.Unlock()
	defer func() {
		room.mu.Lock()
		room.subs--
		room.lastSeen = time.Now()
		room.mu.Unlock()
	}()

	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")

	send := func(event string, v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			log.Printf("marshal %s: %v", event, err)
			return false
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !send("init", init) {
		return
	}
	t := time.NewTicker(streamInterval)
	defer t.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-room.stop:
			return
		case <-t.C:
			room.mu.Lock()
			msg := stateMsg{Room: roomInfo{room.Code, pid == room.Host, room.Solo}, View: room.Game.View(pid)}
			room.mu.Unlock()
			if !send("state", msg) {
				return
			}
		}
	}
}
