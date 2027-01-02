package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/gorilla/websocket"
	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/gitbroker"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/plugins"
	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
	"github.com/hoangndst/buddy-sandboxes/internal/sessions"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"go.opentelemetry.io/otel"
	"golang.org/x/time/rate"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type activeSession struct {
	conn      *websocket.Conn
	cancel    context.CancelFunc
	tokenID   string
	userID    string
	namespace string
}

// IdentityUserGetter retrieves user identity records by ID.
type IdentityUserGetter interface {
	GetUser(ctx context.Context, userID string) (identity.User, error)
}

type streamTokenChecker interface {
	TokenStates(ctx context.Context, tokenIDs []string) (map[string]bool, error)
}

type streamNamespaceChecker interface {
	ResolveActiveNamespaceMembership(ctx context.Context, namespace, userID string) (identity.NamespaceMembership, error)
}

// IdentityDataStore provides storage operations for identity and user administration.
type IdentityDataStore interface {
	IdentityUserGetter
	ListUsers(ctx context.Context) ([]identity.User, error)
	NamespaceEnabled(ctx context.Context, namespace string) (bool, error)
	CreateUser(ctx context.Context, email, displayName, namespace string) (identity.User, error)
	Audit(ctx context.Context, actorID, action, target string, succeeded bool) error
	SetDisabled(ctx context.Context, userID string, disabled bool) error
	SetRole(ctx context.Context, userID string, role identity.Role) error
	IssueToken(ctx context.Context, userID string) (identity.IssuedToken, error)
	IssueSession(ctx context.Context, userID string) (identity.IssuedToken, time.Time, error)
	IssueWSTicket(ctx context.Context, userID, tokenID, purpose, target string) (identity.WSTicket, error)
	RevokeToken(ctx context.Context, userID, tokenID string) error
	ListTokens(ctx context.Context, userID string, includeRevoked bool) ([]identity.TokenRecord, error)
	RevokeOwnedToken(ctx context.Context, userID, tokenID, kind string) (bool, error)
}

// Server represents the buddy-api gateway HTTP server.
type Server struct {
	httpServer          *http.Server
	platformMCPServer   *http.Server
	router              chi.Router
	sandboxRouter       chi.Router
	humaAPI             huma.API
	client              client.Client
	kubeClient          kubernetes.Interface
	remoteExecutor      RemoteStreamExecutor
	auth                Authenticator
	handlers            *Handlers
	wsHandler           *WSHandler
	sessionHandlers     *SessionHandlers
	sessionHub          *SessionHub
	sessionStore        *sessions.Store
	isDraining          atomic.Bool
	drainTimeout        time.Duration
	propagationDelay    time.Duration
	sessionsMu          sync.Mutex
	sessions            map[string]*activeSession
	sessionWg           sync.WaitGroup
	tokenMonitorMu      sync.Mutex
	tokenMonitorCancel  context.CancelFunc
	credentialStore     *CredentialSessionStore
	providerHandler     http.Handler
	anthropicHandler    http.Handler
	brokerState         SandboxAuthorizer
	identityStore       IdentityDataStore
	userGetter          IdentityUserGetter
	identityHandlers    *IdentityHandlers
	tenantPolicyManager TenantPolicyManager
	namespaceHandlers   *NamespaceHandlers
	deviceAuthHandlers  *DeviceAuthHandlers
	githubOAuthHandlers *GitHubOAuthHandlers
	authSessionHandlers *AuthSessionHandlers
	wsTicketHandlers    *WSTicketHandlers
	wsAllowedOrigins    []string
	activityTracker     *SandboxActivityTracker
	credentialHandlers  http.Handler
	providerCredentials *credentials.Store
	gitCredentials      *credentials.GitStore
	gitBrokerHandler    http.Handler
	brokerCapabilities  *credentials.Capabilities
	storageReady        func(context.Context) error
	rateLimiter         *RateLimiter
	metrics             *telemetry.Metrics
	readRateLimiter     *RateLimiter
	writeRateLimiter    *RateLimiter
	sessionIssueLimiter *RateLimiter
	taskStore           TaskStore
	taskHandlers        *TaskHandlers
	harnessHandlers     *HarnessHandlers
	connectorStore      ConnectorStore
	connectorHandlers   *ConnectorHandlers
	approvalNotifier    *connectors.ApprovalNotifier
	approvalListenURL   string
	catalogHandlers     *CatalogHandlers
	taskDispatcher      *TaskDispatcher
	imagePrePuller      *ImagePrePuller
	dispatcherMu        sync.Mutex
	dispatcherCancel    context.CancelFunc
}

// Config configures the Server.
type Config struct {
	ListenAddr               string
	PlatformMCPListenAddr    string
	PlatformMCPHandler       http.Handler
	PlatformMCPCapabilities  PlatformMCPCapabilityLifecycle
	PlatformMCPURL           string
	WSAllowedOrigins         []string
	DrainTimeout             time.Duration
	PropagationDelay         time.Duration
	Auth                     Authenticator
	Client                   client.Client
	KubeClient               kubernetes.Interface
	RemoteExecutor           RemoteStreamExecutor
	PortForwardDialer        PortForwardDialer
	CredentialStore          *CredentialSessionStore
	ProviderHandler          http.Handler
	AnthropicHandler         http.Handler
	BrokerState              SandboxAuthorizer
	IdentityStore            IdentityDataStore
	UserProvisioner          provisioning.UserProvisioner
	PersonalTenantAdmission  provisioning.AdmissionConfig
	TenantPolicyManager      TenantPolicyManager
	CLIVerificationURI       string
	GitHubOAuthHandlers      *GitHubOAuthHandlers
	TrustedProxyCIDRs        []string
	UserGetter               IdentityUserGetter
	SessionStore             *sessions.Store
	SessionHub               *SessionHub
	Credentials              http.Handler
	ProviderCredentials      *credentials.Store
	GitCredentials           *credentials.GitStore
	GitBrokerHandler         http.Handler
	BrokerCapabilities       *credentials.Capabilities
	StorageReady             func(context.Context) error
	RateLimiter              *RateLimiter
	TaskStore                TaskStore
	TaskDispatcher           *TaskDispatcher
	ConnectorStore           ConnectorStore
	ConnectorOAuthStore      ConnectorOAuthStore
	OAuthCallbackURL         string
	OAuthUIRedirectURL       string
	OAuthUIRedirectAllowlist []string
	ConnectorCapabilities    ConnectorCapabilityLifecycle
	ConnectorCatalogStore    ConnectorCatalogStore
	ConnectorsRequireCatalog bool
	PluginArchiveCache       plugins.ArchiveCache
	HarnessStore             store.HarnessStore
	CustomHarnesses          CustomHarnessConfig
	ImagePrePull             ImagePrePullConfig
	Metrics                  *telemetry.Metrics
}

func chiRoutePattern(r *http.Request) string {
	if rctx := chi.RouteContext(r.Context()); rctx != nil {
		return rctx.RoutePattern()
	}
	return ""
}

// NewServer creates a new Server instance.
//
//nolint:gocyclo // Server wiring keeps dependent handler construction in one place.
func NewServer(cfg Config) *Server {
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":8080"
	}
	if cfg.DrainTimeout <= 0 {
		cfg.DrainTimeout = 60 * time.Second
	}
	if cfg.PropagationDelay <= 0 {
		cfg.PropagationDelay = 5 * time.Second
	}

	s := &Server{
		client:              cfg.Client,
		kubeClient:          cfg.KubeClient,
		remoteExecutor:      cfg.RemoteExecutor,
		auth:                cfg.Auth,
		wsAllowedOrigins:    append([]string(nil), cfg.WSAllowedOrigins...),
		activityTracker:     NewSandboxActivityTracker(),
		sessionStore:        cfg.SessionStore,
		drainTimeout:        cfg.DrainTimeout,
		propagationDelay:    cfg.PropagationDelay,
		sessions:            make(map[string]*activeSession),
		credentialStore:     cfg.CredentialStore,
		providerHandler:     cfg.ProviderHandler,
		anthropicHandler:    cfg.AnthropicHandler,
		brokerState:         cfg.BrokerState,
		identityStore:       cfg.IdentityStore,
		tenantPolicyManager: cfg.TenantPolicyManager,
		userGetter:          cfg.UserGetter,
		credentialHandlers:  cfg.Credentials,
		providerCredentials: cfg.ProviderCredentials,
		gitCredentials:      cfg.GitCredentials,
		gitBrokerHandler:    cfg.GitBrokerHandler,
		brokerCapabilities:  cfg.BrokerCapabilities,
		githubOAuthHandlers: cfg.GitHubOAuthHandlers,
		storageReady:        cfg.StorageReady,
		rateLimiter:         cfg.RateLimiter,
		metrics:             cfg.Metrics,
	}

	if s.userGetter == nil && cfg.IdentityStore != nil {
		s.userGetter = cfg.IdentityStore
	}

	if s.rateLimiter != nil {
		s.readRateLimiter = s.rateLimiter
		s.writeRateLimiter = s.rateLimiter
	} else {
		s.readRateLimiter = NewRateLimiter(rate.Limit(10.0), 40) // 600 RPM, burst 40
		s.writeRateLimiter = NewRateLimiter(rate.Limit(2.0), 15) // 120 RPM, burst 15
		s.rateLimiter = s.writeRateLimiter
	}
	s.sessionIssueLimiter = NewRateLimiter(rate.Every(6*time.Second), 1)

	s.handlers = NewHandlers(cfg.Client, cfg.KubeClient, cfg.RemoteExecutor)
	if cfg.ProviderCredentials != nil || cfg.BrokerCapabilities != nil {
		s.handlers.SetProviderServices(cfg.ProviderCredentials, cfg.BrokerCapabilities)
	}
	if cfg.GitCredentials != nil {
		s.handlers.SetGitCredentials(cfg.GitCredentials)
	}
	var nsStore NamespaceMembershipStore
	if cfg.IdentityStore != nil {
		if reader, ok := cfg.IdentityStore.(ExternalIdentityReader); ok {
			s.handlers.SetExternalIdentityReader(reader)
		}
		s.identityHandlers = NewIdentityHandlers(cfg.IdentityStore)
		s.identityHandlers.SetProvisioning(cfg.UserProvisioner, cfg.PersonalTenantAdmission)
		if cfg.TenantPolicyManager != nil {
			s.identityHandlers.SetTenantPolicyManager(cfg.TenantPolicyManager)
		}
		if configuredNSStore, ok := cfg.IdentityStore.(NamespaceMembershipStore); ok {
			nsStore = configuredNSStore
			s.handlers.SetUserNamespacesReader(configuredNSStore)
		}
		s.authSessionHandlers = NewAuthSessionHandlers(cfg.IdentityStore)
		if deleter, ok := cfg.IdentityStore.(accountDeletionStore); ok {
			s.authSessionHandlers.SetAccountDeletion(deleter, cfg.Client, provisioning.SystemNamespace)
		}
		s.wsTicketHandlers = NewWSTicketHandlers(cfg.IdentityStore, s)
	}
	s.namespaceHandlers = NewNamespaceHandlers(nsStore)
	s.namespaceHandlers.SetKubernetesClient(cfg.Client, provisioning.SystemNamespace)
	s.namespaceHandlers.SetProvisioner(cfg.UserProvisioner, cfg.PersonalTenantAdmission)
	var deviceStore deviceAuthorizationStore
	if configuredDeviceStore, ok := cfg.IdentityStore.(deviceAuthorizationStore); ok {
		deviceStore = configuredDeviceStore
	}
	s.deviceAuthHandlers = NewDeviceAuthHandlers(deviceStore, cfg.CLIVerificationURI, cfg.TrustedProxyCIDRs)
	s.wsHandler = NewWSHandler(cfg.Client, s, cfg.RemoteExecutor)
	if cfg.PortForwardDialer != nil {
		s.wsHandler.SetPortForwardDialer(cfg.PortForwardDialer)
	}
	if cfg.SessionHub != nil {
		s.sessionHub = cfg.SessionHub
	} else {
		s.sessionHub = NewSessionHub(cfg.RemoteExecutor, cfg.SessionStore)
	}
	s.sessionHandlers = NewSessionHandlers(s, cfg.SessionStore, s.sessionHub)
	s.handlers.SetSessionTerminator(s.sessionHandlers)

	s.taskStore = cfg.TaskStore
	s.connectorStore = cfg.ConnectorStore
	catalogStore := cfg.ConnectorCatalogStore
	if catalogStore == nil {
		if cs, ok := cfg.TaskStore.(ConnectorCatalogStore); ok {
			catalogStore = cs
		}
	}
	if catalogStore != nil {
		s.catalogHandlers = NewCatalogHandlers(catalogStore, cfg.PluginArchiveCache)
	}
	if s.connectorStore != nil {
		s.connectorHandlers = NewConnectorHandlers(s.connectorStore)
		s.connectorHandlers.SetRequireCatalog(cfg.ConnectorsRequireCatalog)
		if catalogStore != nil {
			s.connectorHandlers.SetCatalogStore(catalogStore)
		}
		if sr, ok := s.connectorStore.(ConnectorSecretResolver); ok {
			s.connectorHandlers.SetSecretResolver(sr)
		}
		if cfg.ConnectorOAuthStore != nil {
			s.connectorHandlers.SetOAuthStore(cfg.ConnectorOAuthStore)
		} else if os, ok := s.connectorStore.(ConnectorOAuthStore); ok {
			s.connectorHandlers.SetOAuthStore(os)
		}
		if s.catalogHandlers != nil {
			if cos, ok := cfg.ConnectorOAuthStore.(CatalogOAuthClientStore); ok {
				s.catalogHandlers.SetOAuthClientStore(cos)
			} else if cos, ok := s.connectorStore.(CatalogOAuthClientStore); ok {
				s.catalogHandlers.SetOAuthClientStore(cos)
			}
		}
		s.connectorHandlers.SetOAuthConfig(cfg.OAuthCallbackURL, cfg.OAuthUIRedirectURL)
		s.connectorHandlers.SetOAuthUIRedirectAllowlist(cfg.OAuthUIRedirectAllowlist)
	}
	if s.taskStore != nil {
		if cfg.TaskDispatcher != nil {
			s.taskDispatcher = cfg.TaskDispatcher
		} else {
			s.taskDispatcher = NewTaskDispatcher(s.taskStore, s.client, cfg.RemoteExecutor, "")
		}
		if s.taskDispatcher.activity == nil {
			s.taskDispatcher.activity = s.activityTracker
		}
		if s.taskDispatcher.kubeClient == nil && s.kubeClient != nil {
			s.taskDispatcher.SetKubeClient(s.kubeClient)
		}
		if s.taskDispatcher.pluginCache == nil {
			if cfg.PluginArchiveCache != nil {
				s.taskDispatcher.SetPluginCache(cfg.PluginArchiveCache)
			} else if s.catalogHandlers != nil && s.catalogHandlers.cache != nil {
				s.taskDispatcher.SetPluginCache(s.catalogHandlers.cache)
			}
		}
		if s.taskDispatcher.catalogStore == nil && catalogStore != nil {
			s.taskDispatcher.SetCatalogStore(catalogStore)
		}
		if s.taskDispatcher.inputs == nil {
			s.taskDispatcher.inputs = &execInputRouter{}
		}
		if ls, ok := s.taskStore.(interface{ ListenURL() string }); ok {
			if listenURL := ls.ListenURL(); listenURL != "" {
				s.approvalNotifier = connectors.NewApprovalNotifier(nil)
				s.approvalListenURL = listenURL
				if s.taskDispatcher.inputNotifier == nil {
					s.taskDispatcher.SetInputNotifier(store.NewInputNotifier(store.InputNotifierConfig{
						DSN:         listenURL,
						OnNotify:    s.taskDispatcher.HandleInputNotification,
						OnReconnect: s.taskDispatcher.ReconcileWaitingInputs,
					}))
				}
			}
		}
		if s.providerCredentials != nil || s.brokerCapabilities != nil {
			s.taskDispatcher.SetCredentials(s.providerCredentials, s.brokerCapabilities)
		}
		if cfg.ConnectorCapabilities != nil {
			s.taskDispatcher.SetConnectorStore(cfg.ConnectorCapabilities)
		}
		if cfg.PlatformMCPCapabilities != nil {
			s.taskDispatcher.SetPlatformMCPStore(cfg.PlatformMCPCapabilities)
		}
		if cfg.PlatformMCPURL != "" {
			s.taskDispatcher.SetPlatformMCPURL(cfg.PlatformMCPURL)
		}
		if cfg.HarnessStore != nil {
			s.taskDispatcher.SetHarnesses(cfg.HarnessStore)
		} else if hr, ok := s.taskStore.(HarnessReader); ok {
			s.taskDispatcher.SetHarnesses(hr)
		}
		s.taskDispatcher.SetCustomHarnesses(cfg.CustomHarnesses)
		if pis, ok := s.identityStore.(platformInstructionsStore); ok {
			s.taskDispatcher.SetPlatformInstructionsStore(pis)
		}
		s.taskHandlers = NewTaskHandlers(s, s.taskStore, s.taskDispatcher)
		if s.taskDispatcher != nil && s.taskDispatcher.inputs != nil {
			s.taskHandlers.inputs = s.taskDispatcher.inputs
		} else {
			s.taskHandlers.inputs = &execInputRouter{}
		}
		s.taskHandlers.activity = s.activityTracker
		if s.taskDispatcher != nil && s.taskHandlers.coldResume == nil {
			s.taskHandlers.coldResume = s.taskDispatcher.ResumeDetachedExecution
		}
		if cfg.HarnessStore != nil {
			s.taskHandlers.SetHarnesses(cfg.HarnessStore, cfg.CustomHarnesses)
		} else if hr, ok := s.taskStore.(HarnessReader); ok {
			s.taskHandlers.SetHarnesses(hr, cfg.CustomHarnesses)
		}
		if budgetStore, ok := s.taskStore.(TaskBudgetStore); ok {
			type budgetExceedNotifier interface {
				BudgetExceedTaskExecution(taskID, reason string)
			}
			var onExceeded func(taskID, execID, reason string)
			if notifier, ok := any(s.taskDispatcher).(budgetExceedNotifier); ok {
				onExceeded = func(taskID, _ string, reason string) {
					notifier.BudgetExceedTaskExecution(taskID, reason)
				}
			}
			enforcer := NewBudgetEnforcer(BudgetEnforcerConfig{
				Store:            budgetStore,
				OnBudgetExceeded: onExceeded,
			})
			type budgetEnforcerSetter interface {
				SetBudgetEnforcer(*BudgetEnforcer)
			}
			if setter, ok := s.providerHandler.(budgetEnforcerSetter); ok {
				setter.SetBudgetEnforcer(enforcer)
			}
			if setter, ok := s.anthropicHandler.(budgetEnforcerSetter); ok {
				setter.SetBudgetEnforcer(enforcer)
			}
		}
	}
	if cfg.HarnessStore != nil {
		s.harnessHandlers = NewHarnessHandlers(cfg.HarnessStore)
		s.harnessHandlers.SetCustomConfig(cfg.CustomHarnesses)
	} else if hs, ok := s.taskStore.(store.HarnessStore); ok {
		s.harnessHandlers = NewHarnessHandlers(hs)
		s.harnessHandlers.SetCustomConfig(cfg.CustomHarnesses)
	}

	var agentReader AgentReader
	if ar, ok := cfg.TaskStore.(AgentReader); ok {
		agentReader = ar
	}
	var harnessReader HarnessReader
	if cfg.HarnessStore != nil {
		harnessReader = cfg.HarnessStore
	} else if hr, ok := s.taskStore.(HarnessReader); ok {
		harnessReader = hr
	}
	if agentReader != nil || harnessReader != nil || cfg.CustomHarnesses.Enabled {
		s.handlers.SetAgentServices(agentReader, harnessReader, cfg.CustomHarnesses)
	}
	if tws, ok := s.taskStore.(threadWarmStateSync); ok {
		s.handlers.SetThreadWarmStateSync(tws, 5*time.Minute)
	}
	if hl, ok := harnessReader.(HarnessLister); ok && cfg.ImagePrePull.Enabled && s.client != nil {
		s.imagePrePuller = NewImagePrePuller(s.client, hl, cfg.ImagePrePull)
		if s.harnessHandlers != nil {
			s.harnessHandlers.SetOnMutate(s.imagePrePuller.Trigger)
		}
	}

	r := chi.NewRouter()
	r.Use(wsTicketRequestScrubMiddleware)
	r.Use(middleware.CleanPath)
	r.Use(telemetry.TracingMiddleware(otel.Tracer("buddy-api"), otel.GetTextMapPropagator(), chiRoutePattern))
	if s.metrics != nil {
		r.Use(s.metrics.HTTPMiddleware(chiRoutePattern))
	}
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gateway route not found", http.StatusNotFound)
	})

	// Unauthenticated health endpoints
	r.HandleFunc("/readyz", s.readyzHandler)
	r.HandleFunc("/livez", s.livezHandler)
	r.HandleFunc("/readyz/broker", s.brokerReadyHandler)
	if s.gitBrokerHandler != nil {
		r.Handle(gitbroker.RedeemPath, s.gitBrokerHandler)
		r.Handle(gitbroker.CompletePath, s.gitBrokerHandler)
	}
	trustedProxies, _ := ParseTrustedProxyCIDRs(cfg.TrustedProxyCIDRs)
	unauthRateLimit := func(next http.Handler) http.Handler {
		return RateLimitMiddlewareWithProxies(s.readRateLimiter, s.writeRateLimiter, trustedProxies, next)
	}
	r.With(unauthRateLimit).Post("/api/v1/auth/device/authorizations", s.deviceAuthHandlers.Create)
	r.With(unauthRateLimit).Post("/api/v1/auth/device/token", s.deviceAuthHandlers.Poll)
	r.With(unauthRateLimit).Get("/api/v1/invitations/verify", s.namespaceHandlers.VerifyInvitation)
	if s.connectorHandlers != nil {
		r.With(unauthRateLimit).Get(connectors.OAuthWellKnownClientMetadata, s.connectorHandlers.OAuthClientMetadataHandler)
		r.With(unauthRateLimit).Get("/api/v1/connectors/oauth/launch", s.connectorHandlers.OAuthLaunchHandler)
		r.With(unauthRateLimit).Get("/api/v1/connectors/oauth/callback", s.connectorHandlers.OAuthCallbackHandler)
	}
	if s.githubOAuthHandlers != nil {
		s.githubOAuthHandlers.Routes(r, s.rateLimiter)
	} else {
		registerUnavailableGitHubOAuthRoutes(r)
	}

	// Model provider proxy routes
	s.registerProviderRoutes(r)

	// Configure and register OpenAPI 3.1 & interactive docs
	humaConfig := NewHumaConfig()
	docRouter := chi.NewRouter()
	humaAPI := humachi.New(docRouter, humaConfig)
	RegisterOpenAPIOperations(humaAPI)
	s.humaAPI = humaAPI
	s.router = r

	// Mount OpenAPI and interactive documentation endpoints
	r.Handle("/openapi.json", docRouter)
	r.Handle("/openapi.yaml", docRouter)
	r.Handle("/docs", docRouter)
	r.Handle("/schemas/*", docRouter)

	// Sandbox subrouter
	sandboxRouter := chi.NewRouter()
	sandboxRouter.Post("/", s.handlers.CreateSandboxHandler)
	sandboxRouter.Get("/", s.handlers.ListSandboxesHandler)
	sandboxRouter.Route("/{name}", func(sbx chi.Router) {
		sbx.Get("/", s.handlers.GetSandboxHandler)
		sbx.Delete("/", s.handlers.DeleteSandboxHandler)
		sbx.Post("/suspend", func(w http.ResponseWriter, req *http.Request) {
			s.handlers.SetSandboxSuspensionHandler(w, req, true)
		})
		sbx.Post("/resume", func(w http.ResponseWriter, req *http.Request) {
			s.handlers.SetSandboxSuspensionHandler(w, req, false)
		})
		sbx.Get("/logs", s.handlers.LogsHandler)
		sbx.Get("/diagnostics", s.handlers.GetSandboxDiagnosticsHandler)
		sbx.Post("/upload", s.handlers.UploadHandler)
		sbx.Get("/download", s.handlers.DownloadHandler)
		sbx.Route("/files", func(files chi.Router) {
			files.Get("/", s.handlers.ListFilesHandler)
			files.Delete("/", s.handlers.DeleteFileHandler)
			files.Get("/content", s.handlers.ReadFileHandler)
			files.Put("/content", s.handlers.WriteFileHandler)
			files.Post("/mkdir", s.handlers.MkdirHandler)
		})
		sbx.Get("/exec", s.wsHandler.ExecHandler)
		sbx.Get("/portforward", s.wsHandler.PortForwardHandler)

		// Sessions under sandbox
		sbx.Route("/sessions", func(sess chi.Router) {
			sess.Post("/", func(w http.ResponseWriter, req *http.Request) {
				s.sessionHandlers.CreateSession(w, req, chi.URLParam(req, "name"))
			})
			sess.Get("/", func(w http.ResponseWriter, req *http.Request) {
				s.sessionHandlers.ListSessions(w, req, chi.URLParam(req, "name"))
			})
			sess.Route("/{sessionID}", func(singleSess chi.Router) {
				singleSess.Get("/", func(w http.ResponseWriter, req *http.Request) {
					s.sessionHandlers.GetSession(w, req, chi.URLParam(req, "name"), chi.URLParam(req, "sessionID"))
				})
				singleSess.Delete("/", func(w http.ResponseWriter, req *http.Request) {
					s.sessionHandlers.DeleteSession(w, req, chi.URLParam(req, "name"), chi.URLParam(req, "sessionID"))
				})
				singleSess.Get("/stream", func(w http.ResponseWriter, req *http.Request) {
					s.sessionHandlers.StreamSession(w, req, chi.URLParam(req, "name"), chi.URLParam(req, "sessionID"))
				})
			})
		})
	})
	s.sandboxRouter = sandboxRouter

	// API v1 routes wrapped in Auth and RateLimiter
	r.Route("/api/v1", func(sub chi.Router) {
		sub.Use(func(next http.Handler) http.Handler {
			audited := next
			if recorder, ok := s.identityStore.(namespaceAuditRecorder); ok {
				audited = NamespaceAuditMiddleware(recorder, next)
			}
			handler := RateLimitMiddlewareWithProxies(s.readRateLimiter, s.writeRateLimiter, trustedProxies, SessionRoutePolicy(s.identityStore, audited))
			handler = AuthMiddleware(cfg.Auth, handler)
			return wsTicketOriginMiddleware(s.wsHandler.checkOrigin, handler)
		})

		// 1. Identity / Whoami
		sub.Get("/auth/whoami", s.handlers.WhoAmIHandler)
		if s.identityHandlers != nil {
			sub.Get("/auth/tokens", s.identityHandlers.ListOwnTokens)
			sub.Delete("/auth/tokens/{tokenID}", s.identityHandlers.RevokeOwnToken)
		}
		if s.authSessionHandlers != nil {
			sub.With(func(next http.Handler) http.Handler { return RateLimitMiddleware(s.sessionIssueLimiter, next) }).Post("/auth/sessions", s.authSessionHandlers.Create)
			sub.Delete("/auth/sessions/current", s.authSessionHandlers.RevokeCurrent)
			sub.Delete("/auth/me", s.authSessionHandlers.DeleteCurrentAccount)
		}
		sub.Post("/auth/device/authorizations/inspect", s.deviceAuthHandlers.Inspect)
		sub.Post("/auth/device/authorizations/approve", s.deviceAuthHandlers.Approve)
		sub.Post("/auth/device/authorizations/deny", s.deviceAuthHandlers.Deny)
		if s.wsTicketHandlers != nil {
			sub.Post("/ws-tickets", s.wsTicketHandlers.Issue)
		}

		// 2. Admin users
		sub.Route("/admin/users", func(users chi.Router) {
			users.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					actor, ok := PrincipalFromContext(r.Context())
					if !ok || actor.Role != roleAdmin {
						http.Error(w, "Forbidden", http.StatusForbidden)
						return
					}
					next.ServeHTTP(w, r)
				})
			})
			users.Get("/", func(w http.ResponseWriter, r *http.Request) {
				if s.identityHandlers == nil {
					http.NotFound(w, r)
					return
				}
				s.identityHandlers.ListUsers(w, r)
			})
			users.Post("/", func(w http.ResponseWriter, r *http.Request) {
				if s.identityHandlers == nil {
					http.NotFound(w, r)
					return
				}
				actor, _ := PrincipalFromContext(r.Context())
				s.identityHandlers.CreateUser(w, r, actor.ID)
			})
			users.Route("/{id}", func(user chi.Router) {
				user.Use(func(next http.Handler) http.Handler {
					return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						id := chi.URLParam(r, "id")
						if !userIDPattern.MatchString(id) {
							http.NotFound(w, r)
							return
						}
						next.ServeHTTP(w, r)
					})
				})
				user.Patch("/", func(w http.ResponseWriter, r *http.Request) {
					if s.identityHandlers == nil {
						http.NotFound(w, r)
						return
					}
					actor, _ := PrincipalFromContext(r.Context())
					s.identityHandlers.UpdateStatus(w, r, actor.ID, chi.URLParam(r, "id"))
				})
				user.Patch("/role", func(w http.ResponseWriter, r *http.Request) {
					if s.identityHandlers == nil {
						http.NotFound(w, r)
						return
					}
					actor, _ := PrincipalFromContext(r.Context())
					s.identityHandlers.UpdateRole(w, r, actor.ID, chi.URLParam(r, "id"))
				})
				user.Patch("/quota", func(w http.ResponseWriter, r *http.Request) {
					if s.identityHandlers == nil {
						http.NotFound(w, r)
						return
					}
					actor, _ := PrincipalFromContext(r.Context())
					s.identityHandlers.UpdateQuota(w, r, actor.ID, chi.URLParam(r, "id"))
				})
				user.Post("/tokens", func(w http.ResponseWriter, r *http.Request) {
					if s.identityHandlers == nil {
						http.NotFound(w, r)
						return
					}
					actor, _ := PrincipalFromContext(r.Context())
					s.identityHandlers.IssueToken(w, r, actor.ID, chi.URLParam(r, "id"))
				})
				user.Delete("/tokens/{tokenID}", func(w http.ResponseWriter, r *http.Request) {
					if s.identityHandlers == nil {
						http.NotFound(w, r)
						return
					}
					actor, _ := PrincipalFromContext(r.Context())
					s.identityHandlers.RevokeToken(w, r, actor.ID, chi.URLParam(r, "id"), chi.URLParam(r, "tokenID"))
				})
				user.HandleFunc("/sandboxes", s.adminUserSandboxesHandler)
				user.HandleFunc("/sandboxes/*", s.adminUserSandboxesHandler)
			})
		})
		sub.Get("/admin/provisioning/{operationID}", func(w http.ResponseWriter, req *http.Request) {
			if s.identityHandlers == nil {
				http.NotFound(w, req)
				return
			}
			s.identityHandlers.ProvisioningStatus(w, req)
		})

		sub.Route("/admin/settings", func(settings chi.Router) {
			settings.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					actor, ok := PrincipalFromContext(r.Context())
					if !ok || actor.Role != roleAdmin {
						http.Error(w, "Forbidden", http.StatusForbidden)
						return
					}
					next.ServeHTTP(w, r)
				})
			})
			settings.Get("/", func(w http.ResponseWriter, r *http.Request) {
				if s.identityHandlers == nil {
					http.NotFound(w, r)
					return
				}
				s.identityHandlers.GetSystemSettings(w, r)
			})
			settings.Patch("/", func(w http.ResponseWriter, r *http.Request) {
				if s.identityHandlers == nil {
					http.NotFound(w, r)
					return
				}
				actor, _ := PrincipalFromContext(r.Context())
				s.identityHandlers.UpdateSystemSettings(w, r, actor.ID)
			})
		})

		sub.Route("/admin/platform-instructions", func(pi chi.Router) {
			pi.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					actor, ok := PrincipalFromContext(r.Context())
					if !ok || actor.Role != roleAdmin {
						http.Error(w, "Forbidden", http.StatusForbidden)
						return
					}
					next.ServeHTTP(w, r)
				})
			})
			pi.Get("/", func(w http.ResponseWriter, r *http.Request) {
				if s.identityHandlers == nil {
					http.NotFound(w, r)
					return
				}
				s.identityHandlers.GetPlatformInstructions(w, r)
			})
			pi.Put("/", func(w http.ResponseWriter, r *http.Request) {
				if s.identityHandlers == nil {
					http.NotFound(w, r)
					return
				}
				actor, _ := PrincipalFromContext(r.Context())
				s.identityHandlers.UpdatePlatformInstructions(w, r, actor.ID)
			})
			pi.Post("/reset", func(w http.ResponseWriter, r *http.Request) {
				if s.identityHandlers == nil {
					http.NotFound(w, r)
					return
				}
				actor, _ := PrincipalFromContext(r.Context())
				s.identityHandlers.ResetPlatformInstructions(w, r, actor.ID)
			})
		})

		sub.Route("/admin/namespaces", func(adminNS chi.Router) {
			adminNS.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					actor, ok := PrincipalFromContext(r.Context())
					if !ok || actor.Role != roleAdmin {
						http.Error(w, "Forbidden", http.StatusForbidden)
						return
					}
					next.ServeHTTP(w, r)
				})
			})
			adminNS.Route("/{namespace}/policy", func(policy chi.Router) {
				policy.Get("/", func(w http.ResponseWriter, r *http.Request) {
					if s.identityHandlers == nil {
						http.NotFound(w, r)
						return
					}
					s.identityHandlers.GetNamespacePolicy(w, r, chi.URLParam(r, "namespace"))
				})
				policy.Patch("/", func(w http.ResponseWriter, r *http.Request) {
					if s.identityHandlers == nil {
						http.NotFound(w, r)
						return
					}
					actor, _ := PrincipalFromContext(r.Context())
					s.identityHandlers.UpdateNamespacePolicy(w, r, actor.ID, chi.URLParam(r, "namespace"))
				})
				policy.Delete("/", func(w http.ResponseWriter, r *http.Request) {
					if s.identityHandlers == nil {
						http.NotFound(w, r)
						return
					}
					actor, _ := PrincipalFromContext(r.Context())
					s.identityHandlers.ResetNamespacePolicy(w, r, actor.ID, chi.URLParam(r, "namespace"))
				})
			})
		})

		// 2b. Admin harnesses
		sub.Get("/admin/agents", s.adminResources)
		sub.Get("/admin/tasks", s.adminResources)
		if s.catalogHandlers != nil {
			sub.Mount("/admin/connector-catalog", s.catalogHandlers.AdminRouter())
		}
		sub.Route("/admin/harnesses", func(harnesses chi.Router) {
			harnesses.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					actor, ok := PrincipalFromContext(r.Context())
					if !ok || actor.Role != roleAdmin {
						http.Error(w, "Forbidden", http.StatusForbidden)
						return
					}
					next.ServeHTTP(w, r)
				})
			})
			harnesses.Get("/", func(w http.ResponseWriter, r *http.Request) {
				if s.harnessHandlers == nil {
					http.NotFound(w, r)
					return
				}
				s.harnessHandlers.ListHarnesses(w, r)
			})
			harnesses.Post("/", func(w http.ResponseWriter, r *http.Request) {
				if s.harnessHandlers == nil {
					http.NotFound(w, r)
					return
				}
				actor, _ := PrincipalFromContext(r.Context())
				s.harnessHandlers.CreateHarness(w, r, actor.ID)
			})
			harnesses.Get("/{id}", func(w http.ResponseWriter, r *http.Request) {
				if s.harnessHandlers == nil {
					http.NotFound(w, r)
					return
				}
				s.harnessHandlers.GetHarness(w, r, chi.URLParam(r, "id"))
			})
			harnesses.Patch("/{id}", func(w http.ResponseWriter, r *http.Request) {
				if s.harnessHandlers == nil {
					http.NotFound(w, r)
					return
				}
				actor, _ := PrincipalFromContext(r.Context())
				s.harnessHandlers.UpdateHarness(w, r, actor.ID, chi.URLParam(r, "id"))
			})
			harnesses.Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
				if s.harnessHandlers == nil {
					http.NotFound(w, r)
					return
				}
				actor, _ := PrincipalFromContext(r.Context())
				s.harnessHandlers.DeleteHarness(w, r, actor.ID, chi.URLParam(r, "id"))
			})
		})

		// 3. Credentials
		if s.credentialHandlers != nil {
			if ch, ok := s.credentialHandlers.(*CredentialHandlers); ok {
				sub.Mount("/credentials", ch.CredentialRouter())
				sub.Mount("/git-credentials", ch.GitCredentialRouter())
			} else {
				sub.Mount("/credentials", s.credentialHandlers)
				sub.Mount("/git-credentials", s.credentialHandlers)
			}
		}

		// 4. Tasks, Executions, Agent Profiles, Harnesses, Threads
		listPublicHarnesses := func(w http.ResponseWriter, r *http.Request) {
			if s.harnessHandlers == nil {
				http.NotFound(w, r)
				return
			}
			s.harnessHandlers.ListPublicHarnesses(w, r)
		}
		sub.Get("/harnesses", listPublicHarnesses)
		sub.Get("/harnesses/", listPublicHarnesses)
		if s.taskHandlers != nil {
			sub.Mount("/tasks", s.taskHandlers.TaskRouter())
			sub.Mount("/executions", s.taskHandlers.ExecutionRouter())
			sub.Mount("/agents", s.taskHandlers.AgentRouter())
			sub.Mount("/skills", s.taskHandlers.SkillRouter())
			sub.Mount("/threads", s.taskHandlers.ThreadRouter())
			sub.Mount("/schedules", s.taskHandlers.ScheduleRouter())
		}
		if s.catalogHandlers != nil {
			sub.Mount("/connector-catalog", s.catalogHandlers.PublicRouter())
		}
		if s.connectorHandlers != nil {
			sub.Mount("/connector-credentials", s.connectorHandlers.CredentialRouter())
			sub.Mount("/connectors", s.connectorHandlers.ConnectorRouter())
			sub.Mount("/connector-bindings", s.connectorHandlers.BindingRouter())
			sub.Mount("/connector-audit-events", s.connectorHandlers.AuditEventRouter())
		}

		// 5. Sandboxes & Overview
		sub.Mount("/sandboxes", sandboxRouter)
		sub.Get("/overview", s.OverviewHandler)

		// 6. Namespaces, Memberships & Invitations
		sub.Route("/namespaces", func(nsRouter chi.Router) {
			nsRouter.Get("/", s.namespaceHandlers.ListNamespaces)
			nsRouter.Post("/", s.namespaceHandlers.CreateNamespace)
			nsRouter.Get("/provisioning/{operationID}", s.namespaceHandlers.GetProvisioningStatus)
			nsRouter.Route("/{namespace}", func(singleNS chi.Router) {
				singleNS.Patch("/", s.namespaceHandlers.UpdateNamespace)
				singleNS.Delete("/", s.namespaceHandlers.DeleteNamespace)
				singleNS.Get("/members", s.namespaceHandlers.ListMembers)
				singleNS.Patch("/members/{userId}", s.namespaceHandlers.UpdateMemberRole)
				singleNS.Delete("/members/{userId}", s.namespaceHandlers.RemoveMember)
				singleNS.Get("/invitations", s.namespaceHandlers.ListInvitations)
				singleNS.Post("/invitations", s.namespaceHandlers.CreateInvitation)
				singleNS.Delete("/invitations/{invitationId}", s.namespaceHandlers.RevokeInvitation)
				singleNS.Get("/audit", s.namespaceHandlers.ListAuditEvents)
				singleNS.Get("/connector-approvals", s.ListConnectorApprovalsHandler)
				singleNS.Get("/connector-approvals/stream", s.StreamConnectorApprovalsHandler)
				singleNS.Post("/connector-approvals/{id}/decision", s.DecideConnectorApprovalHandler)
				singleNS.Post("/connector-approvals/{id}/reissue", s.ReissueConnectorApprovalHandler)
				singleNS.Get("/connector-grants", s.ListConnectorGrantsHandler)
				singleNS.Delete("/connector-grants/{id}", s.RevokeConnectorGrantHandler)
			})
		})
		sub.Post("/invitations/accept", s.namespaceHandlers.AcceptInvitation)
	})

	s.httpServer = &http.Server{
		Addr:    cfg.ListenAddr,
		Handler: r,
	}
	if strings.TrimSpace(cfg.PlatformMCPListenAddr) != "" && cfg.PlatformMCPHandler != nil {
		s.platformMCPServer = &http.Server{
			Addr:              strings.TrimSpace(cfg.PlatformMCPListenAddr),
			Handler:           cfg.PlatformMCPHandler,
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}

	return s
}

// SetTenantPolicyManager attaches a runtime tenant quota policy manager to the server.
func (s *Server) SetTenantPolicyManager(manager TenantPolicyManager) {
	s.tenantPolicyManager = manager
	if s.identityHandlers != nil {
		s.identityHandlers.SetTenantPolicyManager(manager)
	}
}

func (s *Server) OverviewHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return
	}

	resp := apiv1.OverviewResponse{
		Namespace:       ns,
		RecentSandboxes: []apiv1.SandboxResponse{},
	}

	if s.handlers != nil && s.handlers.client != nil {
		var sbxList sandboxesv1alpha1.SandboxList
		if err := s.handlers.client.List(r.Context(), &sbxList, client.InNamespace(ns)); err != nil {
			http.Error(w, fmt.Sprintf("Failed to list sandboxes: %v", err), http.StatusInternalServerError)
			return
		}
		resp.SandboxesTotal = len(sbxList.Items)
		mapped := make([]apiv1.SandboxResponse, 0, len(sbxList.Items))
		for i := range sbxList.Items {
			item := mapSandboxToResponse(&sbxList.Items[i])
			if strings.EqualFold(item.Phase, string(sandboxesv1alpha1.SandboxPhaseRunning)) {
				resp.SandboxesRunning++
			}
			mapped = append(mapped, item)
		}
		sort.Slice(mapped, func(i, j int) bool {
			return mapped[i].CreatedAt.After(mapped[j].CreatedAt)
		})
		const maxRecentSandboxes = 8
		if len(mapped) > maxRecentSandboxes {
			mapped = mapped[:maxRecentSandboxes]
		}
		s.handlers.enrichSandboxResponses(r.Context(), ns, mapped)
		resp.RecentSandboxes = mapped
	}

	if s.taskStore != nil {
		tasksTotal, tasksActive, agentsTotal, err := s.countOverviewTasksAndAgents(r.Context(), ns)
		if err != nil {
			http.Error(w, "Unable to load overview counts", http.StatusInternalServerError)
			return
		}
		resp.TasksTotal = tasksTotal
		resp.TasksActive = tasksActive
		resp.AgentsTotal = agentsTotal
		series, err := s.loadOverviewSeries24h(r.Context(), ns)
		if err != nil {
			http.Error(w, "Unable to load overview series", http.StatusInternalServerError)
			return
		}
		resp.Series24h = series
	}

	type nsCredLister interface {
		ListInNamespace(context.Context, string, string) ([]credentials.Metadata, error)
	}
	var credLister nsCredLister
	if s.providerCredentials != nil {
		credLister = s.providerCredentials
	} else if s.handlers != nil && s.handlers.providerCredentials != nil {
		if lister, ok := s.handlers.providerCredentials.(nsCredLister); ok {
			credLister = lister
		}
	}
	if credLister != nil {
		creds, err := credLister.ListInNamespace(r.Context(), principal.ID, ns)
		if err != nil {
			http.Error(w, "Unable to load overview credential count", http.StatusInternalServerError)
			return
		}
		resp.CredentialsTotal = len(creds)
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) loadOverviewSeries24h(ctx context.Context, ns string) ([]apiv1.OverviewSeriesPoint, error) {
	type overviewSeriesLister interface {
		ListOverviewSeries24h(context.Context, string) ([]store.OverviewSeriesPoint, error)
	}
	if lister, ok := s.taskStore.(overviewSeriesLister); ok {
		rows, err := lister.ListOverviewSeries24h(ctx, ns)
		if err != nil {
			return nil, err
		}
		out := make([]apiv1.OverviewSeriesPoint, 0, len(rows))
		for _, r := range rows {
			out = append(out, apiv1.OverviewSeriesPoint{
				Timestamp: r.Timestamp,
				Tasks:     r.Tasks,
				Tokens:    r.Tokens,
			})
		}
		return out, nil
	}
	nowHour := time.Now().UTC().Truncate(time.Hour)
	out := make([]apiv1.OverviewSeriesPoint, 24)
	for i := range 24 {
		out[i] = apiv1.OverviewSeriesPoint{
			Timestamp: nowHour.Add(time.Duration(i-23) * time.Hour),
		}
	}
	tasks, err := s.taskStore.ListTasks(ctx, store.TaskFilter{Namespace: ns})
	if err != nil {
		return nil, err
	}
	start := out[0].Timestamp
	for _, t := range tasks {
		bucket := t.CreatedAt.UTC().Truncate(time.Hour)
		if bucket.Before(start) || bucket.After(nowHour) {
			continue
		}
		idx := int(bucket.Sub(start) / time.Hour)
		if idx >= 0 && idx < len(out) {
			out[idx].Tasks++
			out[idx].Tokens += t.UsedInputTokens + t.UsedOutputTokens + t.UsedCachedTokens
		}
	}
	return out, nil
}

func (s *Server) countOverviewTasksAndAgents(ctx context.Context, ns string) (tasksTotal, tasksActive, agentsTotal int, err error) {
	type overviewCounter interface {
		CountOverview(context.Context, string) (int, int, int, error)
	}
	if counter, ok := s.taskStore.(overviewCounter); ok {
		return counter.CountOverview(ctx, ns)
	}
	tasks, err := s.taskStore.ListTasks(ctx, store.TaskFilter{Namespace: ns})
	if err != nil {
		return 0, 0, 0, err
	}
	tasksTotal = len(tasks)
	const (
		statusPending = "pending"
		statusRunning = "running"
	)
	for i := range tasks {
		if tasks[i].Status == statusPending || tasks[i].Status == statusRunning {
			tasksActive++
		}
	}
	agentList, err := s.taskStore.ListAgents(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	viewer := identity.Principal{ID: "overview", Role: identity.RoleUser}
	for i := range agentList {
		if agents.CanViewAgent(viewer, ns, &agentList[i]) {
			agentsTotal++
		}
	}
	return tasksTotal, tasksActive, agentsTotal, nil
}

func (s *Server) adminUserSandboxesHandler(w http.ResponseWriter, r *http.Request) {
	if s.userGetter == nil && s.identityStore == nil {
		http.NotFound(w, r)
		return
	}
	userID := chi.URLParam(r, "id")
	if !userIDPattern.MatchString(userID) {
		http.NotFound(w, r)
		return
	}
	target, err := s.getUser(r.Context(), userID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	subPath := "/" + chi.URLParam(r, "*")
	rctx := chi.NewRouteContext()
	targetCtx := context.WithValue(WithTenantNamespace(WithPrincipal(r.Context(), target.Principal), target.Namespace), chi.RouteCtxKey, rctx)
	copyReq := r.Clone(targetCtx)
	copyReq.URL.Path = subPath
	copyReq.URL.RawPath = subPath
	s.sandboxRouter.ServeHTTP(w, copyReq)
}

func (s *Server) getUser(ctx context.Context, userID string) (identity.User, error) {
	if s.userGetter != nil {
		return s.userGetter.GetUser(ctx, userID)
	}
	if s.identityStore != nil {
		return s.identityStore.GetUser(ctx, userID)
	}
	return identity.User{}, errors.New("identity store unavailable")
}

func (s *Server) registerProviderRoutes(r chi.Router) {
	if s.credentialStore != nil && s.providerCredentials != nil && s.brokerCapabilities != nil && s.brokerState != nil {
		provider := s.providerHandler
		if provider == nil {
			provider = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "Provider service unavailable", http.StatusServiceUnavailable)
			})
		}
		r.Handle(providerOpenAIBasePrefix+"*", s.credentialStore.authenticateCapability(provider, s.brokerCapabilities, s.providerCredentials, s.brokerState))
		anthropic := s.anthropicHandler
		if anthropic == nil {
			anthropic = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "Provider service unavailable", http.StatusServiceUnavailable)
			})
		}
		r.Handle(providerAnthropicMessagesPath, s.credentialStore.authenticateCapability(anthropic, s.brokerCapabilities, s.providerCredentials, s.brokerState))
	}
}

func registerUnavailableGitHubOAuthRoutes(r chi.Router) {
	unavailable := func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "GitHub sign-in is unavailable", http.StatusServiceUnavailable)
	}
	r.Post("/api/v1/auth/github/transactions", unavailable)
	r.Get("/api/v1/auth/github/callback", unavailable)
	r.Post("/api/v1/auth/handoffs/exchange", unavailable)
	r.Get("/api/v1/auth/login-attempts/{attemptID}", unavailable)
	r.Post("/api/v1/auth/login-attempts/{attemptID}/complete", unavailable)
}

// SetPortForwardDialer sets a custom dialer on the WebSocket handler.
func (s *Server) SetPortForwardDialer(d PortForwardDialer) {
	s.wsHandler.SetPortForwardDialer(d)
}

// IsDraining returns true if the server is in graceful shutdown mode.
func (s *Server) IsDraining() bool {
	return s.isDraining.Load()
}

// Start initiates listening.
func (s *Server) Start() error {
	s.startTokenMonitor()
	defer s.stopTokenMonitor()
	var platformMCPLn net.Listener
	if s.platformMCPServer != nil {
		ln, err := net.Listen("tcp", s.platformMCPServer.Addr)
		if err != nil {
			return fmt.Errorf("bind platform mcp listener %s: %w", s.platformMCPServer.Addr, err)
		}
		platformMCPLn = ln
	}
	if s.taskDispatcher != nil || s.imagePrePuller != nil {
		s.dispatcherMu.Lock()
		ctx, cancel := context.WithCancel(context.Background())
		s.dispatcherCancel = cancel
		s.dispatcherMu.Unlock()
		if s.taskDispatcher != nil {
			s.taskDispatcher.Start(ctx)
		}
		if s.imagePrePuller != nil {
			go s.imagePrePuller.Run(ctx)
		}
		if s.approvalNotifier != nil && s.approvalListenURL != "" {
			go s.approvalNotifier.RunListenLoop(ctx, s.approvalListenURL)
		}
		if as := s.approvalStore(); as != nil {
			go func() {
				ticker := time.NewTicker(30 * time.Second)
				defer ticker.Stop()
				for {
					if n, err := as.ExpireStaleToolApprovals(ctx); err != nil {
						if ctx.Err() == nil {
							slog.Warn("failed to expire stale connector tool approvals", "error", err)
						}
					} else if n > 0 {
						slog.Info("expired stale connector tool approvals", "count", n)
					}
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
				}
			}()
		}
	}
	if platformMCPLn != nil {
		go func() {
			if err := s.platformMCPServer.Serve(platformMCPLn); err != nil && err != http.ErrServerClosed {
				slog.Error("platform mcp listener terminated with error", "addr", s.platformMCPServer.Addr, "error", err)
			}
		}()
	}

	err := s.httpServer.ListenAndServe()
	if err != nil && err != http.ErrServerClosed {
		if s.platformMCPServer != nil {
			_ = s.platformMCPServer.Close()
		}
		if s.taskDispatcher != nil || s.imagePrePuller != nil {
			if s.taskDispatcher != nil {
				_ = s.taskDispatcher.Stop(context.Background())
			}
			s.dispatcherMu.Lock()
			if s.dispatcherCancel != nil {
				s.dispatcherCancel()
				s.dispatcherCancel = nil
			}
			s.dispatcherMu.Unlock()
		}
	}
	return err
}

// Shutdown executes the two-phase coordinated drain sequence (DEC-004).
func (s *Server) Shutdown(ctx context.Context) error {
	defer s.stopTokenMonitor()
	// Phase 1: Mark draining and delay to allow routing propagation
	s.isDraining.Store(true)

	select {
	case <-time.After(s.propagationDelay):
	case <-ctx.Done():
		return ctx.Err()
	}

	// Phase 2: Close HTTP listener so no new TCP handshakes occur
	_ = s.httpServer.Close()
	if s.platformMCPServer != nil {
		_ = s.platformMCPServer.Close()
	}

	if s.taskDispatcher != nil {
		_ = s.taskDispatcher.Stop(ctx)
	}
	s.dispatcherMu.Lock()
	if s.dispatcherCancel != nil {
		s.dispatcherCancel()
		s.dispatcherCancel = nil
	}
	s.dispatcherMu.Unlock()

	// Phase 3: Wait for active sessions up to DrainTimeout
	drainDone := make(chan struct{})
	go func() {
		s.sessionWg.Wait()
		close(drainDone)
	}()

	select {
	case <-drainDone:
		return nil
	case <-time.After(s.drainTimeout):
		// Drain timeout expired: force close lingering WebSocket sessions with code 1001 (Going Away)
		s.sessionsMu.Lock()
		for _, sess := range s.sessions {
			_ = sess.conn.WriteControl(
				websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseGoingAway, "gateway_draining"),
				time.Now().Add(time.Second),
			)
			sess.cancel()
		}
		s.sessionsMu.Unlock()
		return nil
	}
}

func (s *Server) registerSession(id, tokenID string, conn *websocket.Conn, cancel context.CancelFunc) {
	s.registerScopedSession(id, tokenID, "", "", conn, cancel)
}

func (s *Server) registerScopedSession(id, tokenID, userID, namespace string, conn *websocket.Conn, cancel context.CancelFunc) {
	s.sessionsMu.Lock()
	s.sessions[id] = &activeSession{
		conn:      conn,
		cancel:    cancel,
		tokenID:   tokenID,
		userID:    userID,
		namespace: namespace,
	}
	s.sessionWg.Add(1)
	s.sessionsMu.Unlock()
}

func (s *Server) startTokenMonitor() {
	checker, ok := s.identityStore.(streamTokenChecker)
	if !ok {
		return
	}
	s.tokenMonitorMu.Lock()
	if s.tokenMonitorCancel != nil {
		s.tokenMonitorMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.tokenMonitorCancel = cancel
	s.tokenMonitorMu.Unlock()
	go s.monitorSessionTokens(ctx, checker)
}

func (s *Server) stopTokenMonitor() {
	s.tokenMonitorMu.Lock()
	if s.tokenMonitorCancel != nil {
		s.tokenMonitorCancel()
		s.tokenMonitorCancel = nil
	}
	s.tokenMonitorMu.Unlock()
}

func (s *Server) monitorSessionTokens(ctx context.Context, checker streamTokenChecker) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.checkSessionTokens(ctx, checker)
		}
	}
}

func (s *Server) checkSessionTokens(parent context.Context, checker streamTokenChecker) {
	type nsKey struct{ userID, namespace string }
	s.sessionsMu.Lock()
	tokenIDs := make([]string, 0, len(s.sessions))
	seen := make(map[string]struct{}, len(s.sessions))
	nsPairs := make(map[nsKey]bool)
	for _, session := range s.sessions {
		if session.tokenID == "" {
			continue
		}
		if _, ok := seen[session.tokenID]; !ok {
			seen[session.tokenID] = struct{}{}
			tokenIDs = append(tokenIDs, session.tokenID)
		}
		if session.userID != "" && session.namespace != "" {
			nsPairs[nsKey{userID: session.userID, namespace: session.namespace}] = false
		}
	}
	s.sessionsMu.Unlock()
	if len(tokenIDs) == 0 {
		return
	}
	ctx, stop := context.WithTimeout(parent, 3*time.Second)
	states, err := checker.TokenStates(ctx, tokenIDs)
	if nsChecker, ok := checker.(streamNamespaceChecker); ok && err == nil {
		for pair := range nsPairs {
			if _, memErr := nsChecker.ResolveActiveNamespaceMembership(ctx, pair.namespace, pair.userID); memErr == nil {
				nsPairs[pair] = true
			}
		}
	}
	stop()
	_, hasNSChecker := checker.(streamNamespaceChecker)
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	for _, session := range s.sessions {
		if session.tokenID == "" {
			continue
		}
		if _, queried := seen[session.tokenID]; !queried {
			continue
		}
		active, found := states[session.tokenID]
		if err == nil && found && active {
			if !hasNSChecker || session.userID == "" || session.namespace == "" {
				continue
			}
			if nsActive, checked := nsPairs[nsKey{userID: session.userID, namespace: session.namespace}]; !checked || nsActive {
				continue
			}
		}
		_ = session.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "credential no longer valid"), time.Now().Add(time.Second))
		session.cancel()
		_ = session.conn.Close()
	}
}

func (s *Server) deregisterSession(id string) {
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	if _, ok := s.sessions[id]; ok {
		delete(s.sessions, id)
		s.sessionWg.Done()
	}
}

func (s *Server) readyzHandler(w http.ResponseWriter, r *http.Request) {
	if s.IsDraining() {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "Server is draining", http.StatusServiceUnavailable)
		return
	}
	if s.storageReady != nil {
		if err := s.storageReady(r.Context()); err != nil {
			http.Error(w, "Identity storage is unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) livezHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) brokerReadyHandler(w http.ResponseWriter, r *http.Request) {
	if s.IsDraining() || s.credentialStore == nil || s.brokerState == nil || !s.brokerState.Ready() {
		http.Error(w, "Provider broker is not ready", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}
