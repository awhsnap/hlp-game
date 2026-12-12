package server

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	static := fstest.MapFS{"index.html": {Data: []byte("<!DOCTYPE html>ok")}}
	ts := httptest.NewServer(New(static))
	t.Cleanup(ts.Close)
	return ts
}

func post(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	res, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestSkirmishStreamAndCommand(t *testing.T) {
	ts := newTestServer(t)
	code, j := post(t, ts.URL+"/api/skirmish", `{"name":"<b>vex</b>","rivals":2}`)
	if code != 200 {
		t.Fatalf("skirmish: %d %v", code, j)
	}
	room, tok := j["room"].(string), j["token"].(string)

	res, err := http.Get(ts.URL + "/api/rooms/" + room + "/stream?token=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var sawInit bool
	var state map[string]any
	deadline := time.Now().Add(3 * time.Second)
	event := ""
	for sc.Scan() && time.Now().Before(deadline) {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			event = line[7:]
		} else if strings.HasPrefix(line, "data: ") {
			if event == "init" {
				sawInit = true
			} else if event == "state" {
				_ = json.Unmarshal([]byte(line[6:]), &state)
				break
			}
		}
	}
	if !sawInit || state == nil {
		t.Fatalf("stream: init=%v state=%v", sawInit, state != nil)
	}
	players := state["players"].([]any)
	if len(players) != 3 {
		t.Fatalf("want 3 players, got %d", len(players))
	}
	if name := players[0].(map[string]any)["name"]; name != "BVEXB" {
		t.Fatalf("callsign not sanitized: %v", name)
	}

	code, _ = post(t, ts.URL+"/api/rooms/"+room+"/command", `{"token":"`+tok+`","type":"send","from":0,"to":1,"frac":0.5}`)
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	code, _ = post(t, ts.URL+"/api/rooms/"+room+"/command", `{"token":"`+tok+`","type":"upgrade","node":15,"kind":"mint"}`)
	if code != http.StatusConflict {
		t.Fatalf("upgrading a rival city should conflict, got %d", code)
	}
	code, _ = post(t, ts.URL+"/api/rooms/"+room+"/command", `{"token":"nope","type":"stimulus"}`)
	if code != http.StatusForbidden {
		t.Fatalf("bad token: %d", code)
	}
	code, _ = post(t, ts.URL+"/api/rooms/"+room+"/join", `{"name":"x"}`)
	if code != http.StatusNotFound {
		t.Fatalf("joining a skirmish should 404, got %d", code)
	}
}

func TestGridWarLobby(t *testing.T) {
	ts := newTestServer(t)
	_, host := post(t, ts.URL+"/api/rooms", `{"name":"host"}`)
	room, htok := host["room"].(string), host["token"].(string)
	code, guest := post(t, ts.URL+"/api/rooms/"+strings.ToLower(room)+"/join", `{"name":"guest"}`)
	if code != 200 {
		t.Fatalf("join: %d %v", code, guest)
	}
	code, _ = post(t, ts.URL+"/api/rooms/"+room+"/command", `{"token":"`+guest["token"].(string)+`","type":"start"}`)
	if code != http.StatusConflict {
		t.Fatalf("guest start should be refused, got %d", code)
	}
	for _, cmd := range []string{"add_ai", "start"} {
		code, j := post(t, ts.URL+"/api/rooms/"+room+"/command", `{"token":"`+htok+`","type":"`+cmd+`"}`)
		if code != 200 {
			t.Fatalf("%s: %d %v", cmd, code, j)
		}
	}
	code, _ = post(t, ts.URL+"/api/rooms/"+room+"/join", `{"name":"late"}`)
	if code != http.StatusConflict {
		t.Fatalf("late join should conflict, got %d", code)
	}
}

func TestHealthAndStatic(t *testing.T) {
	ts := newTestServer(t)
	for _, p := range []string{"/healthz", "/"} {
		res, err := http.Get(ts.URL + p)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: %v %v", p, err, res)
		}
		res.Body.Close()
	}
}
