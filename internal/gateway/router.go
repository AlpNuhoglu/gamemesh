package gateway

import (
	"io/fs"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/alpnuhoglu/gamemesh/internal/gateway/webui"
	"github.com/alpnuhoglu/gamemesh/pkg/auth"
	"github.com/alpnuhoglu/gamemesh/pkg/config"
	"github.com/alpnuhoglu/gamemesh/pkg/middleware"
)

const (
	sourceURL        = "https://github.com/AlpNuhoglu/gamemesh"
	documentationURL = sourceURL + "/blob/main/docs/api.md"
)

// index is the body of GET /.
type index struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	Health        string `json:"health"`
	API           string `json:"api"`
	Documentation string `json:"documentation"`
	Source        string `json:"source"`
	StatusPage    string `json:"status_page,omitempty"`
	Play          string `json:"play,omitempty"`
}

// RegisterRoutes wires every public route to its upstream service.
// Routes are declared explicitly (no blanket wildcards) so the gateway is
// also the authoritative, reviewable map of the public API surface.
//
// sessions enforces server-side revocation on protected routes; pass a
// cache-backed checker so the per-request check stays off the Redis hot path. A
// nil sessions disables revocation (JWT-only) — handy for tests.
//
// app is the browser client's files (webui.App), served under /play/ only when
// cfg.GameClientEnabled is on; nil means the client was not built, and /play/
// then says so with a 503.
func RegisterRoutes(r *gin.Engine, cfg *config.Config, tokens *auth.TokenManager, sessions middleware.SessionChecker, app fs.FS, log *zap.Logger) {
	playerProxy := newProxy(cfg.PlayerServiceURL, log)
	matchProxy := newProxy(cfg.MatchmakingServiceURL, log)
	lbProxy := newProxy(cfg.LeaderboardServiceURL, log)
	wsProxy := newProxy(cfg.WebsocketServiceURL, log)

	authRequired := middleware.Auth(tokens, sessions)

	// Public health check for the outside world (api.<domain>/health): only the
	// status and the running version, never dependency details. Internal
	// probes use /livez and /readyz, which must not be routed from outside.
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "version": cfg.ServiceVersion})
	})

	// The root: what this host is and where to go from here, for someone who
	// opens the bare address (it answered 404). The same two facts /health
	// gives, and links; nothing about dependencies or configuration.
	//
	// With the browser client on, a browser (Accept names text/html) is sent
	// on to /play/. The redirect is temporary and uncached (302, no-store) so
	// that, if the flag is turned off later, no browser keeps a remembered
	// redirect to a page that no longer exists. Vary: Accept tells caches the
	// answer depends on the header; curl (*/*) keeps getting the JSON. Vary is
	// added, not set: the CORS middleware may have put "Origin" there already.
	r.GET("/", func(c *gin.Context) {
		c.Writer.Header().Add("Vary", "Accept")
		if cfg.GameClientEnabled && asksForHTML(c.GetHeader("Accept")) {
			c.Header("Cache-Control", "no-store")
			c.Redirect(http.StatusFound, "/play/")
			return
		}
		idx := index{
			Name:          "GameMesh API",
			Version:       cfg.ServiceVersion,
			Health:        "/health",
			API:           "/api/v1",
			Documentation: documentationURL,
			Source:        sourceURL,
			StatusPage:    cfg.StatusPageURL,
		}
		if cfg.GameClientEnabled {
			idx.Play = "/play/"
		}
		c.JSON(http.StatusOK, idx)
	})

	v1 := r.Group("/api/v1")

	// Public — authentication endpoints and leaderboard reads.
	v1.POST("/auth/register", playerProxy)
	v1.POST("/auth/login", playerProxy)
	v1.GET("/leaderboard", lbProxy)
	v1.GET("/leaderboard/top/:n", lbProxy)
	v1.GET("/leaderboard/rank/:player_id", lbProxy)
	v1.GET("/leaderboard/ghosttag", lbProxy)

	// Protected — require a valid JWT.
	protected := v1.Group("", authRequired)
	protected.POST("/auth/logout", playerProxy)
	protected.GET("/players/:id", playerProxy) // ":id" accepts "me"
	// Open to guests since they may change their name. What a guest may put
	// in the request (a name, never an e-mail address) is the player
	// service's to decide: it knows from the row who is a guest.
	protected.PUT("/players/:id", playerProxy)

	// Closed to guest accounts. POST /score takes whatever score the client
	// reports (a weakness older than guests, see the design document's known
	// limits): an account that costs one request to make must not be able to
	// use it.
	members := protected.Group("", middleware.DenyGuests())
	members.POST("/score", lbProxy)

	// What the browser client adds exists only with the release flag on.
	if cfg.GameClientEnabled {
		// One request makes an account, so creation is limited per IP by the
		// hour, on top of the global per-IP limit. Renewal is the ordinary
		// login and does not draw on this allowance.
		guestLimit := middleware.RateLimit(float64(cfg.GuestCreatePerHour)/3600, cfg.GuestCreatePerHour)
		v1.POST("/auth/guest", guestLimit, playerProxy)
		protected.DELETE("/players/:id", playerProxy) // own account only; the player service checks
		webui.Register(r, app)
	}
	protected.POST("/queue", matchProxy)
	protected.DELETE("/queue", matchProxy)
	protected.GET("/queue/status", matchProxy)
	protected.GET("/rooms/:id", matchProxy)

	// WebSocket upgrade — the WS service validates the token itself (it
	// arrives as a query parameter), so no Auth middleware here.
	r.GET("/ws", wsProxy)
}
