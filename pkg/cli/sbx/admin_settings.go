package sbx

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type policyFlags struct {
	pods           string
	pvc            string
	storage        string
	requestsCPU    string
	requestsMemory string
	limitsCPU      string
	limitsMemory   string
	defaultCPUReq  string
	defaultMemReq  string
	defaultCPULim  string
	defaultMemLim  string
}

func bindPolicyFlags(fs *pflag.FlagSet, pf *policyFlags) {
	fs.StringVar(&pf.pods, "pods", "", "ResourceQuota pods limit (positive integer)")
	fs.StringVar(&pf.pvc, "pvc", "", "ResourceQuota persistentvolumeclaims limit (positive integer)")
	fs.StringVar(&pf.storage, "storage", "", "ResourceQuota requests.storage limit (e.g. 20Gi)")
	fs.StringVar(&pf.requestsCPU, "requests-cpu", "", "ResourceQuota requests.cpu limit (e.g. 4)")
	fs.StringVar(&pf.requestsMemory, "requests-memory", "", "ResourceQuota requests.memory limit (e.g. 8Gi)")
	fs.StringVar(&pf.limitsCPU, "limits-cpu", "", "ResourceQuota limits.cpu limit (e.g. 8)")
	fs.StringVar(&pf.limitsMemory, "limits-memory", "", "ResourceQuota limits.memory limit (e.g. 16Gi)")
	fs.StringVar(&pf.defaultCPUReq, "default-cpu-request", "", "LimitRange default CPU request (e.g. 250m)")
	fs.StringVar(&pf.defaultMemReq, "default-memory-request", "", "LimitRange default memory request (e.g. 256Mi)")
	fs.StringVar(&pf.defaultCPULim, "default-cpu-limit", "", "LimitRange default CPU limit (e.g. 1)")
	fs.StringVar(&pf.defaultMemLim, "default-memory-limit", "", "LimitRange default memory limit (e.g. 1Gi)")
}

func buildPolicyPatch(cmd *cobra.Command, pf *policyFlags) (apiv1.UpdateNamespacePolicyRequest, bool) {
	fs := cmd.Flags()
	var patch apiv1.UpdateNamespacePolicyRequest
	changed := false

	setQuota := func(flag, key, val string) {
		if !fs.Changed(flag) {
			return
		}
		if patch.ResourceQuota == nil {
			patch.ResourceQuota = make(map[string]string)
		}
		patch.ResourceQuota[key] = strings.TrimSpace(val)
		changed = true
	}
	setReq := func(flag, key, val string) {
		if !fs.Changed(flag) {
			return
		}
		if patch.DefaultRequests == nil {
			patch.DefaultRequests = make(map[string]string)
		}
		patch.DefaultRequests[key] = strings.TrimSpace(val)
		changed = true
	}
	setLim := func(flag, key, val string) {
		if !fs.Changed(flag) {
			return
		}
		if patch.DefaultLimits == nil {
			patch.DefaultLimits = make(map[string]string)
		}
		patch.DefaultLimits[key] = strings.TrimSpace(val)
		changed = true
	}

	setQuota("pods", "pods", pf.pods)
	setQuota("pvc", "persistentvolumeclaims", pf.pvc)
	setQuota("storage", "requests.storage", pf.storage)
	setQuota("requests-cpu", "requests.cpu", pf.requestsCPU)
	setQuota("requests-memory", "requests.memory", pf.requestsMemory)
	setQuota("limits-cpu", "limits.cpu", pf.limitsCPU)
	setQuota("limits-memory", "limits.memory", pf.limitsMemory)
	setReq("default-cpu-request", "cpu", pf.defaultCPUReq)
	setReq("default-memory-request", "memory", pf.defaultMemReq)
	setLim("default-cpu-limit", "cpu", pf.defaultCPULim)
	setLim("default-memory-limit", "memory", pf.defaultMemLim)

	return patch, changed
}

func mergeClientTenantPolicy(base *apiv1.TenantPolicy, patch apiv1.UpdateNamespacePolicyRequest) apiv1.TenantPolicy {
	out := apiv1.TenantPolicy{
		ResourceQuota:   make(map[string]string),
		DefaultRequests: make(map[string]string),
		DefaultLimits:   make(map[string]string),
	}
	if base != nil {
		maps.Copy(out.ResourceQuota, base.ResourceQuota)
		maps.Copy(out.DefaultRequests, base.DefaultRequests)
		maps.Copy(out.DefaultLimits, base.DefaultLimits)
	}
	maps.Copy(out.ResourceQuota, patch.ResourceQuota)
	maps.Copy(out.DefaultRequests, patch.DefaultRequests)
	maps.Copy(out.DefaultLimits, patch.DefaultLimits)
	return out
}

func newAdminCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	cmd := &cobra.Command{
		Use:   "admin",
		Short: "Administrator operations for platform settings and tenant namespace quotas",
	}
	cmd.AddCommand(newAdminSettingsCmd(opt))
	cmd.AddCommand(newAdminNamespaceCmd(opt))
	return cmd
}

func newAdminSettingsCmd(opt *RootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "settings",
		Short: "Inspect and update runtime platform settings and default tenant quota policy",
	}
	cmd.AddCommand(newAdminSettingsGetCmd(opt))
	cmd.AddCommand(newAdminSettingsSetCmd(opt))
	return cmd
}

func newAdminSettingsGetCmd(opt *RootOptions) *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Get current runtime platform settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			settings, err := c.GetSystemSettings(cmd.Context())
			if err != nil {
				return err
			}
			return writeSystemSettings(cmd.OutOrStdout(), settings, output)
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "Output format (json)")
	return cmd
}

func newAdminSettingsSetCmd(opt *RootOptions) *cobra.Command {
	var (
		maxOwnedNamespaces  int
		provisioningEnabled bool
		tenantLimit         int
		concurrentLimit     int
		applyToExisting     bool
		output              string
		pf                  policyFlags
	)
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Update runtime platform settings and default tenant quota policy",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fs := cmd.Flags()
			var req apiv1.UpdateSystemSettingsRequest
			hasSettingChange := false
			if fs.Changed("max-owned-namespaces") {
				req.DefaultMaxOwnedNamespaces = &maxOwnedNamespaces
				hasSettingChange = true
			}
			if fs.Changed("provisioning-enabled") {
				req.ProvisioningEnabled = &provisioningEnabled
				hasSettingChange = true
			}
			if fs.Changed("tenant-limit") {
				req.ProvisioningTenantLimit = &tenantLimit
				hasSettingChange = true
			}
			if fs.Changed("concurrent-limit") {
				req.ProvisioningConcurrentLimit = &concurrentLimit
				hasSettingChange = true
			}
			patch, hasPolicyChange := buildPolicyPatch(cmd, &pf)
			if !hasSettingChange && !hasPolicyChange {
				return fmt.Errorf("at least one settings or policy flag must be specified")
			}

			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			if hasPolicyChange {
				current, err := c.GetSystemSettings(cmd.Context())
				if err != nil {
					return fmt.Errorf("load current system settings before updating policy: %w", err)
				}
				merged := mergeClientTenantPolicy(current.DefaultTenantPolicy, patch)
				req.DefaultTenantPolicy = &merged
			}
			if fs.Changed("apply-to-existing") {
				req.ApplyToExisting = applyToExisting
			}
			updated, err := c.UpdateSystemSettings(cmd.Context(), &req)
			if err != nil {
				return err
			}
			return writeSystemSettings(cmd.OutOrStdout(), updated, output)
		},
	}

	fs := cmd.Flags()
	fs.IntVar(&maxOwnedNamespaces, "max-owned-namespaces", 0, "Default owned namespace limit per user")
	fs.BoolVar(&provisioningEnabled, "provisioning-enabled", false, "Enable or disable personal namespace provisioning")
	fs.IntVar(&tenantLimit, "tenant-limit", 0, "Maximum number of managed tenant namespaces")
	fs.IntVar(&concurrentLimit, "concurrent-limit", 0, "Maximum concurrent namespace provisioning operations")
	fs.BoolVar(&applyToExisting, "apply-to-existing", false, "Propagate policy updates to non-overridden namespaces")
	fs.StringVarP(&output, "output", "o", "", "Output format (json)")
	bindPolicyFlags(fs, &pf)
	return cmd
}

func newAdminNamespaceCmd(opt *RootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "namespace",
		Aliases: []string{"namespaces"},
		Short:   "Manage per-namespace tenant quota policies",
	}
	cmd.AddCommand(newAdminNamespacePolicyCmd(opt))
	return cmd
}

func newAdminNamespacePolicyCmd(opt *RootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Inspect, override, or reset a managed namespace's quota policy",
	}
	cmd.AddCommand(newAdminNamespacePolicyGetCmd(opt))
	cmd.AddCommand(newAdminNamespacePolicySetCmd(opt))
	cmd.AddCommand(newAdminNamespacePolicyResetCmd(opt))
	return cmd
}

func newAdminNamespacePolicyGetCmd(opt *RootOptions) *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "get <namespace>",
		Short: "Get effective quota policy and usage for a managed namespace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			policy, err := c.GetNamespacePolicy(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return writeNamespacePolicy(cmd.OutOrStdout(), policy, output)
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "Output format (json)")
	return cmd
}

func newAdminNamespacePolicySetCmd(opt *RootOptions) *cobra.Command {
	var (
		output string
		pf     policyFlags
	)
	cmd := &cobra.Command{
		Use:   "set <namespace>",
		Short: "Override quota policy values for a managed namespace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			patch, changed := buildPolicyPatch(cmd, &pf)
			if !changed {
				return fmt.Errorf("at least one policy flag must be specified")
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			policy, err := c.UpdateNamespacePolicy(cmd.Context(), args[0], &patch)
			if err != nil {
				return err
			}
			return writeNamespacePolicy(cmd.OutOrStdout(), policy, output)
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "Output format (json)")
	bindPolicyFlags(cmd.Flags(), &pf)
	return cmd
}

func newAdminNamespacePolicyResetCmd(opt *RootOptions) *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "reset <namespace>",
		Short: "Reset a managed namespace's quota policy to the global default",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			policy, err := c.ResetNamespacePolicy(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return writeNamespacePolicy(cmd.OutOrStdout(), policy, output)
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "Output format (json)")
	return cmd
}

func writeJSONOutput(out io.Writer, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(data))
	return err
}

func writeSystemSettings(out io.Writer, s *apiv1.SystemSettingsResponse, output string) error {
	if output == outputJSON {
		return writeJSONOutput(out, s)
	}
	w := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintf(w, "DEFAULT MAX OWNED NAMESPACES\t%d\n", s.DefaultMaxOwnedNamespaces)
	_, _ = fmt.Fprintf(w, "PROVISIONING ENABLED\t%t\n", s.ProvisioningEnabled)
	_, _ = fmt.Fprintf(w, "PROVISIONING TENANT LIMIT\t%d\n", s.ProvisioningTenantLimit)
	_, _ = fmt.Fprintf(w, "PROVISIONING CONCURRENT LIMIT\t%d\n", s.ProvisioningConcurrentLimit)
	if s.DefaultTenantPolicy != nil {
		writePolicySection(w, "DEFAULT ", *s.DefaultTenantPolicy, nil, nil)
	}
	return w.Flush()
}

func writeNamespacePolicy(out io.Writer, p *apiv1.NamespacePolicyResponse, output string) error {
	if output == outputJSON {
		return writeJSONOutput(out, p)
	}
	updatedAt := "-"
	if p.UpdatedAt != nil && !p.UpdatedAt.IsZero() {
		updatedAt = p.UpdatedAt.UTC().Format(time.RFC3339)
	}
	w := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintf(w, "NAMESPACE\t%s\n", p.Namespace)
	_, _ = fmt.Fprintf(w, "POLICY VERSION\t%s\n", emptyDash(p.PolicyVersion))
	_, _ = fmt.Fprintf(w, "CUSTOM OVERRIDE\t%t\n", p.CustomOverride)
	_, _ = fmt.Fprintf(w, "UPDATED AT\t%s\n", updatedAt)
	writePolicySection(w, "", p.Policy, p.Usage, p.Hard)
	return w.Flush()
}

func writePolicySection(w *tabwriter.Writer, prefix string, p apiv1.TenantPolicy, usage, hard map[string]string) {
	writeSortedMap(w, prefix+"QUOTA", p.ResourceQuota, usage, hard)
	writeSortedMap(w, prefix+"DEFAULT REQUEST", p.DefaultRequests, nil, nil)
	writeSortedMap(w, prefix+"DEFAULT LIMIT", p.DefaultLimits, nil, nil)
}

func writeSortedMap(w *tabwriter.Writer, label string, values, usage, hard map[string]string) {
	if len(values) == 0 {
		return
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(usage) > 0 || len(hard) > 0 {
			hardVal := values[k]
			if hv := hard[k]; hv != "" {
				hardVal = hv
			}
			_, _ = fmt.Fprintf(w, "%s %s\t%s\t(used: %s, hard: %s)\n", label, k, values[k], emptyDash(usage[k]), hardVal)
			continue
		}
		_, _ = fmt.Fprintf(w, "%s %s\t%s\n", label, k, values[k])
	}
}
