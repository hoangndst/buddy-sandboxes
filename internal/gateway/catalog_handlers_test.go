package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/plugins"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

const testCatalogSlug = "github"

type memCatalogStore struct {
	items      map[string]store.ConnectorCatalogEntry
	referenced map[string]bool
}

func newMemCatalogStore() *memCatalogStore {
	return &memCatalogStore{
		items:      make(map[string]store.ConnectorCatalogEntry),
		referenced: make(map[string]bool),
	}
}

func (m *memCatalogStore) ListConnectorCatalog(_ context.Context, category string, includeDisabled bool) ([]store.ConnectorCatalogEntry, error) {
	out := make([]store.ConnectorCatalogEntry, 0, len(m.items))
	for _, e := range m.items {
		if !includeDisabled && !e.Enabled {
			continue
		}
		if category != "" && e.Category != category {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func (m *memCatalogStore) GetConnectorCatalogBySlug(_ context.Context, slug string, includeDisabled bool) (*store.ConnectorCatalogEntry, error) {
	e, ok := m.items[slug]
	if !ok || (!includeDisabled && !e.Enabled) {
		return nil, store.ErrNotFound
	}
	cp := e
	return &cp, nil
}

func (m *memCatalogStore) CreateConnectorCatalog(_ context.Context, entry store.ConnectorCatalogEntry) (*store.ConnectorCatalogEntry, error) {
	if _, exists := m.items[entry.Slug]; exists {
		return nil, store.ErrConflict
	}
	if entry.Category == "" {
		entry.Category = "general"
	}
	if entry.Kind == "" {
		entry.Kind = "http"
	}
	m.items[entry.Slug] = entry
	cp := entry
	return &cp, nil
}

func (m *memCatalogStore) UpsertConnectorCatalog(_ context.Context, entry store.ConnectorCatalogEntry) (*store.ConnectorCatalogEntry, error) {
	m.items[entry.Slug] = entry
	cp := entry
	return &cp, nil
}

func (m *memCatalogStore) UpdateConnectorCatalog(_ context.Context, slug string, patch store.ConnectorCatalogPatch) (*store.ConnectorCatalogEntry, error) {
	e, ok := m.items[slug]
	if !ok {
		return nil, store.ErrNotFound
	}
	if patch.DisplayName != nil {
		e.DisplayName = *patch.DisplayName
	}
	if patch.Description != nil {
		e.Description = *patch.Description
	}
	if patch.IconKey != nil {
		e.IconKey = *patch.IconKey
	}
	if patch.IconURL != nil {
		e.IconURL = *patch.IconURL
	}
	if patch.AuthorName != nil {
		e.AuthorName = *patch.AuthorName
	}
	if patch.AuthorURL != nil {
		e.AuthorURL = *patch.AuthorURL
	}
	if patch.HomepageURL != nil {
		e.HomepageURL = *patch.HomepageURL
	}
	if patch.License != nil {
		e.License = *patch.License
	}
	if len(patch.SkillsSummary) > 0 {
		e.SkillsSummary = patch.SkillsSummary
	}
	if patch.Enabled != nil {
		e.Enabled = *patch.Enabled
	}
	m.items[slug] = e
	cp := e
	return &cp, nil
}

func (m *memCatalogStore) DeleteConnectorCatalog(_ context.Context, slug string, force bool) error {
	if _, ok := m.items[slug]; !ok {
		return store.ErrNotFound
	}
	if !force && m.referenced[slug] {
		return store.ErrConflict
	}
	delete(m.items, slug)
	return nil
}

func TestCatalogHandlersRBACAndCRUD(t *testing.T) {
	cs := newMemCatalogStore()
	h := NewCatalogHandlers(cs, nil)
	r := chi.NewRouter()
	r.Mount("/api/v1/connector-catalog", h.PublicRouter())
	r.Mount("/api/v1/admin/connector-catalog", h.AdminRouter())

	memberCtx := WithPrincipal(context.Background(), identity.Principal{ID: "u-mem", Role: identity.RoleUser})
	adminCtx := WithPrincipal(context.Background(), identity.Principal{ID: "u-adm", Role: identity.RoleAdmin})

	body := `{"slug":"github","displayName":"GitHub","kind":"mcp","defaultUpstreamUrl":"https://api.githubcopilot.com/mcp/"}`

	// Member cannot create catalog template.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/connector-catalog", bytes.NewBufferString(body)).WithContext(memberCtx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("member POST catalog status = %d, want 403", w.Code)
	}

	// Admin can create catalog template.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/connector-catalog", bytes.NewBufferString(body)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("admin POST catalog status = %d, want 201: %s", w.Code, w.Body.String())
	}

	// Duplicate returns 409.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/connector-catalog", bytes.NewBufferString(body)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate POST catalog status = %d, want 409", w.Code)
	}

	// Authenticated member can read catalog list and item.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/connector-catalog", nil).WithContext(memberCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("member GET catalog status = %d, want 200", w.Code)
	}
	var listResp apiv1.ListConnectorCatalogResponse
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode catalog list: %v", err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].Slug != testCatalogSlug {
		t.Fatalf("unexpected catalog items: %+v", listResp.Items)
	}

	// Admin disables item -> hidden from public read.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/admin/connector-catalog/github", bytes.NewBufferString(`{"enabled":false}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("admin PATCH catalog status = %d, want 200", w.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/connector-catalog/github", nil).WithContext(memberCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled GET catalog status = %d, want 404", w.Code)
	}

	// Admin deletes item.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/admin/connector-catalog/github", nil).WithContext(adminCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("admin DELETE catalog status = %d, want 204", w.Code)
	}
}

func TestDiscoverToolsRBACAndKindGuard(t *testing.T) {
	ms := newMemConnectorStore()
	h := NewConnectorHandlers(ms)
	r := chi.NewRouter()
	r.Mount("/api/v1/connectors", h.ConnectorRouter())

	cred, err := ms.CreateConnectorCredential(context.Background(), CreateConnectorCredentialInput{
		ID:        "ccred-1",
		Namespace: "ns-a",
		Name:      "test-cred",
		AuthType:  "bearer",
		Value:     "secret",
	})
	if err != nil {
		t.Fatalf("CreateConnectorCredential: %v", err)
	}
	if _, err := ms.CreateConnector(context.Background(), CreateConnectorInput{
		ID:           "conn-http",
		Namespace:    "ns-a",
		Slug:         "rest-api",
		DisplayName:  "REST",
		UpstreamURL:  "https://api.example.com",
		CredentialID: cred.ID,
		Kind:         connectors.KindHTTP,
		Enabled:      true,
	}); err != nil {
		t.Fatalf("CreateConnector: %v", err)
	}

	memberCtx := WithPrincipal(WithTenantNamespace(context.Background(), "ns-a"), identity.Principal{ID: "u-mem", Role: identity.RoleUser})
	memberCtx = WithNamespaceRole(memberCtx, identity.NamespaceRoleMember)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connectors/rest-api/discover-tools", nil).WithContext(memberCtx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("member discover-tools status = %d, want 403", w.Code)
	}

	ownerCtx := WithPrincipal(WithTenantNamespace(context.Background(), "ns-a"), identity.Principal{ID: "u-own", Role: identity.RoleUser})
	ownerCtx = WithNamespaceRole(ownerCtx, identity.NamespaceRoleOwner)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/connectors/rest-api/discover-tools", nil).WithContext(ownerCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("http connector discover-tools status = %d, want 400: %s", w.Code, w.Body.String())
	}

	// Unauthenticated (CredentialID == "") MCP connector must skip secretResolver check
	// instead of returning 503/400 "credential resolver unavailable".
	if _, err := ms.CreateConnector(context.Background(), CreateConnectorInput{
		ID:          "conn-mcp-noauth",
		Namespace:   "ns-a",
		Slug:        "public-mcp",
		DisplayName: "Public MCP",
		UpstreamURL: "https://mcp.example.com/v1",
		Kind:        connectors.KindMCP,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("CreateConnector public-mcp: %v", err)
	}
	h.SetDiscoverOptions(connectors.DiscoverOptions{
		DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
			return nil, errors.New("dial failed")
		},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/connectors/public-mcp/discover-tools", nil).WithContext(ownerCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("no-auth mcp discover-tools status = %d, want 502 (past credential check): %s", w.Code, w.Body.String())
	}
}

func TestSessionRoutePolicyNewCatalogAndSkillRoutes(t *testing.T) {
	allowed := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/connector-catalog"},
		{http.MethodGet, "/api/v1/connector-catalog/github"},
		{http.MethodPost, "/api/v1/admin/connector-catalog"},
		{http.MethodPost, "/api/v1/admin/connector-catalog/import"},
		{http.MethodPatch, "/api/v1/admin/connector-catalog/github"},
		{http.MethodDelete, "/api/v1/admin/connector-catalog/github"},
		{http.MethodPost, "/api/v1/admin/connector-catalog/github/sync"},
		{http.MethodPost, "/api/v1/connectors/github/discover-tools"},
		{http.MethodGet, "/api/v1/agents/agent-1/skills"},
		{http.MethodPut, "/api/v1/agents/agent-1/skills/skill-1"},
		{http.MethodDelete, "/api/v1/agents/agent-1/skills/skill-1"},
	}
	for _, tc := range allowed {
		if !sessionRouteAllowed(tc.method, tc.path) {
			t.Errorf("expected sessionRouteAllowed(%s %s) = true", tc.method, tc.path)
		}
		if !sessionRouteIsClassified(tc.method, tc.path) {
			t.Errorf("expected sessionRouteIsClassified(%s %s) = true", tc.method, tc.path)
		}
	}
	adminOnly := []string{
		"/api/v1/admin/connector-catalog",
		"/api/v1/admin/connector-catalog/import",
		"/api/v1/admin/connector-catalog/github",
		"/api/v1/admin/connector-catalog/github/sync",
	}
	for _, p := range adminOnly {
		if !sessionRouteRequiresAdmin(p) {
			t.Errorf("expected sessionRouteRequiresAdmin(%s) = true", p)
		}
	}
}

func TestSkillsTargetDirForHarness(t *testing.T) {
	cases := map[string]string{
		"claude-code": "/home/sandbox/.claude/skills",
		"codex":       "/home/sandbox/.agents/skills",
		"opencode":    "/home/sandbox/.agents/skills",
		"gemini":      "/home/sandbox/.agents/skills",
		"grok":        "/home/sandbox/.agents/skills",
		"cursor":      "/home/sandbox/.agents/skills",
		"cline":       "/home/sandbox/.agents/skills",
		"hermes":      "/home/sandbox/.hermes/skills",
		"shell":       "",
	}
	for h, want := range cases {
		if got := agents.SkillsTargetDirForHarness(h); got != want {
			t.Errorf("SkillsTargetDirForHarness(%q) = %q, want %q", h, got, want)
		}
	}
}

func TestCatalogIconKeyAndIconURLValidation(t *testing.T) {
	cs := newMemCatalogStore()
	h := NewCatalogHandlers(cs, nil)
	r := chi.NewRouter()
	r.Mount("/api/v1/connector-catalog", h.PublicRouter())
	r.Mount("/api/v1/admin/connector-catalog", h.AdminRouter())

	adminCtx := WithPrincipal(context.Background(), identity.Principal{ID: "u-adm", Role: identity.RoleAdmin})

	// Valid iconKey and https:// iconUrl persist and are returned on POST, GET, PATCH.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/connector-catalog", bytes.NewBufferString(`{
		"slug":"vercel",
		"displayName":"Vercel",
		"kind":"mcp",
		"iconKey":"vercel_logo-1",
		"iconUrl":"https://assets.example.com/vercel.png",
		"defaultUpstreamUrl":"https://mcp.vercel.com"
	}`)).WithContext(adminCtx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST catalog with icons status = %d, want 201: %s", w.Code, w.Body.String())
	}
	var created apiv1.ConnectorCatalogItem
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if created.IconKey != "vercel_logo-1" || created.IconURL != "https://assets.example.com/vercel.png" {
		t.Fatalf("unexpected created icons: key=%q url=%q", created.IconKey, created.IconURL)
	}

	// GET returns iconKey and iconUrl.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/connector-catalog/vercel", nil).WithContext(adminCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET catalog status = %d, want 200", w.Code)
	}
	var fetched apiv1.ConnectorCatalogItem
	if err := json.Unmarshal(w.Body.Bytes(), &fetched); err != nil {
		t.Fatalf("decode fetched: %v", err)
	}
	if fetched.IconKey != "vercel_logo-1" || fetched.IconURL != "https://assets.example.com/vercel.png" {
		t.Fatalf("unexpected fetched icons: %+v", fetched)
	}

	// PATCH updates iconKey and iconUrl.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/admin/connector-catalog/vercel", bytes.NewBufferString(`{
		"iconKey":"vercel-v2",
		"iconUrl":"https://cdn.example.com/vercel-v2.svg"
	}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH catalog icons status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var patched apiv1.ConnectorCatalogItem
	if err := json.Unmarshal(w.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode patched: %v", err)
	}
	if patched.IconKey != "vercel-v2" || patched.IconURL != "https://cdn.example.com/vercel-v2.svg" {
		t.Fatalf("unexpected patched icons: %+v", patched)
	}

	// Reject invalid iconKey values.
	badKeys := []string{
		"UPPERCASE",
		"has space",
		"bad/slash",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", // 65 chars
	}
	for _, k := range badKeys {
		body, _ := json.Marshal(map[string]any{
			"slug":        "bad-key",
			"displayName": "Bad",
			"kind":        "http",
			"iconKey":     k,
		})
		req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/connector-catalog", bytes.NewReader(body)).WithContext(adminCtx)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("POST catalog iconKey=%q status = %d, want 400", k, w.Code)
		}
	}

	// Reject invalid iconUrl values on POST and PATCH.
	badURLs := []string{
		"http://example.com/icon.png",
		"data:image/svg+xml;base64,PHN2Zz4=",
		"javascript:alert(1)",
		"https://",
		"https://user:pass@example.com/icon.png",
		"https://example.com/<svg>",
		"https://example.com/icon.png\nX-Injected: 1",
		"https://example.com/a\\b.png",
	}
	for _, u := range badURLs {
		body, _ := json.Marshal(map[string]any{
			"slug":        "bad-url",
			"displayName": "Bad",
			"kind":        "http",
			"iconUrl":     u,
		})
		req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/connector-catalog", bytes.NewReader(body)).WithContext(adminCtx)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("POST catalog iconUrl=%q status = %d, want 400", u, w.Code)
		}

		patchBody, _ := json.Marshal(map[string]any{"iconUrl": u})
		req = httptest.NewRequest(http.MethodPatch, "/api/v1/admin/connector-catalog/vercel", bytes.NewReader(patchBody)).WithContext(adminCtx)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("PATCH catalog iconUrl=%q status = %d, want 400", u, w.Code)
		}
	}
}

func TestValidCatalogAuthTypeAllowsOAuth2(t *testing.T) {
	if !validCatalogAuthType("oauth2") {
		t.Fatal("expected validCatalogAuthType(\"oauth2\") to return true")
	}
}

func TestCatalogMetadataAndSkillsSummary(t *testing.T) {
	cs := newMemCatalogStore()
	// Nil cache ensures GET serves persisted skills_summary without touching any archive.
	h := NewCatalogHandlers(cs, nil)
	r := chi.NewRouter()
	r.Mount("/api/v1/connector-catalog", h.PublicRouter())

	authorName, authorURL, homepageURL, license := extractManifestMetadata(plugins.PluginManifest{
		Name:     "acme-tool",
		Homepage: "https://acme.example/docs",
		License:  "MIT",
		Author: &plugins.PluginAuthor{
			Name:  "Acme",
			Email: "private@acme.example",
			URL:   "https://acme.example",
		},
	})
	if authorName != "Acme" || authorURL != "https://acme.example" || homepageURL != "https://acme.example/docs" || license != "MIT" {
		t.Fatalf("unexpected metadata: name=%q url=%q home=%q lic=%q", authorName, authorURL, homepageURL, license)
	}

	// Invalid URLs are dropped and never persisted.
	_, badAuthorURL, badHomeURL, _ := extractManifestMetadata(plugins.PluginManifest{
		Homepage: "javascript:alert(1)",
		Author: &plugins.PluginAuthor{
			Name: "Acme",
			URL:  "https://user:pass@acme.example",
		},
	})
	if badAuthorURL != "" || badHomeURL != "" {
		t.Fatalf("expected invalid URLs to be cleared, got authorURL=%q homepageURL=%q", badAuthorURL, badHomeURL)
	}
	for _, bad := range []string{
		"http://example.com",
		"https://user:pass@example.com",
		"https://example.com/\nfoo",
		"https://example.com/<x>",
		"data:text/html,hi",
	} {
		if got := sanitizeCatalogHTTPSURL(bad); got != "" {
			t.Errorf("sanitizeCatalogHTTPSURL(%q) = %q, want empty", bad, got)
		}
	}

	skillsJSON := marshalSkillsSummary([]plugins.SkillMetadata{
		{Name: "deploy", Description: "Deploy services"},
		{Name: "inspect", Description: "Inspect logs"},
	})
	_, err := cs.CreateConnectorCatalog(context.Background(), store.ConnectorCatalogEntry{
		ID:            "cat-acme",
		Slug:          "acme",
		DisplayName:   "Acme Tool",
		AuthorName:    authorName,
		AuthorURL:     authorURL,
		HomepageURL:   homepageURL,
		License:       license,
		SkillsSummary: skillsJSON,
		Kind:          connectors.KindMCP,
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("CreateConnectorCatalog: %v", err)
	}

	memberCtx := WithPrincipal(context.Background(), identity.Principal{ID: "u-mem", Role: identity.RoleUser})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/connector-catalog/acme", nil).WithContext(memberCtx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET catalog status = %d, want 200: %s", w.Code, w.Body.String())
	}
	if bytes.Contains(w.Body.Bytes(), []byte("private@acme.example")) || bytes.Contains(w.Body.Bytes(), []byte("authorEmail")) {
		t.Fatalf("response leaked author email: %s", w.Body.String())
	}
	var got apiv1.ConnectorCatalogItem
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode catalog item: %v", err)
	}
	if got.AuthorName != "Acme" || got.AuthorURL != "https://acme.example" || got.HomepageURL != "https://acme.example/docs" || got.License != "MIT" {
		t.Fatalf("unexpected catalog metadata: %+v", got)
	}
	if len(got.DiscoveredSkills) != 2 || got.DiscoveredSkills[0].Name != "deploy" || got.DiscoveredSkills[1].Description != "Inspect logs" {
		t.Fatalf("unexpected discoveredSkills: %+v", got.DiscoveredSkills)
	}
}

func TestFillEmptyCatalogMetadata(t *testing.T) {
	t.Run("fills empty display name, description, and category", func(t *testing.T) {
		existing := &store.ConnectorCatalogEntry{
			Slug:        "google-drive",
			DisplayName: "google-drive",
		}
		manifest := plugins.PluginManifest{
			Name:        "gdrive",
			DisplayName: "Google Drive",
			Description: "Access Drive files",
			Category:    "productivity",
		}
		var patch store.ConnectorCatalogPatch
		fillEmptyCatalogMetadata(&patch, existing, manifest)
		if patch.DisplayName == nil || *patch.DisplayName != "Google Drive" {
			t.Fatalf("DisplayName = %v, want Google Drive", patch.DisplayName)
		}
		if patch.Description == nil || *patch.Description != "Access Drive files" {
			t.Fatalf("Description = %v, want Access Drive files", patch.Description)
		}
		if patch.Category == nil || *patch.Category != "productivity" {
			t.Fatalf("Category = %v, want productivity", patch.Category)
		}
	})

	t.Run("preserves admin overrides", func(t *testing.T) {
		existing := &store.ConnectorCatalogEntry{
			Slug:        "google-drive",
			DisplayName: "Custom Drive Name",
			Description: "Custom description",
			Category:    "storage",
		}
		manifest := plugins.PluginManifest{
			Name:        "gdrive",
			DisplayName: "Upstream Name",
			Description: "Upstream description",
			Category:    "productivity",
		}
		var patch store.ConnectorCatalogPatch
		fillEmptyCatalogMetadata(&patch, existing, manifest)
		if patch.DisplayName != nil || patch.Description != nil || patch.Category != nil {
			t.Fatalf("expected admin overrides preserved, got patch=%+v", patch)
		}
	})

	t.Run("skips display name when candidate equals slug", func(t *testing.T) {
		existing := &store.ConnectorCatalogEntry{
			Slug:        "acme",
			DisplayName: "acme",
		}
		manifest := plugins.PluginManifest{
			Name: "acme",
		}
		var patch store.ConnectorCatalogPatch
		fillEmptyCatalogMetadata(&patch, existing, manifest)
		if patch.DisplayName != nil {
			t.Fatalf("expected nil DisplayName when candidate matches slug, got %q", *patch.DisplayName)
		}
	})
}

type countingArchiveCache struct {
	gets atomic.Int32
}

func (c *countingArchiveCache) Get(_ context.Context, _ string) (io.ReadCloser, error) {
	c.gets.Add(1)
	return nil, errors.New("cache miss")
}

func (c *countingArchiveCache) Put(_ context.Context, _ string, _ io.Reader, _ int64) (string, error) {
	return "", nil
}

func TestUnmarshalCatalogSkillsZeroSkillCache(t *testing.T) {
	if got := unmarshalCatalogSkills(nil); got != nil {
		t.Fatalf("nil raw = %#v, want nil", got)
	}
	if got := unmarshalCatalogSkills(json.RawMessage("null")); got != nil {
		t.Fatalf("null raw = %#v, want nil", got)
	}
	empty := unmarshalCatalogSkills(json.RawMessage("[]"))
	if empty == nil || len(empty) != 0 {
		t.Fatalf("[] raw = %#v, want non-nil empty slice", empty)
	}
	nonEmpty := unmarshalCatalogSkills(json.RawMessage(`[{"name":"alpha","description":"Alpha skill"}]`))
	if len(nonEmpty) != 1 || nonEmpty[0].Name != "alpha" {
		t.Fatalf("non-empty raw = %#v, want 1 element alpha", nonEmpty)
	}

	cs := newMemCatalogStore()
	cache := &countingArchiveCache{}
	h := NewCatalogHandlers(cs, cache)
	r := chi.NewRouter()
	r.Mount("/api/v1/connector-catalog", h.PublicRouter())

	_, _ = cs.CreateConnectorCatalog(context.Background(), store.ConnectorCatalogEntry{
		ID:               "cat-zero",
		Slug:             "zero-skills",
		DisplayName:      "Zero Skills",
		Kind:             connectors.KindMCP,
		PluginSourceRepo: "https://github.com/example/zero",
		PluginCommitSHA:  "0123456789abcdef0123456789abcdef01234567",
		SkillsSummary:    json.RawMessage("[]"),
		Enabled:          true,
	})
	_, _ = cs.CreateConnectorCatalog(context.Background(), store.ConnectorCatalogEntry{
		ID:               "cat-legacy",
		Slug:             "legacy-skills",
		DisplayName:      "Legacy Skills",
		Kind:             connectors.KindMCP,
		PluginSourceRepo: "https://github.com/example/legacy",
		PluginCommitSHA:  "0123456789abcdef0123456789abcdef01234567",
		SkillsSummary:    nil,
		Enabled:          true,
	})

	memberCtx := WithPrincipal(context.Background(), identity.Principal{ID: "u-mem", Role: identity.RoleUser})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/connector-catalog/zero-skills", nil).WithContext(memberCtx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET zero-skills status = %d, want 200", w.Code)
	}
	if cache.gets.Load() != 0 {
		t.Fatalf("expected 0 cache reads for persisted 0-skill plugin, got %d", cache.gets.Load())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/connector-catalog/legacy-skills", nil).WithContext(memberCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET legacy-skills status = %d, want 200", w.Code)
	}
	if cache.gets.Load() == 0 {
		t.Fatalf("expected cache read fallback for legacy nil skills_summary row")
	}
}

func TestDiscoverAndBulkImportRBACAndValidation(t *testing.T) {
	cs := newMemCatalogStore()
	h := NewCatalogHandlers(cs, nil)
	r := chi.NewRouter()
	r.Mount("/api/v1/admin/connector-catalog", h.AdminRouter())

	memberCtx := WithPrincipal(context.Background(), identity.Principal{ID: "u-mem", Role: identity.RoleUser})
	adminCtx := WithPrincipal(context.Background(), identity.Principal{ID: "u-adm", Role: identity.RoleAdmin})

	for _, path := range []string{
		"/api/v1/admin/connector-catalog/discover",
		"/api/v1/admin/connector-catalog/bulk-import",
	} {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(`{}`)).WithContext(memberCtx)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("member POST %s status = %d, want 403", path, w.Code)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/connector-catalog/discover", bytes.NewBufferString(`{"repoUrl":""}`)).WithContext(adminCtx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("admin discover empty repoUrl status = %d, want 400", w.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/connector-catalog/bulk-import", bytes.NewBufferString(`{"items":[]}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("admin bulk-import empty items status = %d, want 400", w.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/connector-catalog/bulk-import", bytes.NewBufferString(`{"items":[{"slug":"","repoUrl":""}]}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("admin bulk-import item validation status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var bulkResp apiv1.BulkImportConnectorPluginsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &bulkResp); err != nil {
		t.Fatalf("decode bulk response: %v", err)
	}
	if len(bulkResp.Results) != 1 || bulkResp.Results[0].Status != bulkImportStatusFailed {
		t.Fatalf("unexpected bulk results: %+v", bulkResp.Results)
	}
}

func TestDeleteCatalogHandlerConflictAndForce(t *testing.T) {
	cs := newMemCatalogStore()
	cs.items["vercel"] = store.ConnectorCatalogEntry{Slug: "vercel", DisplayName: "Vercel", Enabled: true}
	cs.items["unused"] = store.ConnectorCatalogEntry{Slug: "unused", DisplayName: "Unused", Enabled: true}
	cs.referenced["vercel"] = true

	h := NewCatalogHandlers(cs, nil)
	r := chi.NewRouter()
	r.Mount("/api/v1/admin/connector-catalog", h.AdminRouter())
	adminCtx := WithPrincipal(context.Background(), identity.Principal{ID: "u-adm", Role: identity.RoleAdmin})

	t.Run("unreferenced delete succeeds with 204", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/connector-catalog/unused", nil).WithContext(adminCtx)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body=%s)", w.Code, w.Body.String())
		}
	})

	t.Run("referenced delete without force returns 409", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/connector-catalog/vercel", nil).WithContext(adminCtx)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409 (body=%s)", w.Code, w.Body.String())
		}
		if _, stillThere := cs.items["vercel"]; !stillThere {
			t.Fatalf("expected referenced catalog item to remain after 409")
		}
	})

	t.Run("referenced delete with force=true succeeds with 204", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/connector-catalog/vercel?force=true", nil).WithContext(adminCtx)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body=%s)", w.Code, w.Body.String())
		}
		if _, stillThere := cs.items["vercel"]; stillThere {
			t.Fatalf("expected catalog item to be deleted on force=true")
		}
	})
}

func TestBulkImportRejectsDuplicateSlugs(t *testing.T) {
	cs := newMemCatalogStore()
	h := NewCatalogHandlers(cs, nil)
	r := chi.NewRouter()
	r.Mount("/api/v1/admin/connector-catalog", h.AdminRouter())
	adminCtx := WithPrincipal(context.Background(), identity.Principal{ID: "u-adm", Role: identity.RoleAdmin})

	body := `{"items":[{"slug":"Alpha","repoUrl":"https://github.com/acme/repo","ref":"main"},{"slug":"alpha","repoUrl":"https://github.com/acme/repo","ref":"main"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/connector-catalog/bulk-import", bytes.NewBufferString(body)).WithContext(adminCtx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body=%s)", w.Code, w.Body.String())
	}
}
