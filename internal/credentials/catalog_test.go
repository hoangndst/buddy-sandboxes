package credentials

import (
	"reflect"
	"testing"
)

func TestBuiltInCredentialCatalogIsClosedAndRoutesByKind(t *testing.T) {
	services := RegisteredServices()
	wantIDs := []string{ServiceAnthropic, ServiceGitHub, ServiceOpenAI}
	if len(services) != len(wantIDs) {
		t.Fatalf("registered service count = %d, want %d", len(services), len(wantIDs))
	}
	for i, want := range wantIDs {
		if services[i].ID != want {
			t.Fatalf("service[%d] = %q, want %q", i, services[i].ID, want)
		}
	}
	if !IsProviderService(ServiceOpenAI) || !IsProviderService(ServiceAnthropic) || IsProviderService(ServiceGitHub) {
		t.Fatal("provider catalog classification is incorrect")
	}
	if !IsGitRepositoryService(ServiceGitHub) || IsGitRepositoryService(ServiceOpenAI) || IsGitRepositoryService(ServiceAnthropic) {
		t.Fatal("Git catalog classification is incorrect")
	}
	if _, ok := LookupService("unregistered"); ok {
		t.Fatal("unregistered service was accepted")
	}
}

func TestProviderEnvHelpers(t *testing.T) {
	if !IsManagedProviderEnv("OPENAI_API_KEY") {
		t.Fatal("expected OPENAI_API_KEY to be a managed provider env")
	}
	if !IsManagedProviderEnv("ANTHROPIC_API_KEY") {
		t.Fatal("expected ANTHROPIC_API_KEY to be a managed provider env")
	}
	if IsManagedProviderEnv("OPENAI_BASE_URL") || IsManagedProviderEnv("GITHUB_TOKEN") || IsManagedProviderEnv("") {
		t.Fatal("unexpected managed provider env match")
	}

	got := ProviderEnvPrefixes()
	want := []string{"ANTHROPIC_", "OPENAI_"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ProviderEnvPrefixes() = %v, want %v", got, want)
	}
}

func TestServiceDescriptorClientBaseURLFor(t *testing.T) {
	openai, ok := LookupService(ServiceOpenAI)
	if !ok {
		t.Fatal("missing openai descriptor")
	}
	if got := openai.ClientBaseURLFor(""); got != openai.ClientBaseURL {
		t.Fatalf("empty base = %q, want %q", got, openai.ClientBaseURL)
	}
	if got := openai.ClientBaseURLFor("http://rel-api.custom-cp.svc:8080/"); got != "http://rel-api.custom-cp.svc:8080/api/v1/provider/openai/v1" {
		t.Fatalf("custom openai base = %q", got)
	}

	anthropic, ok := LookupService(ServiceAnthropic)
	if !ok {
		t.Fatal("missing anthropic descriptor")
	}
	if got := anthropic.ClientBaseURLFor("http://rel-api.custom-cp.svc:8080"); got != "http://rel-api.custom-cp.svc:8080/api/v1/provider/anthropic" {
		t.Fatalf("custom anthropic base = %q", got)
	}
}
