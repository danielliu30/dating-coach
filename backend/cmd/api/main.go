// Command api serves the REST + WebSocket API.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"github.com/danielliu30/dating-coach/backend/internal/account"
	"github.com/danielliu30/dating-coach/backend/internal/analysis"
	"github.com/danielliu30/dating-coach/backend/internal/auth"
	"github.com/danielliu30/dating-coach/backend/internal/chat"
	"github.com/danielliu30/dating-coach/backend/internal/coaching"
	"github.com/danielliu30/dating-coach/backend/internal/config"
	"github.com/danielliu30/dating-coach/backend/internal/crew"
	"github.com/danielliu30/dating-coach/backend/internal/httpx"
	"github.com/danielliu30/dating-coach/backend/internal/notifications"
	"github.com/danielliu30/dating-coach/backend/internal/notify"
	"github.com/danielliu30/dating-coach/backend/internal/payments"
	"github.com/danielliu30/dating-coach/backend/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	if err := run(); err != nil {
		slog.Error("api exited", "error", err)
		os.Exit(1)
	}
}

// run loads configuration, opens the backing services, assembles each feature's
// service and handler, and serves until a signal arrives.
func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pg, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pg.Close()

	rdb, err := store.OpenRedis(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()

	var queue interface {
		analysis.Publisher
		Close()
	}
	if cfg.QueueBackend == "pubsub" {
		queue, err = analysis.OpenPubSubPublisher[analysis.Job](ctx, cfg.GCPProjectID, cfg.AnalysisQueue)
	} else {
		queue, err = analysis.OpenPublisher(cfg.RabbitMQURL, cfg.AnalysisQueue)
	}
	if err != nil {
		return err
	}
	defer queue.Close()

	var deletions interface {
		account.Publisher
		Close()
	}
	if cfg.QueueBackend == "pubsub" {
		deletions, err = analysis.OpenPubSubPublisher[account.Job](ctx, cfg.GCPProjectID, cfg.AccountDeletionQueue)
	} else {
		deletions, err = account.OpenPublisher(cfg.RabbitMQURL, cfg.AccountDeletionQueue)
	}
	if err != nil {
		return err
	}
	defer deletions.Close()

	var notifier notify.Notifier = notify.New(cfg)
	var nudge func(context.Context)
	if cfg.QueueBackend == "pubsub" {
		p, err := analysis.OpenPubSubPublisher[struct{}](ctx, cfg.GCPProjectID, cfg.EmailOutboxTopic)
		if err != nil {
			return err
		}
		defer p.Close()
		nudge = func(ctx context.Context) { notify.Nudge(ctx, p) }
		notifier = &notify.OutboxNotifier{Notifier: notifier, Queries: pg.Queries, Publisher: p}
	}
	issuer := auth.NewTokenIssuer(cfg.JWTSecret)
	limiter := auth.NewRateLimiter(rdb, cfg.AuthRateLimit, cfg.AuthRateWindow)
	denylist := auth.NewDenylist(rdb, max(cfg.JWTTTL, cfg.VerifyTokenTTL, cfg.RefreshTokenTTL))
	auth.ReplayRevocationsOnStartup(ctx, cfg.QueueBackend, denylist, pg.Queries)
	verificationCodes := auth.NewVerificationCache(rdb, auth.VerificationCodeTTL, cfg.VerifyResendCooldown)

	authSvc := auth.NewService(pg.Pool, pg.Queries, issuer, notifier, cfg.BcryptCost, cfg.PublicAppURL, verificationCodes, auth.NewResetCache(rdb, cfg.ResetCodeTTL, cfg.ResetResendCooldown), denylist, deletions, cfg.JWTTTL, cfg.VerifyTokenTTL, cfg.RefreshTokenTTL)
	authSvc.SetLoginThrottle(auth.NewLoginThrottle(rdb, cfg.LoginFailureLimit, cfg.LoginFailureWindow))
	authSvc.SetRefreshReuseGrace(cfg.RefreshReuseGrace)
	if cfg.GoogleClientID != "" {
		authSvc.SetGoogleVerifier(auth.NewGoogleVerifier(cfg.GoogleClientID, auth.GoogleJWKSURL, nil))
	} else {
		slog.Info("google sign-in disabled: GOOGLE_CLIENT_ID is empty")
	}
	authHandler := auth.NewHandler(authSvc, limiter)
	wsTickets := auth.NewWSTickets(rdb, auth.WSTicketTTL)
	authHandler.SetWSTickets(wsTickets, auth.NewRateLimiter(rdb, auth.WSTicketsPerMinute, time.Minute))
	provider, err := payments.New(cfg.PaymentsEnabled, cfg.StripeSecretKey, cfg.StripeWebhookSecret, cfg.StripeAPIBaseURL)
	if err != nil {
		return err
	}
	ml, err := analysis.NewAuthenticatedMLClient(ctx, cfg.MLServiceURL, cfg.MLServiceTimeout, cfg.MLServiceAuth)
	if err != nil {
		return err
	}
	coachingSvc := coaching.NewService(pg.Pool, pg.Queries, provider, cfg.PaymentHoldTTL, cfg.PublicAppURL, cfg.MailFrom, ml)
	coachingSvc.SetEmailOutboxNudge(nudge)
	coachingHandler := coaching.NewHandler(coachingSvc, limiter)
	hub := chat.NewHub(rdb)
	// Sockets authenticated before a deletion would otherwise keep running
	// until their next scheduled re-check; this closes them as it happens.
	go auth.WatchRevocations(ctx, rdb, hub.EndSessions)
	chatHandler := chat.NewHandler(chat.NewService(pg.Queries, hub), hub, pg.Queries, cfg.CORSOrigins)
	chatHandler.SetRevocations(denylist)
	analysisHandler := analysis.NewHandler(analysis.NewService(pg.Pool, pg.Queries, queue), cfg.ProfileScoreEnabled)
	analysisHandler.SetImages(ml)
	analysisHandler.SetTranscriber(ml)
	probeHandler := analysis.NewProbeHandler(ml)
	crewHandler := crew.NewHandler(crew.NewService(pg.Queries))
	notificationsHandler := notifications.NewHandler(pg.Queries)

	router := newRouter(cfg, auth.Middleware(issuer, wsTickets, denylist), handlers{
		auth:            authHandler,
		coaching:        coachingHandler,
		chat:            chatHandler,
		analysis:        analysisHandler,
		probe:           probeHandler,
		crew:            crewHandler,
		notifications:   notificationsHandler,
		payments:        provider,
		userLimiter:     auth.NewKeyedRateLimiter(rdb, "ratelimit:user", cfg.APIRateLimit, cfg.APIRateWindow),
		analysisLimiter: auth.NewKeyedRateLimiter(rdb, "ratelimit:analysis", cfg.AnalysisRateLimit, cfg.AnalysisRateWindow),
		probeLimiter:    auth.NewKeyedRateLimiter(rdb, "ratelimit:probe", cfg.ProbeRateLimit, cfg.ProbeRateWindow),
	})

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		slog.Info("api listening", "addr", cfg.HTTPAddr, "env", cfg.Env)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		slog.Info("shutting down api")
		// Hijacked WebSocket conns are invisible to server.Shutdown; close them
		// first so clients get a clean close frame and reconnect immediately.
		// Async: the close handshake can outlast the stop grace period.
		go chatHandler.CloseSockets()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}

// handlers groups the feature handlers newRouter mounts.
type handlers struct {
	auth          *auth.Handler
	coaching      *coaching.Handler
	chat          *chat.Handler
	analysis      *analysis.Handler
	probe         *analysis.ProbeHandler
	crew          *crew.Handler
	notifications *notifications.Handler
	payments      payments.Provider
	// userLimiter throttles every private route per authenticated principal;
	// analysisLimiter applies only to LLM-cost POSTs. Either may be nil in
	// tests to leave a surface unthrottled.
	userLimiter     *auth.RateLimiter
	analysisLimiter *auth.RateLimiter
	probeLimiter    *auth.RateLimiter
}

// onlyPOST applies mw to POST requests and leaves other methods unwrapped,
// so read traffic is never billed against a mutation budget.
func onlyPOST(mw func(http.Handler) http.Handler, next http.Handler) http.Handler {
	wrapped := mw(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			wrapped.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// newRouter builds the API routing tree: an unauthenticated health check, the
// auth endpoints (reachable by verify-scoped tokens so a fresh sign-up can
// confirm its address) and a private group every other feature is mounted
// under, which authenticates the caller and then demands a session-scoped
// token. authenticate only verifies the token's signature and expiry, so no
// route costs a database round trip before reaching its handler.
func newRouter(cfg *config.Config, authenticate func(http.Handler) http.Handler, h handlers) http.Handler {
	router := chi.NewRouter()
	router.Use(httpx.SecurityHeaders)
	router.Use(middleware.RequestID, auth.TrustedProxyMiddleware(cfg.TrustedProxyCIDRs, cfg.TrustedProxyHops), middleware.Recoverer, middleware.Logger)
	router.Use(cors.Handler(cors.Options{
		AllowedOrigins:   cfg.CORSOrigins,
		AllowedMethods:   []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	router.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok", "env": cfg.Env})
	})
	router.Route("/api/v1", func(v1 chi.Router) {
		v1.With(httpx.LimitRequestBody(httpx.MaxJSONBodyBytes)).Mount("/auth", h.auth.Routes(authenticate))
		v1.With(httpx.LimitRequestBody(httpx.MaxJSONBodyBytes)).Mount("/booking", h.coaching.PublicRoutes())
		if cfg.PaymentsEnabled {
			v1.With(httpx.LimitRequestBody(httpx.MaxJSONBodyBytes)).Mount("/payments", h.coaching.WebhookRoutes(h.payments))
		}
		v1.Group(func(private chi.Router) {
			private.Use(authenticate, auth.RequireScope(auth.ScopeSession))
			if h.userLimiter != nil {
				private.Use(h.userLimiter.UserMiddleware)
			}
			private.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					limit := int64(httpx.MaxJSONBodyBytes)
					if r.Method == http.MethodPost {
						switch r.URL.Path {
						case "/api/v1/analysis/conversations":
							limit = httpx.MaxTranscriptBodyBytes
						case "/api/v1/analysis/images", "/api/v1/analysis/transcribe":
							limit = httpx.MaxImageBodyBytes
						}
					}
					httpx.LimitRequestBody(limit)(next).ServeHTTP(w, r)
				})
			})
			private.Mount("/coaching", h.coaching.Routes())
			private.Mount("/chat", h.chat.Routes())
			private.Mount("/crew", h.crew.Routes())
			private.Mount("/notifications", h.notifications.Routes())
			analysisRoutes := h.analysis.Routes()
			if h.analysisLimiter != nil {
				analysisRoutes = onlyPOST(h.analysisLimiter.UserMiddleware, analysisRoutes)
			}
			probe := http.HandlerFunc(h.probe.Post)
			if h.probeLimiter != nil {
				probe = h.probeLimiter.UserMiddleware(probe).ServeHTTP
			}
			private.Post("/analysis/probe", probe)
			private.Mount("/analysis", analysisRoutes)
			private.Route("/coach", func(coach chi.Router) {
				coach.Use(auth.RequireCoach)
				coach.Mount("/", h.coaching.CoachRoutes())
			})
			private.Route("/admin", func(admin chi.Router) {
				admin.Use(auth.RequireAdmin)
				admin.Mount("/", h.coaching.AdminRoutes())
				admin.Mount("/crew-reports", h.crew.AdminRoutes())
			})
		})
	})
	return router
}
