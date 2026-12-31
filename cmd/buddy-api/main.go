package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/controller"
	"github.com/hoangndst/buddy-sandboxes/internal/controlplane"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/gateway"
	"github.com/hoangndst/buddy-sandboxes/internal/gitbroker"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
	"github.com/hoangndst/buddy-sandboxes/internal/sessions"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
)

var scheme = runtime.NewScheme()

type runtimeConfig struct {
	databaseURL               string
	encryptionKeys            string
	activeKeyVersion          int
	hmac                      []byte
	authTokenTTL              time.Duration
	wsAllowedOrigins          []string
	personalTenantAdmission   provisioning.AdmissionConfig
	githubOAuthEnabled        bool
	githubOAuthClientID       string
	githubOAuthSecret         string
	githubAPICallbackURL      string
	githubUICallbackURL       string
	githubUICallbackAllowlist []string
	oauthUIRedirectAllowlist  []string
}

func loadRuntimeConfig(getenv func(string) string) (runtimeConfig, error) {
	config := runtimeConfig{
		databaseURL:    getenv("BUDDY_DATABASE_URL"),
		encryptionKeys: getenv("BUDDY_CREDENTIAL_ENCRYPTION_KEYS_FILE"),
		hmac:           []byte(getenv("EGRESS_GATEWAY_HMAC_SECRET")),
		authTokenTTL:   identity.LoginTokenLifetime,
	}
	tokenTTL, err := loadAuthTokenTTL(getenv)
	if err != nil {
		return runtimeConfig{}, err
	}
	config.authTokenTTL = tokenTTL
	origins, err := parseWSAllowedOrigins(getenv("BUDDY_WS_ALLOWED_ORIGINS"))
	if err != nil {
		return runtimeConfig{}, err
	}
	config.wsAllowedOrigins = origins
	config.personalTenantAdmission, err = loadPersonalTenantAdmission(getenv)
	if err != nil {
		return runtimeConfig{}, err
	}
	config.githubOAuthEnabled, err = strconv.ParseBool(strings.TrimSpace(getenv("BUDDY_GITHUB_SIGNIN_ENABLED")))
	if err != nil && strings.TrimSpace(getenv("BUDDY_GITHUB_SIGNIN_ENABLED")) != "" {
		return runtimeConfig{}, fmt.Errorf("BUDDY_GITHUB_SIGNIN_ENABLED must be a boolean")
	}
	config.githubOAuthClientID = strings.TrimSpace(getenv("BUDDY_GITHUB_OAUTH_CLIENT_ID"))
	config.githubOAuthSecret = strings.TrimSpace(getenv("BUDDY_GITHUB_OAUTH_CLIENT_SECRET"))
	config.githubAPICallbackURL = strings.TrimSpace(getenv("BUDDY_GITHUB_API_CALLBACK_URL"))
	config.githubUICallbackURL = strings.TrimSpace(getenv("BUDDY_GITHUB_UI_CALLBACK_URL"))
	if rawAllowlist := strings.TrimSpace(getenv("BUDDY_GITHUB_UI_CALLBACK_ALLOWLIST")); rawAllowlist != "" {
		allowlist := strings.Split(rawAllowlist, ",")
		if _, err := gateway.ParseUICallbackAllowlist(allowlist); err != nil {
			return runtimeConfig{}, fmt.Errorf("invalid BUDDY_GITHUB_UI_CALLBACK_ALLOWLIST: %w", err)
		}
		config.githubUICallbackAllowlist = allowlist
	}
	if (config.githubOAuthClientID == "") != (config.githubOAuthSecret == "") {
		return runtimeConfig{}, fmt.Errorf("GitHub OAuth client ID and client secret must be configured together")
	}
	if rawOAuthAllowlist := strings.TrimSpace(getenv("OAUTH_UI_REDIRECT_ALLOWLIST")); rawOAuthAllowlist != "" {
		oauthAllowlist, err := parseWSAllowedOrigins(rawOAuthAllowlist)
		if err != nil {
			return runtimeConfig{}, fmt.Errorf("invalid OAUTH_UI_REDIRECT_ALLOWLIST: %w", err)
		}
		config.oauthUIRedirectAllowlist = oauthAllowlist
	} else {
		config.oauthUIRedirectAllowlist = origins
	}
	if config.githubOAuthEnabled && (config.githubOAuthClientID == "" || config.githubOAuthSecret == "" || config.githubAPICallbackURL == "" || config.githubUICallbackURL == "") {
		return runtimeConfig{}, fmt.Errorf("GitHub sign-in requires OAuth client ID, client secret, API callback URL, and UI callback URL")
	}
	if config.githubOAuthEnabled && !config.personalTenantAdmission.Enabled {
		return runtimeConfig{}, fmt.Errorf("GitHub sign-in requires personal namespace provisioning to be enabled")
	}
	activeVersion, err := strconv.Atoi(getenv("BUDDY_CREDENTIAL_ENCRYPTION_ACTIVE_VERSION"))
	if err != nil || activeVersion < 1 {
		return runtimeConfig{}, fmt.Errorf("BUDDY_CREDENTIAL_ENCRYPTION_ACTIVE_VERSION must be a positive integer")
	}
	config.activeKeyVersion = activeVersion
	if strings.TrimSpace(config.databaseURL) == "" {
		return runtimeConfig{}, fmt.Errorf("BUDDY_DATABASE_URL must be configured")
	}
	if config.encryptionKeys == "" {
		return runtimeConfig{}, fmt.Errorf("BUDDY_CREDENTIAL_ENCRYPTION_KEYS_FILE must be configured")
	}
	if len(config.hmac) < 32 || string(config.hmac) == "REPLACE_WITH_HMAC_SECRET_KEY_32BYTES" {
		return runtimeConfig{}, fmt.Errorf("EGRESS_GATEWAY_HMAC_SECRET must contain at least 32 bytes")
	}
	return config, nil
}

func loadPersonalTenantAdmission(getenv func(string) string) (provisioning.AdmissionConfig, error) {
	enabled, err := strconv.ParseBool(strings.TrimSpace(getenv("BUDDY_NAMESPACE_PROVISIONING_ENABLED")))
	if err != nil && strings.TrimSpace(getenv("BUDDY_NAMESPACE_PROVISIONING_ENABLED")) != "" {
		return provisioning.AdmissionConfig{}, fmt.Errorf("BUDDY_NAMESPACE_PROVISIONING_ENABLED must be a boolean")
	}
	readLimit := func(name string) (int, error) {
		raw := strings.TrimSpace(getenv(name))
		if raw == "" {
			return 0, nil
		}
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			return 0, fmt.Errorf("%s must be a non-negative integer", name)
		}
		return value, nil
	}
	tenantLimit, err := readLimit("BUDDY_PERSONAL_TENANT_LIMIT")
	if err != nil {
		return provisioning.AdmissionConfig{}, err
	}
	concurrentLimit, err := readLimit("BUDDY_PROVISIONING_CONCURRENCY")
	if err != nil {
		return provisioning.AdmissionConfig{}, err
	}
	policyVersion := strings.TrimSpace(getenv("BUDDY_TENANT_POLICY_VERSION"))
	if policyVersion != "" && len(validation.IsValidLabelValue(policyVersion)) > 0 {
		return provisioning.AdmissionConfig{}, fmt.Errorf("invalid tenant policy version")
	}
	var policy provisioning.TenantPolicy
	policyRaw := strings.TrimSpace(getenv("BUDDY_TENANT_POLICY_TEMPLATE"))
	if policyRaw != "" {
		decoder := json.NewDecoder(strings.NewReader(policyRaw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&policy); err != nil {
			return provisioning.AdmissionConfig{}, fmt.Errorf("BUDDY_TENANT_POLICY_TEMPLATE is invalid: %w", err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return provisioning.AdmissionConfig{}, fmt.Errorf("BUDDY_TENANT_POLICY_TEMPLATE must contain one JSON object")
		}
		if err := policy.Validate(); err != nil {
			return provisioning.AdmissionConfig{}, fmt.Errorf("BUDDY_TENANT_POLICY_TEMPLATE is invalid: %w", err)
		}
	}
	if enabled && (tenantLimit == 0 || concurrentLimit == 0 || policyVersion == "" || policyRaw == "") {
		return provisioning.AdmissionConfig{}, fmt.Errorf("namespace provisioning requires tenant and concurrency limits, policy version, and a valid tenant policy template")
	}
	return provisioning.AdmissionConfig{Enabled: enabled, TenantLimit: tenantLimit, ConcurrentLimit: concurrentLimit, PolicyVersion: policyVersion, Policy: policy}, nil
}

func loadAuthTokenTTL(getenv func(string) string) (time.Duration, error) {
	raw := strings.TrimSpace(getenv("BUDDY_AUTH_TOKEN_TTL"))
	if raw == "" {
		return identity.LoginTokenLifetime, nil
	}
	ttl, err := time.ParseDuration(raw)
	if err != nil || ttl <= 0 || ttl > 365*24*time.Hour {
		return 0, fmt.Errorf("BUDDY_AUTH_TOKEN_TTL must be a positive duration no greater than 8760h")
	}
	return ttl, nil
}

func parseWSAllowedOrigins(raw string) ([]string, error) {
	origins := make([]string, 0)
	for _, origin := range strings.Split(raw, ",") {
		origin = strings.TrimSpace(origin)
		if origin == "" {
			continue
		}
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.Count(u.Host, "*") > 1 || strings.Count(u.Host, "*") != strings.Count(u.Hostname(), "*") {
			return nil, fmt.Errorf("websocket origins must be http(s) origins, optionally with one wildcard in the host")
		}
		origins = append(origins, origin)
	}
	return origins, nil
}

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(sandboxesv1alpha1.AddToScheme(scheme))
}

func main() {
	if handled, err := runUtilityCommand(os.Args[1:]); handled {
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	var listenAddr string
	var platformMCPAddr string
	var metricsAddr string
	var drainTimeoutSec int
	var wsOriginsFlag string

	flag.StringVar(&listenAddr, "listen-addr", ":8080", "Address on which the gateway listens for HTTP and WebSocket requests.")
	flag.StringVar(&platformMCPAddr, "platform-mcp-addr", envOrDefault("PLATFORM_MCP_ADDR", ":8082"), "Address on which the internal Platform MCP server listens (empty disables it).")
	flag.StringVar(&metricsAddr, "metrics-addr", envOrDefault("BUDDY_METRICS_ADDR", ":9090"), "Address on which the internal Prometheus /metrics server listens (empty disables it).")
	flag.IntVar(&drainTimeoutSec, "drain-timeout", 60, "Grace period in seconds to wait for active terminal sessions to complete on SIGTERM.")
	flag.StringVar(&wsOriginsFlag, "ws-allowed-origins", "", "Comma-separated HTTP(S) origins or host patterns allowed to open browser WebSockets.")
	flag.Parse()
	runtimeCfg, err := loadRuntimeConfig(os.Getenv)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if wsOriginsFlag != "" {
		origins, err := parseWSAllowedOrigins(wsOriginsFlag)
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		runtimeCfg.wsAllowedOrigins = origins
	}
	hmacSecret := runtimeCfg.hmac
	database, err := store.Connect(context.Background(), runtimeCfg.databaseURL)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer database.Close()
	if err := database.RequireCurrentSchema(context.Background()); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	keySet, err := credentials.LoadKeySet(runtimeCfg.encryptionKeys, runtimeCfg.activeKeyVersion)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	identityStore := identity.NewStore(database.Pool)
	identityStore.SetTokenLifetime(runtimeCfg.authTokenTTL)
	sessionStore := sessions.NewStore(database.Pool)
	providerCredentials := credentials.NewStore(database.Pool, keySet)
	gitCredentials := credentials.NewGitStore(database.Pool, keySet)
	userProvisioner := provisioning.NewStore(database.Pool)
	brokerCapabilities := credentials.NewCapabilities(database.Pool)
	connectorStore := newConnectorStore(database, keySet)
	var connectorOAuthStore gateway.ConnectorOAuthStore
	if connectorStore != nil {
		connectorOAuthStore = connectorStore
	}
	var connectorCapabilities gateway.ConnectorCapabilityLifecycle
	if connectorStore != nil {
		connectorCapabilities = connectorStore
	}

	ctrl.SetLogger(zap.New(zap.UseDevMode(true)))
	log := ctrl.Log.WithName("main")

	log.Info("loading Kubernetes configuration")
	kubeConfig, err := ctrl.GetConfig()
	if err != nil {
		log.Error(err, "unable to get kubeconfig")
		os.Exit(1)
	}

	k8sClient, err := client.NewWithWatch(kubeConfig, client.Options{Scheme: scheme})
	if err != nil {
		log.Error(err, "unable to initialize kubernetes client")
		os.Exit(1)
	}
	log.Info("Kubernetes API client initialized")
	publisher := provisioning.Publisher{
		Store:           userProvisioner,
		Client:          k8sClient,
		ID:              os.Getenv("HOSTNAME"),
		Limit:           runtimeCfg.personalTenantAdmission.TenantLimit,
		SystemNamespace: os.Getenv("BUDDY_SYSTEM_NAMESPACE"),
	}
	if runtimeCfg.personalTenantAdmission.Enabled {
		verifyCtx, cancelVerify := context.WithTimeout(context.Background(), 5*time.Second)
		err := publisher.Check(verifyCtx)
		cancelVerify()
		if err != nil {
			log.Error(err, "tenant admission prerequisites unavailable")
			os.Exit(1)
		}
	}

	clientset, err := kubernetes.NewForConfig(kubeConfig)
	if err != nil {
		log.Error(err, "unable to initialize kubernetes clientset")
		os.Exit(1)
	}
	log.Info("Kubernetes clientset initialized")

	remoteExec, err := gateway.NewKubeRemoteExecutor(kubeConfig)
	if err != nil {
		log.Error(err, "unable to initialize kubernetes remote executor")
		os.Exit(1)
	}
	log.Info("remote executor initialized")

	pfDialer := gateway.NewKubePortForwardDialer(kubeConfig, clientset)

	authenticator := gateway.NewDatabaseTokenAuthenticator(identityStore)

	maxTokensPerMin := getEnvInt64("BUDDY_PROVIDER_MAX_TOKENS", 10_000_000)
	maxSessionTokens := getEnvInt64("BUDDY_PROVIDER_MAX_SESSION_TOKENS", 100_000_000)
	providerLimits := gateway.CredentialSessionLimits{
		MaxInFlight:         getEnvInt("BUDDY_PROVIDER_MAX_IN_FLIGHT", 32),
		MaxRequestsPerMin:   getEnvInt("BUDDY_PROVIDER_MAX_RPM", 600),
		MaxTokensPerSession: maxSessionTokens,
		MaxTokensPerMin:     maxTokensPerMin,
	}
	credentialStore := gateway.NewCredentialSessionStore(providerLimits)
	sandboxState := gateway.NewMultiSandboxStateCache(k8sClient, identityStore)
	sandboxState.SetInvalidationHandler(func(namespace, sandboxName, creationID string) {
		_ = brokerCapabilities.RevokeSandbox(context.Background(), namespace, sandboxName, creationID)
		revokeSandboxConnectors(connectorStore, namespace, sandboxName, creationID)
		_ = database.RevokeSandboxPlatformMCPCapabilities(context.Background(), namespace, sandboxName, creationID)
		credentialStore.Revoke(namespace, sandboxName, creationID)
	})
	cpCfg := controlplane.LoadFromEnv()
	providerHandler, err := gateway.NewOpenAIProxy(gateway.OpenAIProxyConfig{
		HMACSecret:      hmacSecret,
		ProxyAddr:       cpCfg.EgressGatewayAddr,
		SystemNamespace: cpCfg.SystemNamespace,
		Store:           credentialStore,
		SandboxState:    sandboxState,
	})
	if err != nil {
		log.Error(err, "unable to initialize provider broker")
		os.Exit(1)
	}
	anthropicHandler, err := gateway.NewAnthropicProxy(gateway.AnthropicProxyConfig{
		HMACSecret:      hmacSecret,
		ProxyAddr:       cpCfg.EgressGatewayAddr,
		SystemNamespace: cpCfg.SystemNamespace,
		Store:           credentialStore,
		SandboxState:    sandboxState,
	})
	if err != nil {
		log.Error(err, "unable to initialize Anthropic provider broker")
		os.Exit(1)
	}
	credentialHandlers := gateway.NewCredentialHandlers(providerCredentials, k8sClient, identityStore)
	if tester, ok := providerHandler.(gateway.ProviderConnectionTester); ok {
		credentialHandlers.SetProviderTester(tester)
	}
	credentialHandlers.SetGitStore(gitCredentials)
	gitCredentialHandler := gitbroker.NewHandler(clientset, k8sClient, gitCredentials, identityStore, gitbroker.Audience)
	var trustedProxyCIDRs []string
	if rawCIDRs := strings.TrimSpace(os.Getenv("BUDDY_TRUSTED_PROXY_CIDRS")); rawCIDRs != "" {
		trustedProxyCIDRs = strings.Split(rawCIDRs, ",")
		if _, err := gateway.ParseTrustedProxyCIDRs(trustedProxyCIDRs); err != nil {
			log.Error(err, "invalid BUDDY_TRUSTED_PROXY_CIDRS")
			os.Exit(1)
		}
	}
	var githubOAuthHandlers *gateway.GitHubOAuthHandlers
	if runtimeCfg.githubOAuthEnabled {
		githubProvider, err := gateway.NewGitHubOAuthProvider(runtimeCfg.githubOAuthClientID, runtimeCfg.githubOAuthSecret, hmacSecret)
		if err != nil {
			log.Error(err, "unable to initialize GitHub sign-in")
			os.Exit(1)
		}
		githubProvider.SetProxyConfig(cpCfg.EgressGatewayAddr, cpCfg.SystemNamespace)
		githubOAuthHandlers, err = gateway.NewGitHubOAuthHandlers(userProvisioner, identityStore, keySet, githubProvider,
			runtimeCfg.personalTenantAdmission, runtimeCfg.githubOAuthClientID, runtimeCfg.githubAPICallbackURL, runtimeCfg.githubUICallbackURL, authenticator,
			trustedProxyCIDRs)
		if err != nil {
			log.Error(err, "unable to initialize GitHub sign-in")
			os.Exit(1)
		}
		if err := githubOAuthHandlers.SetUICallbackAllowlist(runtimeCfg.githubUICallbackAllowlist); err != nil {
			log.Error(err, "unable to configure GitHub UI callback allowlist")
			os.Exit(1)
		}
	}
	shutdownTelemetry, metrics := initTelemetry()
	platformMCPAddr, platformMCPURL, platformMCPHandler := initPlatformMCP(platformMCPAddr, database, connectorStore)
	serverCfg := gateway.Config{
		ListenAddr:               listenAddr,
		PlatformMCPListenAddr:    platformMCPAddr,
		PlatformMCPHandler:       platformMCPHandler,
		PlatformMCPCapabilities:  database,
		PlatformMCPURL:           platformMCPURL,
		DrainTimeout:             time.Duration(drainTimeoutSec) * time.Second,
		WSAllowedOrigins:         runtimeCfg.wsAllowedOrigins,
		PropagationDelay:         5 * time.Second,
		Auth:                     authenticator,
		Client:                   k8sClient,
		KubeClient:               clientset,
		RemoteExecutor:           remoteExec,
		PortForwardDialer:        pfDialer,
		CredentialStore:          credentialStore,
		ProviderHandler:          providerHandler,
		AnthropicHandler:         anthropicHandler,
		BrokerState:              sandboxState,
		IdentityStore:            identityStore,
		TenantPolicyManager:      newTenantPolicyAdapter(userProvisioner, &publisher),
		UserProvisioner:          userProvisioner,
		PersonalTenantAdmission:  runtimeCfg.personalTenantAdmission,
		GitHubOAuthHandlers:      githubOAuthHandlers,
		CLIVerificationURI:       os.Getenv("BUDDY_CLI_VERIFICATION_URI"),
		TrustedProxyCIDRs:        trustedProxyCIDRs,
		SessionStore:             sessionStore,
		Credentials:              credentialHandlers,
		ProviderCredentials:      providerCredentials,
		GitCredentials:           gitCredentials,
		GitBrokerHandler:         gitCredentialHandler,
		BrokerCapabilities:       brokerCapabilities,
		ConnectorStore:           newConnectorStoreAdapter(connectorStore),
		ConnectorOAuthStore:      connectorOAuthStore,
		ConnectorCapabilities:    connectorCapabilities,
		ConnectorsRequireCatalog: gateway.LoadConnectorsRequireCatalogFromEnv(),
		OAuthCallbackURL:         strings.TrimSpace(os.Getenv("OAUTH_CALLBACK_URL")),
		OAuthUIRedirectURL:       strings.TrimSpace(os.Getenv("OAUTH_UI_REDIRECT_URL")),
		OAuthUIRedirectAllowlist: runtimeCfg.oauthUIRedirectAllowlist,
		StorageReady:             database.Ready,
		TaskStore:                database,
		HarnessStore:             database,
		CustomHarnesses:          gateway.LoadCustomHarnessConfigFromEnv(),
		ImagePrePull:             gateway.LoadImagePrePullConfigFromEnv(),
		Metrics:                  metrics,
	}

	srv := gateway.NewServer(serverCfg)

	stopCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	syncCtx, cancelSync := context.WithTimeout(context.Background(), 5*time.Second)
	if err := userProvisioner.SyncStartupConfig(syncCtx, runtimeCfg.personalTenantAdmission); err != nil {
		cancelSync()
		log.Error(err, "failed to sync provisioning startup state")
		os.Exit(1)
	}
	cancelSync()
	go publisher.Run(stopCtx, true)
	go sandboxState.Run(stopCtx)
	go controller.RunGitBindingSweeper(stopCtx, gitCredentials, k8sClient)
	go identity.RunNamespaceAuditReaper(stopCtx, identityStore, identity.DefaultNamespaceAuditRetentionDays)

	metricsServer := startMetricsServer(metricsAddr, metrics)
	go func() {
		log.Info("starting buddy-api gateway daemon", "listenAddr", listenAddr)
		if err := srv.Start(); err != nil && err != http.ErrServerClosed {
			log.Error(err, "gateway server terminated with error")
			os.Exit(1)
		}
	}()

	<-stopCtx.Done()
	log.Info("received termination signal, initiating two-phase graceful drain (DEC-004)...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Duration(drainTimeoutSec+15)*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error(err, "error encountered during graceful shutdown")
	} else {
		log.Info("gateway server cleanly terminated")
	}
	shutdownMetricsServer(shutdownCtx, metricsServer)
	closeTelemetry(shutdownTelemetry)
}

func shutdownMetricsServer(ctx context.Context, srv *http.Server) {
	if srv != nil {
		_ = srv.Shutdown(ctx)
	}
}

func startMetricsServer(addr string, metrics *telemetry.Metrics) *http.Server {
	addr = strings.TrimSpace(addr)
	if addr == "" || metrics == nil {
		return nil
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", metrics.Handler())
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		slog.Info("starting buddy-api metrics server", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("buddy-api metrics server listen error", "error", err)
		}
	}()
	return srv
}

func initTelemetry() (func(context.Context) error, *telemetry.Metrics) {
	telCfg := telemetry.LoadConfigFromEnv("buddy-api")
	slog.SetDefault(telemetry.NewLogger(os.Stdout, telCfg))
	metrics := telemetry.NewMetrics()
	telemetry.SetDefaultMetrics(metrics)
	shutdown, err := telemetry.Init(context.Background(), telCfg)
	if err != nil {
		ctrl.Log.WithName("main").Error(err, "failed to initialize OpenTelemetry exporter; continuing without export")
		return func(context.Context) error { return nil }, metrics
	}
	return shutdown, metrics
}

func closeTelemetry(shutdown func(context.Context) error) {
	if shutdown == nil {
		return
	}
	telCtx, telCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer telCancel()
	if err := shutdown(telCtx); err != nil {
		ctrl.Log.WithName("main").Error(err, "error shutting down telemetry exporter")
	}
}

func newConnectorStore(database *store.Postgres, keySet *credentials.KeySet) *connectors.Store {
	if database == nil || database.Pool == nil || keySet == nil {
		return nil
	}
	return connectors.NewStore(database.Pool, keySet)
}

func revokeSandboxConnectors(cs *connectors.Store, namespace, sandboxName, creationID string) {
	if cs != nil {
		_ = cs.RevokeSandboxCapabilities(context.Background(), namespace, sandboxName, creationID)
	}
}

func initPlatformMCP(addr string, database *store.Postgres, connectorStore *connectors.Store) (string, string, http.Handler) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", "", nil
	}
	mcpURL := controlplane.LoadFromEnv().PlatformMCPURL
	var toolDiscoverer gateway.PlatformMCPToolDiscoverer
	if connectorStore != nil {
		type discoverCall struct {
			done  chan struct{}
			tools []connectors.DiscoveredTool
			err   error
		}
		var inflightMu sync.Mutex
		inflight := make(map[string]*discoverCall)
		toolDiscoverer = func(ctx context.Context, namespace, connectorID string) ([]connectors.DiscoveredTool, error) {
			key := namespace + "\x00" + connectorID
			inflightMu.Lock()
			call, ok := inflight[key]
			if !ok {
				call = &discoverCall{done: make(chan struct{})}
				inflight[key] = call
				discCtx, discCancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
				go func() {
					defer func() {
						discCancel()
						inflightMu.Lock()
						delete(inflight, key)
						inflightMu.Unlock()
						close(call.done)
					}()

					conn, err := connectorStore.GetConnectorByID(discCtx, namespace, connectorID)
					if err != nil {
						call.err = err
						return
					}
					var secret connectors.CredentialSecret
					if strings.TrimSpace(conn.CredentialID) != "" {
						secret, err = connectorStore.ResolveSecret(discCtx, namespace, conn.CredentialID)
						if err != nil {
							call.err = errors.New("failed to resolve connector credential")
							return
						}
					}
					tools, err := connectors.DiscoverTools(discCtx, *conn, secret, connectors.DiscoverOptions{})
					if err != nil {
						call.err = errors.New(connectors.ScrubSecrets(err.Error(), []string{secret.Value}))
						return
					}
					if pErr := connectorStore.ReplaceDiscoveredTools(discCtx, namespace, connectorID, tools); pErr != nil {
						call.err = pErr
						return
					}
					call.tools = tools
				}()
			}
			inflightMu.Unlock()

			select {
			case <-call.done:
				return call.tools, call.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	h := gateway.NewPlatformMCPHandler(gateway.PlatformMCPHandlerConfig{
		Store:          database,
		MemoryStore:    database,
		Connectors:     connectorStore,
		ToolCache:      connectorStore,
		ToolDiscoverer: toolDiscoverer,
	})
	return addr, mcpURL, h
}

func envOrDefault(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}

func getEnvInt(key string, defaultVal int) int {
	v := os.Getenv(key)
	if v == "" {
		return defaultVal
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return defaultVal
	}
	return n
}

func getEnvInt64(key string, defaultVal int64) int64 {
	v := os.Getenv(key)
	if v == "" {
		return defaultVal
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return defaultVal
	}
	return n
}
