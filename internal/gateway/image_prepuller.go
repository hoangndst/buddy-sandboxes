package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// PrePullDaemonSetPrefix is the name prefix for per-image pre-pull DaemonSets.
	PrePullDaemonSetPrefix = "buddy-agent-prepull"

	prePullComponentLabel = "image-prepuller"
	prePullManagedByLabel = buddyAPISubject
	prePullSpecHashAnn    = "buddy.io/prepull-spec-hash"
	prePullImageAnn       = "buddy.io/prepull-image"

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

	ns := strings.TrimSpace(os.Getenv("BUDDY_PREPULL_NAMESPACE"))
	if ns == "" {
		ns = strings.TrimSpace(os.Getenv("BUDDY_SYSTEM_NAMESPACE"))
	}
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

// ImagePrePuller reconciles per-image pre-pull DaemonSets for all enabled harness images.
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

// Reconcile ensures one isolated DaemonSet exists per unique enabled harness image and prunes stale ones.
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

	desiredImages := resolveEnabledPrePullImages(items)
	desiredByName := make(map[string]string, len(desiredImages))
	for _, img := range desiredImages {
		desiredByName[prePullDaemonSetName(img)] = img
	}

	var existingList appsv1.DaemonSetList
	if err := p.client.List(ctx, &existingList,
		client.InNamespace(p.cfg.Namespace),
		client.MatchingLabels(map[string]string{
			"app.kubernetes.io/component":  prePullComponentLabel,
			"app.kubernetes.io/managed-by": prePullManagedByLabel,
		}),
	); err != nil {
		return fmt.Errorf("list prepull daemonsets: %w", err)
	}

	for i := range existingList.Items {
		ds := &existingList.Items[i]
		if _, keep := desiredByName[ds.Name]; !keep {
			if err := p.client.Delete(ctx, ds); err != nil && !k8serrors.IsNotFound(err) {
				return fmt.Errorf("delete stale prepull daemonset %q: %w", ds.Name, err)
			}
		}
	}

	for _, img := range desiredImages {
		if err := p.reconcileImageDaemonSet(ctx, img); err != nil {
			return err
		}
	}
	return nil
}

func (p *ImagePrePuller) reconcileImageDaemonSet(ctx context.Context, image string) error {
	desired := p.desiredImageDaemonSet(image)
	desiredHash := desired.Annotations[prePullSpecHashAnn]
	key := client.ObjectKey{Namespace: p.cfg.Namespace, Name: desired.Name}

	var existing appsv1.DaemonSet
	err := p.client.Get(ctx, key, &existing)
	if k8serrors.IsNotFound(err) {
		createErr := p.client.Create(ctx, desired)
		if createErr == nil {
			return nil
		}
		if !k8serrors.IsAlreadyExists(createErr) {
			return fmt.Errorf("create prepull daemonset %q: %w", desired.Name, createErr)
		}
	} else if err != nil {
		return fmt.Errorf("get prepull daemonset %q: %w", desired.Name, err)
	} else if existing.Annotations[prePullSpecHashAnn] == desiredHash {
		return nil
	}

	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var current appsv1.DaemonSet
		if err := p.client.Get(ctx, key, &current); err != nil {
			if k8serrors.IsNotFound(err) {
				return p.client.Create(ctx, desired)
			}
			return err
		}
		if current.Annotations[prePullSpecHashAnn] == desiredHash {
			return nil
		}
		current.Labels = desired.Labels
		if current.Annotations == nil {
			current.Annotations = make(map[string]string, len(desired.Annotations))
		}
		for k, v := range desired.Annotations {
			current.Annotations[k] = v
		}
		current.Spec.Template = desired.Spec.Template
		return p.client.Update(ctx, &current)
	})
}

func (p *ImagePrePuller) desiredImageDaemonSet(image string) *appsv1.DaemonSet {
	dsName := prePullDaemonSetName(image)
	labels := map[string]string{
		"app.kubernetes.io/name":       dsName,
		"app.kubernetes.io/component":  prePullComponentLabel,
		"app.kubernetes.io/managed-by": prePullManagedByLabel,
	}

	automount := false
	runAsNonRoot := true
	runAsUser := int64(65532)
	allowPrivEsc := false
	readOnlyRoot := true

	secCtx := &corev1.SecurityContext{
		AllowPrivilegeEscalation: &allowPrivEsc,
		ReadOnlyRootFilesystem:   &readOnlyRoot,
		RunAsNonRoot:             &runAsNonRoot,
		RunAsUser:                &runAsUser,
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}

	template := corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{
			Labels: labels,
		},
		Spec: corev1.PodSpec{
			AutomountServiceAccountToken: &automount,
			Tolerations: []corev1.Toleration{
				{Operator: corev1.TolerationOpExists},
			},
			Affinity: &corev1.Affinity{
				NodeAffinity: &corev1.NodeAffinity{
					RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
						NodeSelectorTerms: []corev1.NodeSelectorTerm{
							{
								MatchExpressions: []corev1.NodeSelectorRequirement{
									{
										Key:      "node-role.kubernetes.io/control-plane",
										Operator: corev1.NodeSelectorOpDoesNotExist,
									},
								},
							},
						},
					},
				},
			},
			InitContainers: []corev1.Container{
				{
					Name:            "prepull",
					Image:           image,
					ImagePullPolicy: corev1.PullIfNotPresent,
					Command:         []string{"/bin/true"},
					SecurityContext: secCtx,
					Resources: corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("10m"),
							corev1.ResourceMemory: resource.MustParse("16Mi"),
						},
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("100m"),
							corev1.ResourceMemory: resource.MustParse("64Mi"),
						},
					},
				},
			},
			Containers: []corev1.Container{
				{
					Name:            "pause",
					Image:           p.cfg.PauseImage,
					ImagePullPolicy: corev1.PullIfNotPresent,
					SecurityContext: secCtx,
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
	}

	specHash := computePrePullSpecHash(image, p.cfg.PauseImage, template)

	return &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dsName,
			Namespace: p.cfg.Namespace,
			Labels:    labels,
			Annotations: map[string]string{
				prePullImageAnn:    image,
				prePullSpecHashAnn: specHash,
			},
		},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app.kubernetes.io/name": dsName,
				},
			},
			Template: template,
		},
	}
}

func computePrePullSpecHash(image, pauseImage string, template corev1.PodTemplateSpec) string {
	raw, _ := json.Marshal(struct {
		Image      string                 `json:"image"`
		PauseImage string                 `json:"pauseImage"`
		Template   corev1.PodTemplateSpec `json:"template"`
	}{
		Image:      image,
		PauseImage: pauseImage,
		Template:   template,
	})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func prePullDaemonSetName(image string) string {
	sum := sha256.Sum256([]byte(image))
	return fmt.Sprintf("%s-%s", PrePullDaemonSetPrefix, hex.EncodeToString(sum[:6]))
}

func resolveEnabledPrePullImages(harnesses []store.Harness) []string {
	seen := make(map[string]struct{}, len(harnesses))
	out := make([]string, 0, len(harnesses))
	for _, h := range harnesses {
		// Never execute untrusted custom-harness image binaries outside their isolated sandbox RuntimeClass and NetworkPolicy.
		if !h.Enabled || !h.Builtin {
			continue
		}
		resolved := agents.ResolveHarness(&agents.HarnessSpec{
			ID:      h.ID,
			Image:   h.Image,
			Builtin: h.Builtin,
		})
		img := strings.TrimSpace(resolved.Image)
		if img == "" || strings.HasSuffix(img, ":local") {
			continue
		}
		if _, dup := seen[img]; dup {
			continue
		}
		seen[img] = struct{}{}
		out = append(out, img)
	}
	sort.Strings(out)
	return out
}
