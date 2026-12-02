package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/alpnuhoglu/gamemesh/pkg/auth"
	"github.com/alpnuhoglu/gamemesh/pkg/config"
	"github.com/alpnuhoglu/gamemesh/pkg/middleware"
)

// echoUpstream records what the proxied request looked like on arrival.
type echo struct {
	Path   string `json:"path"`
	UserID string `json:"user_id"`
	ReqID  string `json:"request_id"`
	XFF    string `json:"x_forwarded_for"`
	RealIP string `json:"x_real_ip"`
	Host   string `json:"host"`
}

// newGatewayUnderTest runs the gateway engine in a real HTTP server:
// httputil.ReverseProxy needs a live ResponseWriter (httptest.ResponseRecorder
// does not implement CloseNotifier through gin).
func newGatewayUnderTest(t *testing.T, upstreamURL string) (*httptest.Server, *auth.TokenManager) {
	t.Helper()
	return newGatewayWithTrustedProxies(t, upstreamURL, nil)
}

// newGatewayWithTrustedProxies is newGatewayUnderTest with the TRUSTED_PROXIES
// setting that server.NewEngine applies in production (nil trusts none).
func newGatewayWithTrustedProxies(t *testing.T, upstreamURL string, trustedProxies []string) (*httptest.Server, *auth.TokenManager) {
	t.Helper()

	cfg := config.Load("gateway")
	cfg.PlayerServiceURL = upstreamURL
	cfg.MatchmakingServiceURL = upstreamURL
	cfg.LeaderboardServiceURL = upstreamURL
	cfg.WebsocketServiceURL = upstreamURL

	tokens := auth.NewTokenManager("gw-test-secret", time.Hour, "gamemesh")

	gin.SetMode(gin.TestMode)
	r := gin.New()
	require.NoError(t, r.SetTrustedProxies(trustedProxies))
	r.Use(middleware.RequestID())
	RegisterRoutes(r, cfg, tokens, nil, nil, zap.NewNop()) // nil sessions → JWT-only

	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv, tokens
}

func newEchoUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(echo{
			Path:   r.URL.Path,
			UserID: r.Header.Get(middleware.HeaderUserID),
			ReqID:  r.Header.Get(middleware.HeaderRequestID),
			XFF:    strings.Join(r.Header.Values("X-Forwarded-For"), ", "),
			RealIP: r.Header.Get("X-Real-IP"),
			Host:   r.Host,
		})
	}))
	t.Cleanup(upstream.Close)
	return upstream
}

func decodeEcho(t *testing.T, resp *http.Response) echo {
	t.Helper()
	defer resp.Body.Close()
	var got echo
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&got))
	return got
}

func TestPublicRouteStripsPrefix(t *testing.T) {
	gw, _ := newGatewayUnderTest(t, newEchoUpstream(t).URL)

	resp, err := http.Get(gw.URL + "/api/v1/leaderboard/top/10")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	got := decodeEcho(t, resp)
	assert.Equal(t, "/leaderboard/top/10", got.Path, "gateway strips /api/v1")
	assert.NotEmpty(t, got.ReqID, "request ID propagates downstream")
}

func TestProtectedRouteRequiresJWT(t *testing.T) {
	gw, tokens := newGatewayUnderTest(t, newEchoUpstream(t).URL)

	// No token → 401, request never reaches the upstream.
	resp, err := http.Post(gw.URL+"/api/v1/queue", "application/json", nil)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// Valid token → proxied with X-User-ID set from the JWT.
	playerID := uuid.New()
	token, _, err := tokens.Generate(playerID, "alice")
	require.NoError(t, err)

	req, _ := http.NewRequest(http.MethodPost, gw.URL+"/api/v1/queue", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	got := decodeEcho(t, resp)
	assert.Equal(t, "/queue", got.Path)
	assert.Equal(t, playerID.String(), got.UserID)
}

func TestSpoofedIdentityHeaderIsStripped(t *testing.T) {
	gw, tokens := newGatewayUnderTest(t, newEchoUpstream(t).URL)

	realID := uuid.New()
	token, _, err := tokens.Generate(realID, "alice")
	require.NoError(t, err)

	req, _ := http.NewRequest(http.MethodPost, gw.URL+"/api/v1/queue", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(middleware.HeaderUserID, "attacker-chosen-id")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	got := decodeEcho(t, resp)
	assert.Equal(t, realID.String(), got.UserID,
		"identity always comes from the JWT, never the client header")
}

func TestProxyForwardsOnlyTheResolvedClientIP(t *testing.T) {
	gw, _ := newGatewayUnderTest(t, newEchoUpstream(t).URL)

	req, _ := http.NewRequest(http.MethodGet, gw.URL+"/api/v1/leaderboard", nil)
	req.Header.Set("X-Forwarded-For", "6.6.6.6")
	req.Header.Set("X-Real-IP", "7.7.7.7")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	got := decodeEcho(t, resp)
	assert.Equal(t, "127.0.0.1", got.XFF, "upstreams see the peer address, not the client's claim")
	assert.Empty(t, got.RealIP, "a client-supplied X-Real-IP is not forwarded")
}

func TestProxyBehindTrustedProxyForwardsTheRealClient(t *testing.T) {
	// The test client connects from 127.0.0.1 and stands in for Traefik.
	gw, _ := newGatewayWithTrustedProxies(t, newEchoUpstream(t).URL, []string{"127.0.0.1"})

	req, _ := http.NewRequest(http.MethodGet, gw.URL+"/api/v1/leaderboard", nil)
	// A spoofed hop, then the address the trusted proxy actually saw.
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.9")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	got := decodeEcho(t, resp)
	assert.Equal(t, "203.0.113.9", got.XFF, "only the resolved client is forwarded, not the chain")
}

func TestProxyKeepsInboundHost(t *testing.T) {
	gw, _ := newGatewayUnderTest(t, newEchoUpstream(t).URL)

	req, _ := http.NewRequest(http.MethodGet, gw.URL+"/api/v1/leaderboard", nil)
	req.Host = "api.gamemesh.test"
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	assert.Equal(t, "api.gamemesh.test", decodeEcho(t, resp).Host)
}

func TestWebSocketUpgradeIsProxied(t *testing.T) {
	var upgrader websocket.Upgrader
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		mt, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.WriteMessage(mt, msg)
	}))
	t.Cleanup(upstream.Close)
	gw, _ := newGatewayUnderTest(t, upstream.URL)

	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(gw.URL, "http")+"/ws", nil)
	require.NoError(t, err)
	defer conn.Close()
	assert.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte("ping")))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.Equal(t, "ping", string(msg))
}

func TestPublicHealthShowsOnlyStatusAndVersion(t *testing.T) {
	t.Setenv("SERVICE_VERSION", "abc1234")
	gw, _ := newGatewayUnderTest(t, newEchoUpstream(t).URL)

	resp, err := http.Get(gw.URL + "/health")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"status":"ok","version":"abc1234"}`, string(body))
}

// TestRootDescribesTheService: the bare address answered 404, which reads as
// "nothing here" to someone following a link to the host (phase 2, F3).
func TestRootDescribesTheService(t *testing.T) {
	t.Setenv("SERVICE_VERSION", "abc1234")
	t.Setenv("STATUS_PAGE_URL", "https://status.example.test")
	gw, _ := newGatewayUnderTest(t, newEchoUpstream(t).URL)

	resp, err := http.Get(gw.URL + "/")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"name": "GameMesh API",
		"version": "abc1234",
		"health": "/health",
		"api": "/api/v1",
		"documentation": "https://github.com/AlpNuhoglu/gamemesh/blob/main/docs/api.md",
		"source": "https://github.com/AlpNuhoglu/gamemesh",
		"status_page": "https://status.example.test"
	}`, string(body))
}

// Without a status page (a local stack) the link is left out, not empty.
func TestRootWithoutAStatusPage(t *testing.T) {
	t.Setenv("STATUS_PAGE_URL", "")
	gw, _ := newGatewayUnderTest(t, newEchoUpstream(t).URL)

	resp, err := http.Get(gw.URL + "/")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var got map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&got))
	assert.NotContains(t, got, "status_page")
}

// getRoot runs the gateway with the release flag as given and returns the
// response to GET / with the given Accept header (redirects are not followed).
func getRoot(t *testing.T, enabled bool, accept string) (*http.Response, []byte) {
	t.Helper()
	cfg := config.Load("gateway")
	cfg.GameClientEnabled = enabled
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterRoutes(r, cfg, auth.NewTokenManager("gw-test-secret", time.Hour, "gamemesh"), nil, nil, zap.NewNop())
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/", nil)
	require.NoError(t, err)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, body
}

const browserAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

func TestRootRedirectsABrowserToTheGame(t *testing.T) {
	resp, _ := getRoot(t, true, browserAccept)
	assert.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Equal(t, "/play/", resp.Header.Get("Location"))
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	assert.Contains(t, resp.Header.Values("Vary"), "Accept")
}

func TestRootStaysJSONForOthersWithTheFlagOn(t *testing.T) {
	for _, accept := range []string{"*/*", "", "application/json", "text/html;q=0"} {
		resp, body := getRoot(t, true, accept)
		require.Equal(t, http.StatusOK, resp.StatusCode, accept)
		assert.Contains(t, resp.Header.Values("Vary"), "Accept", accept)
		var got map[string]any
		require.NoError(t, json.Unmarshal(body, &got), accept)
		assert.Equal(t, "/play/", got["play"], accept)
	}
}

func TestRootIsAlwaysJSONWithTheFlagOff(t *testing.T) {
	resp, body := getRoot(t, false, browserAccept)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var got map[string]any
	require.NoError(t, json.Unmarshal(body, &got))
	assert.NotContains(t, got, "play")
}

// The CORS middleware answers a request that names an Origin with
// "Vary: Origin". The root's own "Vary: Accept" must join it, not replace it:
// with either one missing, a shared cache may hand one caller another's answer.
func TestRootKeepsTheVaryOfTheCORSMiddleware(t *testing.T) {
	cfg := config.Load("gateway")
	cfg.GameClientEnabled = true
	origins, err := middleware.ParseOrigins([]string{"https://allowed.example.com"})
	require.NoError(t, err)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.CORS(origins))
	RegisterRoutes(r, cfg, auth.NewTokenManager("gw-test-secret", time.Hour, "gamemesh"), nil, nil, zap.NewNop())

	for _, accept := range []string{browserAccept, "*/*"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Origin", "https://allowed.example.com")
		req.Header.Set("Accept", accept)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.ElementsMatch(t, []string{"Origin", "Accept"}, w.Header().Values("Vary"), accept)
	}
}

// The root is one address, not a prefix: an unknown path is still a 404 and
// reaches no upstream.
func TestUnknownPathIsStillNotFound(t *testing.T) {
	gw, _ := newGatewayUnderTest(t, newEchoUpstream(t).URL)

	for _, path := range []string{"/nope", "/api", "/api/v1", "/index.html"} {
		resp, err := http.Get(gw.URL + path)
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
	}
}

// TestProxyReusesUpstreamConnections: with Go's default transport the proxy
// kept 2 idle connections per upstream, so under concurrency it closed
// almost every connection after its response and dialled a new one for the
// next request; at about 770 requests/s the gateway ran out of local ports
// (connect: cannot assign requested address) and answered 502 (finding #96).
func TestProxyReusesUpstreamConnections(t *testing.T) {
	var dialled atomic.Int64
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(2 * time.Millisecond) // keeps the clients overlapping
		_, _ = w.Write([]byte(`{}`))
	}))
	upstream.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			dialled.Add(1)
		}
	}
	upstream.Start()
	t.Cleanup(upstream.Close)
	gw, _ := newGatewayUnderTest(t, upstream.URL)

	const clients, perClient = 50, 20
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: clients}}
	var wg sync.WaitGroup
	var failed atomic.Int64
	for range clients {
		wg.Go(func() {
			for range perClient {
				resp, err := client.Get(gw.URL + "/api/v1/leaderboard")
				if err != nil || resp.StatusCode != http.StatusOK {
					failed.Add(1)
				}
				if resp != nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
				}
			}
		})
	}
	wg.Wait()

	require.Zero(t, failed.Load())
	t.Logf("%d requests from %d clients: %d upstream connections", clients*perClient, clients, dialled.Load())
	assert.LessOrEqual(t, dialled.Load(), int64(2*clients),
		"%d requests from %d clients opened %d upstream connections", clients*perClient, clients, dialled.Load())
}

// TestClientCancelIsNotAServerError: a client that gives up (closes the page,
// the connection, or hits its own timeout) was answered 502, and so counted
// as a server error by the status page's error rate (finding #97). The
// gateway records 499 instead, nginx's "client closed request".
func TestClientCancelIsNotAServerError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(upstream.Close)

	cfg := config.Load("gateway")
	cfg.LeaderboardServiceURL = upstream.URL
	recorded := make(chan int, 1)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Next(); recorded <- c.Writer.Status() })
	RegisterRoutes(r, cfg, auth.NewTokenManager("gw-test-secret", time.Hour, "gamemesh"), nil, nil, zap.NewNop())
	gw := httptest.NewServer(r)
	t.Cleanup(gw.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gw.URL+"/api/v1/leaderboard", nil)
	require.NoError(t, err)
	_, err = http.DefaultClient.Do(req)
	require.Error(t, err, "the client gave up first")

	select {
	case status := <-recorded:
		assert.Equal(t, 499, status)
	case <-time.After(2 * time.Second):
		t.Fatal("the gateway recorded nothing")
	}
}

func TestUpstreamDownReturns502(t *testing.T) {
	// Point every route at a port nothing listens on.
	gw, _ := newGatewayUnderTest(t, "http://127.0.0.1:1")

	resp, err := http.Get(gw.URL + "/api/v1/leaderboard")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "upstream unavailable")
}

// TestProxiedResponseCarriesCORSOnce: a browser must see the gateway's CORS
// answer exactly once. Every service applies the same CORS middleware, so an
// upstream's response arrives with its own Access-Control-* headers; passed
// on beside the gateway's they made two Access-Control-Allow-Origin values,
// which a browser rejects. The upstream here also has a looser policy than
// the gateway ("*"), which must not reach the browser either.
func TestProxiedResponseCarriesCORSOnce(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID")
		w.Header().Set("Access-Control-Max-Age", "86400")
		w.Header().Add("Vary", "Origin, Accept-Encoding")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"entries":[]}`))
	}))
	t.Cleanup(upstream.Close)

	cfg := config.Load("gateway")
	cfg.LeaderboardServiceURL = upstream.URL
	origins, err := middleware.ParseOrigins([]string{"https://gamemesh.app"})
	require.NoError(t, err)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.CORS(origins)) // as server.NewEngine does for every service
	RegisterRoutes(r, cfg, auth.NewTokenManager("gw-test-secret", time.Hour, "gamemesh"), nil, nil, zap.NewNop())
	gw := httptest.NewServer(r)
	t.Cleanup(gw.Close)

	get := func(origin string) *http.Response {
		req, err := http.NewRequest(http.MethodGet, gw.URL+"/api/v1/leaderboard", nil)
		require.NoError(t, err)
		req.Header.Set("Origin", origin)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { _ = resp.Body.Close() })
		require.Equal(t, http.StatusOK, resp.StatusCode)
		return resp
	}

	allowed := get("https://gamemesh.app")
	assert.Equal(t, []string{"https://gamemesh.app"}, allowed.Header.Values("Access-Control-Allow-Origin"),
		"exactly one value, the gateway's")
	for _, name := range []string{"Access-Control-Allow-Methods", "Access-Control-Allow-Headers", "Access-Control-Max-Age"} {
		assert.Len(t, allowed.Header.Values(name), 1, name)
	}
	assert.ElementsMatch(t, []string{"Origin", "Accept-Encoding"}, allowed.Header.Values("Vary"),
		"Origin once, the upstream's other Vary value kept")

	refused := get("https://evil.example")
	assert.Empty(t, refused.Header.Values("Access-Control-Allow-Origin"),
		"the upstream's * must not stand in for the gateway's refusal")
}

// The Ghost Tag board is public: it is what the client shows before anyone
// has an identity. It must reach the leaderboard service without a token,
// with the query intact.
func TestGhostTagBoardIsPublic(t *testing.T) {
	var gotQuery atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery.Store(r.URL.Path + "?" + r.URL.RawQuery)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)
	gw, _ := newGatewayUnderTest(t, upstream.URL)

	resp, err := http.Get(gw.URL + "/api/v1/leaderboard/ghosttag?board=daily&limit=5")
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "/leaderboard/ghosttag?board=daily&limit=5", gotQuery.Load())
}
