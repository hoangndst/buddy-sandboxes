package controller

import (
	"context"
	"encoding/json"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
)

func TestNetworkSpecExplicitFalseSurvivesRoundTrip(t *testing.T) {
	orig := sandboxesv1alpha1.NetworkSpec{
		AllowInternetWeb:     ptrBool(false),
		AllowDNS:             ptrBool(false),
		BlockClusterInternal: ptrBool(false),
		BlockMetadataService: ptrBool(false),
	}

	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var decoded sandboxesv1alpha1.NetworkSpec
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	checks := []struct {
		name string
		val  *bool
	}{
		{"AllowInternetWeb", decoded.AllowInternetWeb},
		{"AllowDNS", decoded.AllowDNS},
		{"BlockClusterInternal", decoded.BlockClusterInternal},
		{"BlockMetadataService", decoded.BlockMetadataService},
	}
	for _, tc := range checks {
		if tc.val == nil {
			t.Fatalf("%s is nil after JSON round-trip (raw=%s)", tc.name, string(raw))
		}
		if *tc.val {
			t.Fatalf("%s = true after JSON round-trip, want false", tc.name)
		}
	}
}

func TestResolveNetworkInlineDenyInternet(t *testing.T) {
	reconciler := &SandboxReconciler{}
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sb-deny-internet",
			Namespace: "default",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Network: sandboxesv1alpha1.NetworkSpec{
				AllowInternetWeb: ptrBool(false),
				AllowDNS:         ptrBool(false),
			},
		},
	}

	resolved, err := reconciler.resolveNetwork(context.Background(), sbx)
	if err != nil {
		t.Fatalf("resolveNetwork failed: %v", err)
	}
	if resolved.AllowInternetWeb {
		t.Fatalf("resolved.AllowInternetWeb = true, want false")
	}
	if resolved.AllowDNS {
		t.Fatalf("resolved.AllowDNS = true, want false")
	}
	if !resolved.BlockClusterInternal {
		t.Fatalf("resolved.BlockClusterInternal = false, want true")
	}
	if !resolved.BlockMetadataService {
		t.Fatalf("resolved.BlockMetadataService = false, want true")
	}
}

func TestNetworkPolicyInlineDenyHasNoOpenInternetCIDR(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme client-go failed: %v", err)
	}
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme sandboxes failed: %v", err)
	}

	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sb-deny-netpol",
			Namespace: "default",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Network: sandboxesv1alpha1.NetworkSpec{
				AllowInternetWeb: ptrBool(false),
				AllowDNS:         ptrBool(true),
			},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
	reconciler := &SandboxReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	const netpolName = "sb-deny-netpol-netpol"
	if err := reconciler.reconcileNetworkPolicy(context.Background(), sbx, netpolName); err != nil {
		t.Fatalf("reconcileNetworkPolicy failed: %v", err)
	}

	var netpol networkingv1.NetworkPolicy
	if err := fakeClient.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: netpolName}, &netpol); err != nil {
		t.Fatalf("Get NetworkPolicy failed: %v", err)
	}

	for _, rule := range netpol.Spec.Egress {
		for _, peer := range rule.To {
			if peer.IPBlock != nil && peer.IPBlock.CIDR == "0.0.0.0/0" {
				t.Fatalf("found unexpected 0.0.0.0/0 IPBlock in NetworkPolicy egress rules: %+v", peer.IPBlock)
			}
		}
	}
}

func TestNetworkSpecUnsetStillDefaultsTrue(t *testing.T) {
	reconciler := &SandboxReconciler{}
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sb-default-net",
			Namespace: "default",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Network: sandboxesv1alpha1.NetworkSpec{},
		},
	}

	resolved, err := reconciler.resolveNetwork(context.Background(), sbx)
	if err != nil {
		t.Fatalf("resolveNetwork failed: %v", err)
	}
	if !resolved.AllowInternetWeb {
		t.Fatalf("resolved.AllowInternetWeb = false, want true")
	}
	if !resolved.AllowDNS {
		t.Fatalf("resolved.AllowDNS = false, want true")
	}
	if !resolved.BlockClusterInternal {
		t.Fatalf("resolved.BlockClusterInternal = false, want true")
	}
	if !resolved.BlockMetadataService {
		t.Fatalf("resolved.BlockMetadataService = false, want true")
	}
}
