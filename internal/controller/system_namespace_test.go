package controller

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
)

func TestSandboxReconcilerSystemNamespacePropagation(t *testing.T) {
	const customNS = "custom-cp"
	const customEgress = "rel-egress.custom-cp.svc.cluster.local:9080"
	const customAPI = "http://rel-api.custom-cp.svc:8080"

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1 scheme: %v", err)
	}
	if err := networkingv1.AddToScheme(scheme); err != nil {
		t.Fatalf("add networkingv1 scheme: %v", err)
	}
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add sandboxes scheme: %v", err)
	}

	boolTrue := true
	gitSpec := &sandboxesv1alpha1.GitRepositorySpec{
		URL: "https://github.com/org/repo.git",
	}
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-ns-test",
			Namespace: "tenant-alpha",
			UID:       types.UID("uid-ns-1"),
			Annotations: map[string]string{
				gitCredentialRedemptionAnnotation: labelValueTrue,
			},
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Network: sandboxesv1alpha1.NetworkSpec{
				AllowDNS:         &boolTrue,
				AllowAPIBroker:   true,
				AllowInternetWeb: &boolTrue,
				AllowedDomains:   []string{"example.com"},
			},
			Workspace: sandboxesv1alpha1.WorkspaceSpec{
				Git: gitSpec,
			},
		},
	}

	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
	r := &SandboxReconciler{
		Client:            cl,
		Scheme:            scheme,
		SystemNamespace:   customNS,
		EgressGatewayAddr: customEgress,
		APIInternalURL:    customAPI,
	}

	if err := r.reconcileNetworkPolicy(context.Background(), sbx, "sbx-ns-test-netpol"); err != nil {
		t.Fatalf("reconcileNetworkPolicy: %v", err)
	}

	var netpol networkingv1.NetworkPolicy
	if err := cl.Get(context.Background(), types.NamespacedName{Namespace: sbx.Namespace, Name: "sbx-ns-test-netpol"}, &netpol); err != nil {
		t.Fatalf("get netpol: %v", err)
	}

	if len(netpol.Spec.Ingress) != 1 || len(netpol.Spec.Ingress[0].From) != 1 {
		t.Fatalf("unexpected ingress rules: %+v", netpol.Spec.Ingress)
	}
	if got := netpol.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]; got != customNS {
		t.Fatalf("ingress namespace = %q, want %q", got, customNS)
	}

	controlPeers := 0
	for _, rule := range netpol.Spec.Egress {
		for _, peer := range rule.To {
			if peer.PodSelector == nil {
				continue
			}
			app := peer.PodSelector.MatchLabels["app.kubernetes.io/name"]
			if app == "buddy-api" || app == "buddy-egress-gateway" || app == "buddy-connector-gateway" {
				if peer.NamespaceSelector != nil {
					controlPeers++
					if got := peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]; got != customNS {
						t.Fatalf("egress peer %s namespace = %q, want %q", app, got, customNS)
					}
				}
			}
		}
	}
	if controlPeers != 4 {
		t.Fatalf("expected 4 cross-namespace control-plane egress peers, got %d", controlPeers)
	}

	if err := r.reconcileGitBrokerNetworkPolicy(context.Background(), sbx, "sbx-ns-test-git-netpol"); err != nil {
		t.Fatalf("reconcileGitBrokerNetworkPolicy: %v", err)
	}
	var gitNetpol networkingv1.NetworkPolicy
	if err := cl.Get(context.Background(), types.NamespacedName{Namespace: sbx.Namespace, Name: "sbx-ns-test-git-netpol"}, &gitNetpol); err != nil {
		t.Fatalf("get git netpol: %v", err)
	}
	if got := gitNetpol.Spec.Egress[0].To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]; got != customNS {
		t.Fatalf("git broker netpol namespace = %q, want %q", got, customNS)
	}

	if got := r.egressGatewayAddr(); got != customEgress {
		t.Fatalf("egressGatewayAddr() = %q, want %q", got, customEgress)
	}
	if got := r.apiInternalURL(); got != customAPI {
		t.Fatalf("apiInternalURL() = %q, want %q", got, customAPI)
	}

	gitInit := r.buildGitInitContainer(sbx, defaultMountPath, gitSpec, true, "")
	var foundGitBrokerURL string
	for _, env := range gitInit.Env {
		if env.Name == "GIT_BROKER_URL" {
			foundGitBrokerURL = env.Value
		}
	}
	if foundGitBrokerURL != customAPI {
		t.Fatalf("GIT_BROKER_URL = %q, want %q", foundGitBrokerURL, customAPI)
	}
}

func TestNetworkProfileReconcilerSystemNamespacePropagation(t *testing.T) {
	const customNS = "custom-cp"
	r := &NetworkProfileReconciler{SystemNamespace: customNS}
	boolTrue := true
	profile := &sandboxesv1alpha1.NetworkProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "np-ns-test",
			Namespace: "tenant-alpha",
		},
		Spec: sandboxesv1alpha1.NetworkProfileSpec{
			AllowInternetWeb: &boolTrue,
			AllowAPIBroker:   true,
			AllowedDomains:   []string{"example.com"},
		},
	}

	netpol := r.buildNetworkPolicy(profile, "np-ns-test-netpol")
	controlPeers := 0
	for _, rule := range netpol.Spec.Egress {
		for _, peer := range rule.To {
			if peer.NamespaceSelector != nil && peer.PodSelector != nil {
				app := peer.PodSelector.MatchLabels["app.kubernetes.io/name"]
				if app == "buddy-api" || app == "buddy-egress-gateway" || app == "buddy-connector-gateway" {
					controlPeers++
					if got := peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]; got != customNS {
						t.Fatalf("networkprofile peer %s namespace = %q, want %q", app, got, customNS)
					}
				}
			}
		}
	}
	if controlPeers != 3 {
		t.Fatalf("expected 3 cross-namespace peers, got %d", controlPeers)
	}
}
