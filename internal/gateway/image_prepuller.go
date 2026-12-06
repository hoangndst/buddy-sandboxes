package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// PrePullDaemonSetName is the DaemonSet name used to pre-pull enabled harness images onto cluster nodes.
	PrePullDaemonSetName = "buddy-agent-prepull"

	defaultPrePullNamespace  = "buddy-sandboxes-system"
	defaultPrePullPauseImage = "registry.k8s.io/pause:3.10"
	defaultPrePullInterval   = 5 * time.Minute
)

// ImagePrePullConfig configures the node-level harness image pre-pull DaemonSet reconciler.
type ImagePrePullConfig struct {
	Enabled    bool
	Namespace  string
	PauseImage string
	Interval   time.Duration
}

// LoadImagePrePullConfigFromEnv reads pre-pull reconciler settings from environment variables.
func LoadImagePrePullConfigFromEnv() ImagePrePullConfig {
	rawEnabled := strings.TrimSpace(os.Getenv("BUDDY_IMAGE_PREPULL_ENABLED"))
	enabled := rawEnabled == "" || (!strings.EqualFold(rawEnabled, "false") && rawEnabled != "0")

	ns := strings.TrimSpace(os.Getenv("BUDDY_SYSTEM_NAMESPACE"))
	if ns == "" {
		ns = strings.TrimSpace(os.Getenv("POD_NAMESPACE"))
	}
	if ns == "" {
		ns = defaultPrePullNamespace
	}

	pauseImg := strings.TrimSpace(os.Getenv("BUDDY_PREPULL_PAUSE_IMAGE"))
	if pauseImg == "" {
		pauseImg = defaultPrePullPauseImage
	}

	return ImagePrePullConfig{
		Enabled:    enabled,
		Namespace:  ns,
		PauseImage: pauseImg,
		Interval:   defaultPrePullInterval,
	}
}

// HarnessLister lists registered harnesses for pre-pull reconciliation.
type HarnessLister interface {
	ListHarnesses(ctx context.Context) ([]store.Harness, error)
}

// ImagePrePuller reconciles the buddy-agent-prepull DaemonSet with all enabled harness images.
type ImagePrePuller struct {
	client    client.Client
	harnesses HarnessLister
	cfg       ImagePrePullConfig
	logger    *slog.Logger

	mu        sync.Mutex
	triggerCh chan struct{}
}

// NewImagePrePuller constructs an ImagePrePuller.
func NewImagePrePuller(k8sClient client.Client, harnesses HarnessLister, cfg ImagePrePullConfig) *ImagePrePuller {
	if cfg.Namespace == "" {
		cfg.Namespace = defaultPrePullNamespace
	}
	if cfg.PauseImage == "" {
		cfg.PauseImage = defaultPrePullPauseImage
	}
	if cfg.Interval <= 0 {
		cfg.Interval = defaultPrePullInterval
	}
	return &ImagePrePuller{
		client:    k8sClient,
		harnesses: harnesses,
		cfg:       cfg,
		logger:    slog.Default(),
		triggerCh: make(chan struct{}, 1),
	}
}

// Trigger requests an asynchronous DaemonSet reconciliation.
func (p *ImagePrePuller) Trigger() {
	if p == nil {
		return
	}
	select {
	case p.triggerCh <- struct{}{}:
	default:
	}
}

// Run performs an initial reconciliation and periodically reconciles until ctx is cancelled.
func (p *ImagePrePuller) Run(ctx context.Context) {
	if p == nil || !p.cfg.Enabled || p.client == nil || p.harnesses == nil {
		return
	}
	if err := p.Reconcile(ctx); err != nil && ctx.Err() == nil {
		p.logger.Warn("initial image prepull reconcile failed", "error", err)
	}

	ticker := time.NewTicker(p.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-p.triggerCh:
		}
		if err := p.Reconcile(ctx); err != nil && ctx.Err() == nil {
			p.logger.Warn("image prepull reconcile failed", "error", err)
		}
	}
}

// Reconcile ensures the buddy-agent-prepull DaemonSet matches all enabled harness images.
func (p *ImagePrePuller) Reconcile(ctx context.Context) error {
	if p == nil || p.client == nil || p.harnesses == nil {
		return nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	items, err := p.harnesses.ListHarnesses(ctx)
	if err != nil {
		return fmt.Errorf("list harnesses: %w", err)
	}

	initContainers := buildPrePullInitContainers(items)
	key := client.ObjectKey{Namespace: p.cfg.Namespace, Name: PrePullDaemonSetName}

	var existing appsv1.DaemonSet
	getErr := p.client.Get(ctx, key, &existing)
	if len(initContainers) == 0 {
		if getErr == nil {
			if err := p.client.Delete(ctx, &existing); err != nil && !k8serrors.IsNotFound(err) {
				return fmt.Errorf("delete empty prepull daemonset: %w", err)
			}
		} else if !k8serrors.IsNotFound(getErr) {
			return fmt.Errorf("get prepull daemonset: %w", getErr)
		}
		return nil
	}

	desired := p.desiredDaemonSet(initContainers)
	if k8serrors.IsNotFound(getErr) {
		if err := p.client.Create(ctx, desired); err != nil {
			return fmt.Errorf("create prepull daemonset: %w", err)
		}
		return nil
	}
	if getErr != nil {
		return fmt.Errorf("get prepull daemonset: %w", getErr)
	}

	existing.Labels = desired.Labels
	existing.Spec = desired.Spec
	if err := p.client.Update(ctx, &existing); err != nil {
		return fmt.Errorf("update prepull daemonset: %w", err)
	}
	return nil
}

func (p *ImagePrePuller) desiredDaemonSet(initContainers []corev1.Container) *appsv1.DaemonSet {
	labels := map[string]string{
		"app.kubernetes.io/name":       PrePullDaemonSetName,
		"app.kubernetes.io/component":  "image-prepuller",
		"app.kubernetes.io/managed-by": "buddy-api",
	}

	automount := false
	runAsNonRoot := true
	runAsUser := int64(65532)
	allowPrivEsc := false
	readOnlyRoot := true

	pauseSecurity := &corev1.SecurityContext{
		AllowPrivilegeEscalation: &allowPrivEsc,
		ReadOnlyRootFilesystem:   &readOnlyRoot,
		RunAsNonRoot:             &runAsNonRoot,
		RunAsUser:                &runAsUser,
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}

	return &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      PrePullDaemonSetName,
			Namespace: p.cfg.Namespace,
			Labels:    labels,
		},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app.kubernetes.io/name": PrePullDaemonSetName,
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
				},
				Spec: corev1.PodSpec{
					AutomountServiceAccountToken: &automount,
					Tolerations: []corev1.Toleration{
						{Operator: corev1.TolerationOpExists},
					},
					InitContainers: initContainers,
					Containers: []corev1.Container{
						{
							Name:            "pause",
							Image:           p.cfg.PauseImage,
							ImagePullPolicy: corev1.PullIfNotPresent,
							SecurityContext: pauseSecurity,
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("5m"),
									corev1.ResourceMemory: resource.MustParse("8Mi"),
								},
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("20m"),
									corev1.ResourceMemory: resource.MustParse("16Mi"),
								},
							},
						},
					},
				},
			},
		},
	}
}

func buildPrePullInitContainers(harnesses []store.Harness) []corev1.Container {
	sorted := make([]store.Harness, 0, len(harnesses))
	for _, h := range harnesses {
		if h.Enabled {
			sorted = append(sorted, h)
		}
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ID < sorted[j].ID
	})

	allowPrivEsc := false
	readOnlyRoot := true
	runAsNonRoot := true
	runAsUser := int64(65532)
	secCtx := &corev1.SecurityContext{
		AllowPrivilegeEscalation: &allowPrivEsc,
		ReadOnlyRootFilesystem:   &readOnlyRoot,
		RunAsNonRoot:             &runAsNonRoot,
		RunAsUser:                &runAsUser,
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}
	reqs := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("10m"),
			corev1.ResourceMemory: resource.MustParse("16Mi"),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("100m"),
			corev1.ResourceMemory: resource.MustParse("64Mi"),
		},
	}

	seenImages := make(map[string]struct{}, len(sorted))
	seenNames := make(map[string]struct{}, len(sorted))
	out := make([]corev1.Container, 0, len(sorted))
	for _, h := range sorted {
		resolved := agents.ResolveHarness(&agents.HarnessSpec{
			ID:      h.ID,
			Image:   h.Image,
			Builtin: h.Builtin,
		})
		img := strings.TrimSpace(resolved.Image)
		if img == "" {
			continue
		}
		if _, dup := seenImages[img]; dup {
			continue
		}
		seenImages[img] = struct{}{}

		name := sanitizePrePullContainerName(h.ID, seenNames)
		out = append(out, corev1.Container{
			Name:            name,
			Image:           img,
			ImagePullPolicy: corev1.PullIfNotPresent,
			Command:         []string{"/bin/true"},
			SecurityContext: secCtx,
			Resources:       reqs,
		})
	}
	return out
}

func sanitizePrePullContainerName(id string, seen map[string]struct{}) string {
	var b strings.Builder
	b.WriteString("prepull-")
	for _, r := range strings.ToLower(strings.TrimSpace(id)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	candidate := strings.Trim(b.String(), "-")
	if len(candidate) > 55 {
		candidate = strings.TrimRight(candidate[:55], "-")
	}
	if candidate == "" || candidate == "prepull" {
		candidate = "prepull-harness"
	}
	if _, exists := seen[candidate]; exists {
		sum := sha256.Sum256([]byte(id))
		candidate = fmt.Sprintf("%s-%s", candidate, hex.EncodeToString(sum[:3]))
	}
	seen[candidate] = struct{}{}
	return candidate
}
