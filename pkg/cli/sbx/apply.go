package sbx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"github.com/hoangndst/buddy-sandboxes/pkg/client"
)

const (
	gitopsAPIVersion      = "buddy.io/v1alpha1"
	gitopsAPIVersionAlias = "buddy.io/v1"
	gitopsKindAgent       = "Agent"
	gitopsKindSkill       = "Skill"
	gitopsKindSchedule    = "Schedule"
	outputYAML            = "yaml"
)

type manifestMeta struct {
	Name string `yaml:"name"`
}

type manifestEnvelope struct {
	APIVersion string       `yaml:"apiVersion"`
	Kind       string       `yaml:"kind"`
	Metadata   manifestMeta `yaml:"metadata"`
	Spec       yaml.Node    `yaml:"spec"`
}

type agentManifestSpec struct {
	Description                string  `yaml:"description,omitempty"`
	HarnessID                  string  `yaml:"harnessId"`
	ModelName                  string  `yaml:"modelName,omitempty"`
	CredentialID               *string `yaml:"credentialId,omitempty"`
	SystemPrompt               string  `yaml:"systemPrompt,omitempty"`
	VerificationCommand        string  `yaml:"verificationCommand,omitempty"`
	MaxSteps                   *int    `yaml:"maxSteps,omitempty"`
	TimeoutSeconds             *int    `yaml:"timeoutSeconds,omitempty"`
	VerificationTimeoutSeconds *int    `yaml:"verificationTimeoutSeconds,omitempty"`
	Enabled                    *bool   `yaml:"enabled,omitempty"`
}

type agentManifest struct {
	APIVersion string            `yaml:"apiVersion"`
	Kind       string            `yaml:"kind"`
	Metadata   manifestMeta      `yaml:"metadata"`
	Spec       agentManifestSpec `yaml:"spec"`
}

type skillManifestSpec struct {
	Description string `yaml:"description,omitempty"`
	Content     string `yaml:"content,omitempty"`
	Enabled     *bool  `yaml:"enabled,omitempty"`
}

type skillManifest struct {
	APIVersion string            `yaml:"apiVersion"`
	Kind       string            `yaml:"kind"`
	Metadata   manifestMeta      `yaml:"metadata"`
	Spec       skillManifestSpec `yaml:"spec"`
}

type scheduleManifestSpec struct {
	CronExpr                string  `yaml:"cronExpr"`
	Timezone                string  `yaml:"timezone,omitempty"`
	AgentID                 string  `yaml:"agentId"`
	ThreadID                *string `yaml:"threadId,omitempty"`
	WorkspaceName           string  `yaml:"workspaceName,omitempty"`
	Prompt                  string  `yaml:"prompt"`
	ConcurrencyPolicy       string  `yaml:"concurrencyPolicy,omitempty"`
	StartingDeadlineSeconds *int    `yaml:"startingDeadlineSeconds,omitempty"`
	PreWakeSeconds          *int    `yaml:"preWakeSeconds,omitempty"`
	Suspended               *bool   `yaml:"suspended,omitempty"`
}

type scheduleManifest struct {
	APIVersion string               `yaml:"apiVersion"`
	Kind       string               `yaml:"kind"`
	Metadata   manifestMeta         `yaml:"metadata"`
	Spec       scheduleManifestSpec `yaml:"spec"`
}

func agentToManifest(a apiv1.AgentResponse) agentManifest {
	enabled := a.Enabled
	spec := agentManifestSpec{
		Description:         a.Description,
		HarnessID:           a.HarnessID,
		ModelName:           a.ModelName,
		CredentialID:        a.CredentialID,
		SystemPrompt:        a.SystemPrompt,
		VerificationCommand: a.VerificationCommand,
		Enabled:             &enabled,
	}
	if a.MaxSteps > 0 {
		ms := a.MaxSteps
		spec.MaxSteps = &ms
	}
	if a.TimeoutSeconds > 0 {
		ts := a.TimeoutSeconds
		spec.TimeoutSeconds = &ts
	}
	if a.VerificationTimeoutSeconds > 0 {
		vts := a.VerificationTimeoutSeconds
		spec.VerificationTimeoutSeconds = &vts
	}
	return agentManifest{
		APIVersion: gitopsAPIVersion,
		Kind:       gitopsKindAgent,
		Metadata:   manifestMeta{Name: a.Name},
		Spec:       spec,
	}
}

func skillToManifest(s apiv1.SkillResponse) skillManifest {
	enabled := s.Enabled
	return skillManifest{
		APIVersion: gitopsAPIVersion,
		Kind:       gitopsKindSkill,
		Metadata:   manifestMeta{Name: s.Name},
		Spec: skillManifestSpec{
			Description: s.Description,
			Content:     s.Content,
			Enabled:     &enabled,
		},
	}
}

func scheduleToManifest(s apiv1.ScheduleResponse) scheduleManifest {
	suspended := s.Suspended
	preWake := s.PreWakeSeconds
	return scheduleManifest{
		APIVersion: gitopsAPIVersion,
		Kind:       gitopsKindSchedule,
		Metadata:   manifestMeta{Name: s.Name},
		Spec: scheduleManifestSpec{
			CronExpr:                s.CronExpr,
			Timezone:                s.Timezone,
			AgentID:                 s.AgentID,
			ThreadID:                s.ThreadID,
			WorkspaceName:           s.WorkspaceName,
			Prompt:                  s.Prompt,
			ConcurrencyPolicy:       s.ConcurrencyPolicy,
			StartingDeadlineSeconds: s.StartingDeadlineSeconds,
			PreWakeSeconds:          &preWake,
			Suspended:               &suspended,
		},
	}
}

func marshalManifestsYAML(docs []any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	for _, doc := range docs {
		if err := enc.Encode(doc); err != nil {
			_ = enc.Close()
			return nil, err
		}
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func newApplyCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagFile   string
		flagDryRun bool
	)

	cmd := &cobra.Command{
		Use:   "apply -f <file.yaml>",
		Short: "Apply Agent, Skill, or Schedule definitions from a YAML manifest",
		Long: `Apply creates or updates Agent, Skill, and Schedule resources in PostgreSQL via the
Buddy API using Kubernetes-style YAML manifests (apiVersion: buddy.io/v1alpha1).
Supports multi-document YAML (---) and stdin (-f -).`,
		Example: `  # Apply a single agent or multi-doc manifest
  buddy-sbx apply -f agent.yaml

  # Apply from stdin (round-trip with get -o yaml)
  buddy-sbx get agent my-agent -o yaml | buddy-sbx apply -f -

  # Preview changes without modifying server state
  buddy-sbx apply -f agents.yaml --dry-run`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(flagFile) == "" {
				return errors.New("required flag \"filename\" (-f) not set")
			}
			var raw []byte
			var err error
			if flagFile == "-" {
				raw, err = io.ReadAll(cmd.InOrStdin())
			} else {
				raw, err = os.ReadFile(flagFile)
			}
			if err != nil {
				return fmt.Errorf("read %s: %w", flagFile, err)
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			return runApply(cmd.Context(), c, cmd.OutOrStdout(), raw, flagDryRun)
		},
	}

	cmd.Flags().StringVarP(&flagFile, "filename", "f", "", "YAML file path or '-' for stdin")
	cmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "Validate and preview changes without writing to the server")
	return cmd
}

func decodeManifests(raw []byte) ([]manifestEnvelope, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var docs []manifestEnvelope
	for {
		var env manifestEnvelope
		err := dec.Decode(&env)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode YAML manifest: %w", err)
		}
		if env.APIVersion == "" && env.Kind == "" && env.Metadata.Name == "" {
			continue
		}
		if env.APIVersion != gitopsAPIVersion && env.APIVersion != gitopsAPIVersionAlias {
			return nil, fmt.Errorf("unsupported apiVersion %q (expected %q)", env.APIVersion, gitopsAPIVersion)
		}
		if strings.TrimSpace(env.Metadata.Name) == "" {
			return nil, fmt.Errorf("manifest metadata.name is required for kind %q", env.Kind)
		}
		docs = append(docs, env)
	}
	if len(docs) == 0 {
		return nil, errors.New("no valid manifests found")
	}
	return docs, nil
}

func runApply(ctx context.Context, c *client.Client, out io.Writer, raw []byte, dryRun bool) error {
	docs, err := decodeManifests(raw)
	if err != nil {
		return err
	}

	for _, doc := range docs {
		switch doc.Kind {
		case gitopsKindAgent:
			action, err := applyAgentDoc(ctx, c, doc, dryRun)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(out, "agent/%s %s\n", doc.Metadata.Name, action)
		case gitopsKindSkill:
			action, err := applySkillDoc(ctx, c, doc, dryRun)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(out, "skill/%s %s\n", doc.Metadata.Name, action)
		case gitopsKindSchedule:
			action, err := applyScheduleDoc(ctx, c, doc, dryRun)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(out, "schedule/%s %s\n", doc.Metadata.Name, action)
		default:
			return fmt.Errorf("unsupported kind %q (supported: Agent, Skill, Schedule)", doc.Kind)
		}
	}
	return nil
}

const (
	applyActionCreated          = "created"
	applyActionCreatedDryRun    = "created (dry run)"
	applyActionConfigured       = "configured"
	applyActionConfiguredDryRun = "configured (dry run)"
)

func applyAgentDoc(ctx context.Context, c *client.Client, doc manifestEnvelope, dryRun bool) (string, error) {
	var spec agentManifestSpec
	if doc.Spec.Kind != 0 {
		if err := doc.Spec.Decode(&spec); err != nil {
			return "", fmt.Errorf("decode Agent %q spec: %w", doc.Metadata.Name, err)
		}
	}
	if strings.TrimSpace(spec.HarnessID) == "" {
		return "", fmt.Errorf("agent %q: spec.harnessId is required", doc.Metadata.Name)
	}

	resp, err := c.ListAgents(ctx)
	if err != nil {
		return "", err
	}
	var existing *apiv1.AgentResponse
	for i := range resp.Agents {
		if resp.Agents[i].Name == doc.Metadata.Name {
			existing = &resp.Agents[i]
			break
		}
	}

	if existing == nil {
		if dryRun {
			return applyActionCreatedDryRun, nil
		}
		_, err := c.CreateAgent(ctx, &apiv1.CreateAgentRequest{
			Name:                       doc.Metadata.Name,
			Description:                spec.Description,
			HarnessID:                  spec.HarnessID,
			CredentialID:               spec.CredentialID,
			Enabled:                    spec.Enabled,
			ModelName:                  spec.ModelName,
			SystemPrompt:               spec.SystemPrompt,
			VerificationCommand:        spec.VerificationCommand,
			MaxSteps:                   spec.MaxSteps,
			TimeoutSeconds:             spec.TimeoutSeconds,
			VerificationTimeoutSeconds: spec.VerificationTimeoutSeconds,
		})
		if err != nil {
			return "", err
		}
		return applyActionCreated, nil
	}

	if dryRun {
		return applyActionConfiguredDryRun, nil
	}
	name := doc.Metadata.Name
	desc := spec.Description
	harnessID := spec.HarnessID
	modelName := spec.ModelName
	sysPrompt := spec.SystemPrompt
	verifyCmd := spec.VerificationCommand
	_, err = c.UpdateAgent(ctx, existing.ID, &apiv1.UpdateAgentRequest{
		Name:                       &name,
		Description:                &desc,
		HarnessID:                  &harnessID,
		CredentialID:               spec.CredentialID,
		ModelName:                  &modelName,
		SystemPrompt:               &sysPrompt,
		VerificationCommand:        &verifyCmd,
		MaxSteps:                   spec.MaxSteps,
		TimeoutSeconds:             spec.TimeoutSeconds,
		VerificationTimeoutSeconds: spec.VerificationTimeoutSeconds,
		Enabled:                    spec.Enabled,
	})
	if err != nil {
		return "", err
	}
	return applyActionConfigured, nil
}

func applySkillDoc(ctx context.Context, c *client.Client, doc manifestEnvelope, dryRun bool) (string, error) {
	var spec skillManifestSpec
	if doc.Spec.Kind != 0 {
		if err := doc.Spec.Decode(&spec); err != nil {
			return "", fmt.Errorf("decode Skill %q spec: %w", doc.Metadata.Name, err)
		}
	}

	resp, err := c.ListSkills(ctx)
	if err != nil {
		return "", err
	}
	var existing *apiv1.SkillResponse
	for i := range resp.Skills {
		if resp.Skills[i].Name == doc.Metadata.Name {
			existing = &resp.Skills[i]
			break
		}
	}

	if existing == nil {
		if dryRun {
			return applyActionCreatedDryRun, nil
		}
		_, err := c.CreateSkill(ctx, &apiv1.CreateSkillRequest{
			Name:        doc.Metadata.Name,
			Description: spec.Description,
			Content:     spec.Content,
			Enabled:     spec.Enabled,
		})
		if err != nil {
			return "", err
		}
		return applyActionCreated, nil
	}

	if dryRun {
		return applyActionConfiguredDryRun, nil
	}
	desc := spec.Description
	content := spec.Content
	_, err = c.UpdateSkill(ctx, existing.Name, &apiv1.UpdateSkillRequest{
		Description: &desc,
		Content:     &content,
		Enabled:     spec.Enabled,
	})
	if err != nil {
		return "", err
	}
	return applyActionConfigured, nil
}

func applyScheduleDoc(ctx context.Context, c *client.Client, doc manifestEnvelope, dryRun bool) (string, error) {
	var spec scheduleManifestSpec
	if doc.Spec.Kind != 0 {
		if err := doc.Spec.Decode(&spec); err != nil {
			return "", fmt.Errorf("decode Schedule %q spec: %w", doc.Metadata.Name, err)
		}
	}
	if strings.TrimSpace(spec.CronExpr) == "" {
		return "", fmt.Errorf("schedule %q: spec.cronExpr is required", doc.Metadata.Name)
	}
	if strings.TrimSpace(spec.AgentID) == "" {
		return "", fmt.Errorf("schedule %q: spec.agentId is required", doc.Metadata.Name)
	}
	if strings.TrimSpace(spec.Prompt) == "" {
		return "", fmt.Errorf("schedule %q: spec.prompt is required", doc.Metadata.Name)
	}

	resp, err := c.ListSchedules(ctx)
	if err != nil {
		return "", err
	}
	var existing *apiv1.ScheduleResponse
	for i := range resp.Schedules {
		if resp.Schedules[i].Name == doc.Metadata.Name {
			existing = &resp.Schedules[i]
			break
		}
	}

	if existing == nil {
		if dryRun {
			return applyActionCreatedDryRun, nil
		}
		_, err := c.CreateSchedule(ctx, &apiv1.CreateScheduleRequest{
			Name:                    doc.Metadata.Name,
			CronExpr:                spec.CronExpr,
			Timezone:                spec.Timezone,
			AgentID:                 spec.AgentID,
			ThreadID:                spec.ThreadID,
			WorkspaceName:           spec.WorkspaceName,
			Prompt:                  spec.Prompt,
			ConcurrencyPolicy:       spec.ConcurrencyPolicy,
			StartingDeadlineSeconds: spec.StartingDeadlineSeconds,
			PreWakeSeconds:          spec.PreWakeSeconds,
			Suspended:               spec.Suspended,
		})
		if err != nil {
			return "", err
		}
		return applyActionCreated, nil
	}

	if dryRun {
		return applyActionConfiguredDryRun, nil
	}
	name := doc.Metadata.Name
	cronExpr := spec.CronExpr
	agentID := spec.AgentID
	workspaceName := spec.WorkspaceName
	prompt := spec.Prompt
	patch := &apiv1.UpdateScheduleRequest{
		Name:                    &name,
		CronExpr:                &cronExpr,
		AgentID:                 &agentID,
		ThreadID:                spec.ThreadID,
		WorkspaceName:           &workspaceName,
		Prompt:                  &prompt,
		StartingDeadlineSeconds: spec.StartingDeadlineSeconds,
		PreWakeSeconds:          spec.PreWakeSeconds,
		Suspended:               spec.Suspended,
	}
	if tz := strings.TrimSpace(spec.Timezone); tz != "" {
		patch.Timezone = &tz
	}
	if policy := strings.TrimSpace(spec.ConcurrencyPolicy); policy != "" {
		patch.ConcurrencyPolicy = &policy
	}
	_, err = c.UpdateSchedule(ctx, existing.ID, patch)
	if err != nil {
		return "", err
	}
	return applyActionConfigured, nil
}
