package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// The server's spawn points: the runner in the centre and the hunter at
// x = -450 (internal/ghosttag DefaultConfig). The bench never assumes them;
// the tests use them as the cases that matter.
var (
	runnerSpawn = [2]float64{0, 0}
	hunterSpawn = [2]float64{-450, 0}
)

func TestGhostDir(t *testing.T) {
	cases := []struct {
		x0, y0, dx, dy float64
	}{
		{0, 0, 0, 1},    // from the centre: along +y
		{-450, 0, 1, 0}, // towards the centre
		{225, 0, -1, 0}, // the old runner spawn
		{300, -400, -0.6, 0.8},
	}
	for _, c := range cases {
		dx, dy := ghostDir(c.x0, c.y0)
		if math.Abs(dx-c.dx) > 1e-12 || math.Abs(dy-c.dy) > 1e-12 {
			t.Errorf("ghostDir(%g, %g) = (%g, %g), want (%g, %g)", c.x0, c.y0, dx, dy, c.dx, c.dy)
		}
	}
}

func TestGhostIndex(t *testing.T) {
	const n = 550
	cases := []struct {
		name   string
		x, y   float64
		x0, y0 float64
		want   int
		ok     bool
	}{
		{"centre: spawn is message 0", 0, 0, 0, 0, 0, true},
		{"centre: grid point", 0, 137.5, 0, 0, 275, true},
		{"centre: last message", 0, 274.5, 0, 0, 549, true},
		{"centre: rounded on the wire, within 0.01", 0, 137.504, 0, 0, 275, true},
		{"centre: exactly 0.01 off is still the grid", 0, 137.49, 0, 0, 275, true},
		{"centre: y off the grid", 0, 137.52, 0, 0, 0, false},
		{"centre: y half way between", 0, 137.75, 0, 0, 0, false},
		{"centre: x moved", -0.02, 137.5, 0, 0, 0, false},
		{"centre: beyond the last index", 0, 275, 0, 0, 0, false},
		{"centre: behind the spawn", 0, -0.5, 0, 0, 0, false},
		{"hunter: spawn is message 0", -450, 0, -450, 0, 0, true},
		{"hunter: grid point, towards the centre", -312.5, 0, -450, 0, 275, true},
		{"hunter: last message", -175.5, 0, -450, 0, 549, true},
		{"hunter: rounded on the wire", -312.496, 0.004, -450, 0, 275, true},
		{"hunter: x off the grid", -312.48, 0, -450, 0, 0, false},
		{"hunter: y moved", -312.5, 0.02, -450, 0, 0, false},
		{"hunter: the +y path is not its path", -450, 137.5, -450, 0, 0, false},
		{"hunter: behind the spawn", -450.5, 0, -450, 0, 0, false},
		{"hunter: beyond the last index", -175, 0, -450, 0, 0, false},
		{"off the axis", 300 - 0.6*137.5, -400 + 0.8*137.5, 300, -400, 275, true},
		{"NaN y", 0, math.NaN(), 0, 0, 0, false},
		{"NaN x", math.NaN(), 0, -450, 0, 0, false},
	}
	for _, c := range cases {
		k, ok := ghostIndex(c.x, c.y, c.x0, c.y0, n)
		if ok != c.ok || (ok && k != c.want) {
			t.Errorf("%s: ghostIndex(%g, %g) = %d, %v; want %d, %v", c.name, c.x, c.y, k, ok, c.want, c.ok)
		}
	}
	// Every message the sender can send maps back to itself, from either
	// spawn point and from an old one.
	for _, sp := range [][2]float64{runnerSpawn, hunterSpawn, {225, 0}, {-225, 0}} {
		for k := 0; k < n; k++ {
			x, y := ghostPoint(sp[0], sp[1], k)
			if got, ok := ghostIndex(x, y, sp[0], sp[1], n); !ok || got != k {
				t.Fatalf("spawn %v: message %d maps to %d, %v", sp, k, got, ok)
			}
		}
	}
}

func TestGhostReceiverClipped(t *testing.T) {
	const room, from = "room-g", "sender-g"
	g := newGhostReceiver(room, from, 6, 1, -450, 0) // the hunter's spawn: moves along +x
	for k := 0; k < 4; k++ {                         // 0..3 sent, 4 and 5 not
		g.sentAt[k].Store(int64(100 * (k + 1)))
	}
	pos := func(from string, x, y float64) gameData {
		return gameData{T: "pos", From: from, X: x, Y: y}
	}
	g.record(room, pos(from, -450, 0), 130)     // 0: warm-up
	g.record(room, pos(from, -449.5, 0), 250)   // 1: 50
	g.record(room, pos(from, -449, 0), 310)     // 2: 10
	g.record(room, pos(from, -448.7, 0), 999)   // off the grid: clipped
	g.record(room, pos(from, -448.5, 0.5), 999) // y corrected: clipped
	g.record(room, pos(from, -448, 0), 999)     // 4 was never sent: clipped
	g.record(room, pos(from, -447, 0), 999)     // out of range: clipped
	g.record(room, pos("someone", -448.5, 0), 999)
	g.record("other-room", pos(from, -448.5, 0), 999)
	missing, err := decodeGame([]byte(`{"t":"pos","from":"sender-g","x":-450}`))
	if err != nil {
		t.Fatal(err)
	}
	g.record(room, missing, 999)              // no y: clipped, never index 0
	g.record(room, pos(from, -448.5, 0), 420) // 3: 20

	if got := g.clippedCount(); got != 5 {
		t.Errorf("clipped = %d, want 5", got)
	}
	res := g.result(1, 4)
	if !slices.Equal(res.samples, []time.Duration{50, 10, 20}) || res.lost != 0 || res.foreign != 2 {
		t.Errorf("result = %+v", res)
	}
}

func TestCheckGhostSchedule(t *testing.T) {
	// The brief's numbers: 550 messages at 40 ms from the lead-in.
	if err := checkGhostSchedule(leadIn+20*time.Millisecond, 550, 40*time.Millisecond); err != nil {
		t.Errorf("550 x 40ms: %v", err)
	}
	// The last message exactly at the limit is allowed, a nanosecond later is not.
	limit := ghostShrinkStart - ghostShrinkMargin
	if err := checkGhostSchedule(limit-99*time.Second/10, 100, 100*time.Millisecond); err != nil {
		t.Errorf("at the limit: %v", err)
	}
	if err := checkGhostSchedule(limit-99*time.Second/10+1, 100, 100*time.Millisecond); err == nil {
		t.Error("past the limit by 1ns: no error")
	}
	// What parseFlags gets: the defaults fit, 719 x 40ms does not, and an
	// interval that fits time but not the arena is refused too.
	cfg := &config{mode: modeGhost, api: "http://localhost:8080", ws: "ws://127.0.0.1:8084", samples: 550, interval: 40 * time.Millisecond}
	if err := checkGhostFlags(cfg); err != nil {
		t.Errorf("defaults: %v", err)
	}
	cfg.samples = 718
	if err := checkGhostFlags(cfg); err != nil {
		t.Errorf("718 x 40ms: %v", err)
	}
	cfg.samples = 719
	if err := checkGhostFlags(cfg); err == nil || !strings.Contains(err.Error(), "-samples 719") {
		t.Errorf("719 x 40ms: %v", err)
	}
	cfg.samples, cfg.interval = 1000, 20*time.Millisecond
	if err := checkGhostFlags(cfg); err == nil || !strings.Contains(err.Error(), "arena radius") {
		t.Errorf("1000 x 20ms (out of the arena): %v", err)
	}
}

func TestCheckGhostArena(t *testing.T) {
	r, h := runnerSpawn, hunterSpawn
	// The default run fits from either spawn point, the other player on
	// theirs. Along +y, as the bench moved before, the hunter's path would
	// end hypot(450, 274.5) = 527.1 from the centre.
	if err := checkGhostArena(r[0], r[1], h[0], h[1], 500, 550); err != nil {
		t.Errorf("runner, 550: %v", err)
	}
	if err := checkGhostArena(h[0], h[1], r[0], r[1], 500, 550); err != nil {
		t.Errorf("hunter, 550: %v", err)
	}
	// From the centre the path may be 499 units long: 999 messages end at
	// y = 499, 1000 at 499.5.
	if err := checkGhostArena(r[0], r[1], h[0], h[1], 500, 999); err != nil {
		t.Errorf("runner, 999: %v", err)
	}
	if err := checkGhostArena(r[0], r[1], h[0], h[1], 500, 1000); err == nil || !strings.Contains(err.Error(), "arena radius") {
		t.Errorf("runner, 1000: %v", err)
	}
	// From the hunter's point the path heads for the runner standing in the
	// centre: 828 messages end at x = -36.5, 829 at -36, within capture.
	if err := checkGhostArena(h[0], h[1], r[0], r[1], 500, 828); err != nil {
		t.Errorf("hunter, 828: %v", err)
	}
	if err := checkGhostArena(h[0], h[1], r[0], r[1], 500, 829); err == nil || !strings.Contains(err.Error(), "capture") {
		t.Errorf("hunter, 829: %v", err)
	}
	// A path that passes the other player within capture distance on the
	// way, not at its end.
	if err := checkGhostArena(r[0], r[1], 20, 100, 500, 550); err == nil || !strings.Contains(err.Error(), "capture") {
		t.Errorf("near the other player: %v", err)
	}
	// The same player off the end of the path is far enough.
	if err := checkGhostArena(r[0], r[1], 0, 320, 500, 550); err != nil {
		t.Errorf("beyond the end of the path: %v", err)
	}
	// A spawn the arena has already shrunk past is refused, although the
	// path ends inside (at x = -350.5).
	if err := checkGhostArena(h[0], h[1], r[0], r[1], 400, 200); err == nil || !strings.Contains(err.Error(), "arena radius") {
		t.Errorf("spawn outside the radius: %v", err)
	}
}

func TestCheckGhostPathLength(t *testing.T) {
	if err := checkGhostPathLength(500, 550); err != nil {
		t.Errorf("550: %v", err)
	}
	if err := checkGhostPathLength(500, 999); err != nil {
		t.Errorf("999 (499 units): %v", err)
	}
	if err := checkGhostPathLength(500, 1000); err == nil || !strings.Contains(err.Error(), "arena radius") {
		t.Errorf("1000 (499.5 units): %v", err)
	}
}

func TestIsBotRoom(t *testing.T) {
	ours := map[string]*player{"a": {}, "b": {}}
	cases := []struct {
		players []string
		want    bool
	}{
		{[]string{"a"}, true},
		{[]string{"a", "b"}, false},
		{[]string{"a", "stranger"}, false},
		{[]string{"stranger"}, false},
		{nil, false},
	}
	for _, c := range cases {
		if got := isBotRoom(c.players, ours); got != c.want {
			t.Errorf("isBotRoom(%v) = %v, want %v", c.players, got, c.want)
		}
	}
}

func TestGhostModeIsLocalOnly(t *testing.T) {
	for _, u := range []string{"http://localhost:8080", "ws://127.0.0.1:8084", "http://[::1]:8084/metrics"} {
		if !isLocalURL(u) {
			t.Errorf("%s should be local", u)
		}
	}
	cfg := &config{mode: modeGhost, api: "https://api.gamemesh.app", ws: "wss://api.gamemesh.app", samples: 550, interval: 40 * time.Millisecond}
	if err := checkGhostFlags(cfg); err == nil || !strings.Contains(err.Error(), "local stack only") {
		t.Errorf("production target: %v", err)
	}
	cfg.api, cfg.ws, cfg.metrics = "http://localhost:8080", "ws://localhost:8084", "http://10.0.0.5:8084/metrics"
	if err := checkGhostFlags(cfg); err == nil {
		t.Error("non-local -metrics: no error")
	}
}

// TestJoinGhostQueue checks the body sent and that a reply without the
// unranked confirmation is refused.
func TestJoinGhostQueue(t *testing.T) {
	var body string
	reply := `{"status":"queued","rank":7,"mode":"ghosttag","unranked":true}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	a := newAPIClient(srv.URL, 1000)
	p := &player{token: "tok"}
	if err := a.joinGhostQueue(context.Background(), p, 7); err != nil {
		t.Fatal(err)
	}
	if want := `{"rank":7,"mode":"ghosttag","unranked":true}`; body != want {
		t.Errorf("body = %s, want %s", body, want)
	}
	for _, r := range []string{`{"status":"queued","rank":7}`, `{"status":"queued","rank":7,"mode":"ghosttag","unranked":false}`} {
		reply = r
		if err := a.joinGhostQueue(context.Background(), p, 7); !errors.Is(err, errNotUnranked) {
			t.Errorf("reply %s: err = %v, want errNotUnranked", r, err)
		}
	}
}

// TestGhostSenderMessages checks what the sender writes: the inbound pos of
// section 6, seq increasing, on the grid, with the send time stored first.
func TestGhostSenderMessages(t *testing.T) {
	got := make(chan []byte, 8)
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		for {
			_, b, err := c.ReadMessage()
			if err != nil {
				return
			}
			got <- b
		}
	}))
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()

	for _, sp := range [][2]float64{runnerSpawn, hunterSpawn} {
		p := &pair{room: "r1", sender: &player{conn: &wsConn{ws: ws}}}
		p.ghost = newGhostReceiver("r1", "s", 3, 0, sp[0], sp[1])
		runGhostSender(context.Background(), p, &config{samples: 3, interval: time.Millisecond}, mono())
		if p.sent != 3 || p.sendErr != nil {
			t.Fatalf("spawn %v: sent %d, err %v", sp, p.sent, p.sendErr)
		}
		checkGhostSent(t, got, p, sp)
	}
}

// checkGhostSent reads the three messages p's sender wrote from spawn sp.
func checkGhostSent(t *testing.T, got chan []byte, p *pair, sp [2]float64) {
	t.Helper()
	for k := 0; k < 3; k++ {
		var m struct {
			Action string `json:"action"`
			Room   string `json:"room"`
			Data   struct {
				T   string `json:"t"`
				Seq *int   `json:"seq"`
				Cts *int64 `json:"cts"`
			} `json:"data"`
		}
		b := <-got
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("message %d: %v: %s", k, err, b)
		}
		var raw struct {
			Data map[string]any `json:"data"`
		}
		_ = json.Unmarshal(b, &raw)
		if m.Action != "relay" || m.Room != "r1" || m.Data.T != "pos" || m.Data.Seq == nil || *m.Data.Seq != k || m.Data.Cts == nil {
			t.Errorf("message %d: %s", k, b)
		}
		x, y := ghostPoint(sp[0], sp[1], k)
		if raw.Data["x"] != x || raw.Data["y"] != y || raw.Data["vx"] != 0.0 || raw.Data["vy"] != 0.0 {
			t.Errorf("spawn %v, message %d position: %s", sp, k, b)
		}
		if p.ghost.sentAt[k].Load() == 0 {
			t.Errorf("message %d: send time not stored", k)
		}
	}
}

// TestGhostScrapeAndReport: in ghosttag mode the stage table comes from the
// validated rooms' histogram, not the relay's, and the report says so.
func TestGhostScrapeAndReport(t *testing.T) {
	text := func(game, relay int) string {
		return strings.NewReplacer("G", strconv.Itoa(game), "R", strconv.Itoa(relay)).Replace(`# TYPE gamemesh_ws_game_duration_seconds histogram
gamemesh_ws_game_duration_seconds_bucket{stage="total",le="0.001"} G
gamemesh_ws_game_duration_seconds_bucket{stage="total",le="+Inf"} G
gamemesh_ws_game_duration_seconds_sum{stage="total"} 0
gamemesh_ws_game_duration_seconds_count{stage="total"} G
# TYPE gamemesh_ws_relay_duration_seconds histogram
gamemesh_ws_relay_duration_seconds_bucket{stage="total",le="0.001"} R
gamemesh_ws_relay_duration_seconds_bucket{stage="total",le="+Inf"} R
gamemesh_ws_relay_duration_seconds_sum{stage="total"} 0
gamemesh_ws_relay_duration_seconds_count{stage="total"} R
`)
	}
	before, after := parseText(t, text(10, 1000)), parseText(t, text(510, 1003))
	r := compareScrapesFor(scrapeFor(modeGhost), "x", before, after)
	if r.Histogram != gameHistogram || len(r.Stages) != 1 || r.Stages[0].Count != 500 {
		t.Errorf("ghosttag scrape = %+v", r)
	}
	if rr := compareScrapesFor(scrapeFor(modeRelay), "x", before, after); rr.Histogram != relayHistogram || rr.Stages[0].Count != 3 {
		t.Errorf("relay scrape = %+v", rr)
	}

	rep := &report{Mode: modeGhost, Server: r, Ghost: &ghostReport{StepUnits: ghostStep}}
	var out strings.Builder
	if err := rep.print(&out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mode=ghosttag", "player -> validated room -> player", "clipped=0", "Server stages: " + gameHistogram} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
}
