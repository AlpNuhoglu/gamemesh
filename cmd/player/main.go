// The player service owns identity: registration, login, profiles. Backed by
// PostgreSQL (GORM) with sessions cached in Redis.
package main

import (
	"context"
	"os"
	"time"

	"go.uber.org/zap"

	"github.com/redis/go-redis/v9"

	"github.com/alpnuhoglu/gamemesh/internal/outbox"
	"github.com/alpnuhoglu/gamemesh/internal/player"
	"github.com/alpnuhoglu/gamemesh/pkg/auth"
	"github.com/alpnuhoglu/gamemesh/pkg/config"
	"github.com/alpnuhoglu/gamemesh/pkg/database"
	"github.com/alpnuhoglu/gamemesh/pkg/logger"
	"github.com/alpnuhoglu/gamemesh/pkg/metrics"
	"github.com/alpnuhoglu/gamemesh/pkg/server"
	"github.com/alpnuhoglu/gamemesh/pkg/tracing"
)

func main() { os.Exit(run()) }

// run holds main's body so its deferred cleanup (closing the event bus,
// flushing traces, syncing the log) runs before the process exits, which
// os.Exit and log.Fatal would skip.
func run() int {
	cfg := config.Load("player")
	log := logger.Must(cfg.ServiceName, cfg.Env, logger.SampleConfig{
		Initial:    cfg.LogSampleInitial,
		Thereafter: cfg.LogSampleThereafter,
	})
	defer func() { _ = log.Sync() }()
	// In production, refuse to start with a secret that is unset, short or a
	// known default rather than run with one anyone can read in the repository.
	if err := cfg.Validate(config.NeedJWT, config.NeedPostgres, config.NeedRedis); err != nil {
		log.Fatal("refusing to start with weak secrets", zap.Error(err))
	}

	shutdownTracing := tracing.MustInit(context.Background(), tracing.Config{
		Enabled:          cfg.OTelEnabled,
		ServiceName:      cfg.OTelServiceName,
		Endpoint:         cfg.OTelEndpoint,
		Env:              cfg.Env,
		Version:          cfg.ServiceVersion,
		Sampler:          cfg.OTelSampler,
		SamplerRatio:     cfg.OTelSamplerRatio,
		HighVolumeEvents: cfg.TraceHighVolumeEvents,
		HighVolumeRatio:  cfg.TraceHighVolumeSampleRatio,
	}, log)
	defer func() { _ = shutdownTracing(context.Background()) }()

	db, err := database.Open(cfg.PostgresDSN, 30*time.Second, log)
	if err != nil {
		log.Fatal("failed to connect to postgres", zap.Error(err))
	}
	if err := tracing.InstrumentGorm(db); err != nil {
		log.Fatal("failed to instrument gorm", zap.Error(err))
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Fatal("failed to get sql.DB", zap.Error(err))
	}
	// SQL migrations under /migrations are the source of truth; AutoMigrate
	// is a dev convenience that keeps `docker compose up` zero-step.
	if cfg.AutoMigrate {
		if err := db.AutoMigrate(&player.Player{}, &player.Stats{}, &outbox.Event{}); err != nil {
			log.Fatal("auto-migration failed", zap.Error(err))
		}
	}

	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDB,
	})
	if err := tracing.InstrumentRedis(rdb); err != nil {
		log.Fatal("failed to instrument redis", zap.Error(err))
	}

	tokens := auth.NewTokenManager(cfg.JWTSecret, cfg.JWTExpiry, cfg.JWTIssuer)
	// The player service writes domain events to the outbox (NOT to NATS): the
	// dedicated outbox-relay process publishes them. So the player service has no
	// NATS dependency — the OutboxPublisher writes rows on the business tx.
	outboxPub := outbox.NewPublisher(outbox.NewStore(db))
	repo := player.NewRepository(db, outboxPub)
	sessions := player.NewSessionStore(rdb)
	// Guest accounts exist only with the release flag on: without the option
	// none can be created and none can log in.
	// Name changes are counted per account, for every account.
	opts := []player.Option{player.WithRenameLimit(player.NewRenameLimiter(rdb, cfg.RenamePerHour))}
	if cfg.GameClientEnabled {
		opts = append(opts, player.WithGuests(cfg.JWTGuestExpiry))
	}
	svc := player.NewService(repo, sessions, tokens, log, opts...)
	handler := player.NewHandler(svc)

	m := metrics.New(cfg.ServiceName)
	engine := server.NewEngine(cfg, log, m,
		server.WithReadiness("postgres", sqlDB.PingContext),
		server.WithReadiness("redis", func(ctx context.Context) error { return rdb.Ping(ctx).Err() }))
	handler.RegisterRoutes(engine)
	// The account sweep deletes rows, so it is part of what the release flag
	// holds back: with the flag off this service deletes nothing on its own.
	ctx, stop := server.ShutdownContext()
	defer stop()
	var workers server.Workers
	if cfg.GameClientEnabled {
		handler.RegisterGameClientRoutes(engine)
		workers.Go(func() { svc.RunSweep(ctx, cfg.SweepInterval, cfg.GuestRetention, cfg.SweepMaxPerRun) })
	}

	runErr := server.Run(engine, cfg.HTTPPort, log)
	stop() // also stops the workers if Run failed without a signal
	if workers.Wait(server.WorkerShutdownTimeout) {
		log.Info("background workers stopped")
	} else {
		log.Warn("background workers still running at exit", zap.Duration("waited", server.WorkerShutdownTimeout))
	}
	if runErr != nil {
		log.Error("server exited", zap.Error(runErr))
		return 1
	}
	return 0
}
