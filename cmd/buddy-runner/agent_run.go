package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/bootstrap"
	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/contract"
	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
)

const (
	statusSucceeded = "succeeded"
	statusFailed    = "failed"
	exitConfig      = 78
)

func runAgentRun(args []string) error {
	fs := flag.NewFlagSet("agent-run", flag.ContinueOnError)
	taskFile := fs.String("task-file", agents.DefaultTaskFile, "Path to task specification JSON")
	resultFile := fs.String("result-file", agents.DefaultResultFile, "Path to write result JSON")
	entrypoint := fs.String("entrypoint", agents.DefaultEntrypoint, "Path to agent harness entrypoint script")
	workDir := fs.String("workdir", "/workspace", "Working directory for agent and verification")
	pristineDir := fs.String("pristine-dir", agents.DefaultPristineTestsMountPath, "Pristine tests mount directory")

	if err := fs.Parse(args); err != nil {
		return err
	}

	taskData, err := os.ReadFile(*taskFile)
	if err != nil {
		return fmt.Errorf("read task file %q: %w", *taskFile, err)
	}

	var taskSpec agents.TaskSpec
	if err := json.Unmarshal(taskData, &taskSpec); err != nil {
		return fmt.Errorf("unmarshal task file %q: %w", *taskFile, err)
	}

	// Validate spec version: exit 78 on unsupported spec version
	if taskSpec.SpecVersion != agents.SpecVersion {
		resultSpec := agents.ResultSpec{
			SpecVersion: agents.SpecVersion,
			Status:      statusFailed,
			ExitCode:    exitConfig,
		}
		writeResultFile(*resultFile, resultSpec)
		return sessionExitError(exitConfig)
	}

	useDriver := agents.IsSupportedAgentHarness(taskSpec.HarnessID)
	var epBinary string
	var epArgs []string
	if !useDriver {
		var validEntrypoint bool
		epBinary, epArgs, validEntrypoint = resolveAgentEntrypoint(*entrypoint)
		if !validEntrypoint {
			resultSpec := agents.ResultSpec{
				SpecVersion: agents.SpecVersion,
				Status:      statusFailed,
				ExitCode:    exitConfig,
			}
			writeResultFile(*resultFile, resultSpec)
			return sessionExitError(exitConfig)
		}
	}

	responseFile := strings.TrimSpace(taskSpec.ResponseFile)
	if responseFile == "" {
		responseFile = agents.DefaultResponseFile
	}
	// Remove stale response and result artifacts from any prior attempt on reused pods.
	for _, artifactPath := range []string{responseFile, strings.TrimSpace(*resultFile)} {
		if artifactPath == "" {
			continue
		}
		if rmErr := os.Remove(artifactPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("remove stale artifact %q: %w", artifactPath, rmErr)
		}
	}

	_ = os.Unsetenv("BUDDY_JSONL")
	_ = os.Unsetenv("BUDDY_RESUME")
	_ = os.Unsetenv("BUDDY_PROMPT_FILE")

	// Configure environment variables: apply user env first (excluding BUDDY_ control overrides)
	setupAgentRunEnv(*taskFile, *resultFile, responseFile, *pristineDir, &taskSpec)
	if err := syncConfiguredSkills(); err != nil {
		return err
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)

	var (
		harnessExitCode int
		stdoutFallback  string
		sessionID       string
		resumeUsed      bool
	)
	if useDriver {
		harnessExitCode, stdoutFallback, sessionID, resumeUsed, err = executeDriverRun(
			&taskSpec, *workDir, responseFile, sigCh,
		)
	} else {
		harnessExitCode, stdoutFallback, err = executeHarnessSubprocess(epBinary, epArgs, *workDir, sigCh)
	}
	summary, proposedMemories := readHarnessResultFields(*resultFile)
	if respText := readResponseFile(responseFile); respText != "" {
		summary = respText
	} else if summary == "" && harnessExitCode == 0 && err == nil && stdoutFallback != "" {
		summary = stdoutFallback
	}
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "buddy-runner: %v\n", err)
		resultSpec := agents.ResultSpec{
			SpecVersion:      agents.SpecVersion,
			Status:           statusFailed,
			ExitCode:         harnessExitCode,
			Summary:          summary,
			ProposedMemories: proposedMemories,
			HarnessSessionID: sessionID,
			ResumeUsed:       resumeUsed,
		}
		writeResultFile(*resultFile, resultSpec)
		return sessionExitError(harnessExitCode)
	}

	resultSpec := agents.ResultSpec{
		SpecVersion:      agents.SpecVersion,
		ExitCode:         harnessExitCode,
		Summary:          summary,
		ProposedMemories: proposedMemories,
		HarnessSessionID: sessionID,
		ResumeUsed:       resumeUsed,
	}
	return finalizeAgentRun(*resultFile, resultSpec, &taskSpec, harnessExitCode, *workDir, *pristineDir, sigCh)
}

var driverSelector = selectDriverForHarness

func resolveRunSystemPrompt(taskSpec *agents.TaskSpec) string {
	sysPath := strings.TrimSpace(taskSpec.SystemPromptFile)
	if sysPath == "" {
		sysPath = agents.DefaultSystemPromptFile
	}
	if raw, err := os.ReadFile(sysPath); err == nil {
		if fromFile := strings.TrimSpace(string(raw)); fromFile != "" {
			return fromFile
		}
	}
	return strings.TrimSpace(taskSpec.SystemPrompt)
}

func executeDriverRun(
	taskSpec *agents.TaskSpec,
	workDir, responseFile string,
	sigCh <-chan os.Signal,
) (int, string, string, bool, error) {
	manifest, err := contract.LoadManifest(contract.DefaultManifestPath)
	if err != nil {
		return 1, "", "", false, fmt.Errorf("load harness manifest: %w", err)
	}
	drv, bin := selectDriverFromManifest(manifest, taskSpec.HarnessID)
	if manifest == nil || manifest.Protocol == contract.ProtocolNative {
		drv, bin = driverSelector(taskSpec.HarnessID)
	}
	if drv == nil {
		return 1, "", "", false, fmt.Errorf("no driver available for harness %q (missing %s)",
			taskSpec.HarnessID, contract.DefaultManifestPath)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sysPrompt := resolveRunSystemPrompt(taskSpec)
	env := os.Environ()
	if manifest != nil {
		env = manifest.ApplyEnv(env)
	}
	if cfgFn := bootstrap.ForHarness(taskSpec.HarnessID); cfgFn != nil {
		if err := cfgFn.Configure(ctx, bootstrap.EnvFromOS()); err != nil {
			return 1, "", "", false, fmt.Errorf("bootstrap harness %s: %w", taskSpec.HarnessID, err)
		}
		env = append(env, "BUDDY_HARNESS_BOOTSTRAPPED=1")
	}

	if spec := buildRuntimeSpec(taskSpec, workDir, env); spec != nil {
		if writeRuntimeSpecBestEffort(filepath.Dir(contract.DefaultRuntimeSpecPath), contract.DefaultRuntimeSpecPath, spec) {
			env = append(env, contract.EnvRuntimeSpec+"="+contract.DefaultRuntimeSpecPath)
		}
	}

	skillsRoots := []string{"/run/buddy/skills"}
	if dir := configuredSkillsDir(manifest); dir != "" {
		skillsRoots = append(skillsRoots, dir)
	}

	cfg := drivers.RunConfig{
		Binary:       bin,
		Args:         copyManifestArgs(manifest),
		WorkDir:      workDir,
		Env:          env,
		Model:        strings.TrimSpace(taskSpec.Model),
		SessionID:    strings.TrimSpace(taskSpec.HarnessSessionID),
		SystemPrompt: sysPrompt,
		SkillsRoots:  skillsRoots,
	}
	if err := drv.Start(ctx, cfg); err != nil {
		return 1, "", "", false, err
	}

	go func() {
		select {
		case <-sigCh:
			_ = drv.Cancel(ctx)
			cancel()
		case <-ctx.Done():
		}
	}()
	var outMu sync.Mutex
	go runControlLoop(ctx, os.Stdin, drv, os.Stdout, &outMu)

	promptPath := strings.TrimSpace(taskSpec.PromptFile)
	if promptPath == "" {
		promptPath = agents.DefaultPromptFile
	}
	if cfg.SessionID == "" && strings.TrimSpace(taskSpec.ThreadID) != "" {
		if hp := strings.TrimSpace(taskSpec.HistoryPromptFile); hp != "" {
			if info, statErr := os.Stat(hp); statErr == nil && info.Size() > 0 {
				promptPath = hp
			}
		}
	}
	data, err := os.ReadFile(promptPath)
	if err != nil {
		_ = drv.Close()
		return 1, "", drv.SessionID(), false, fmt.Errorf("read prompt file %q: %w", promptPath, err)
	}
	if err := drv.SendPrompt(ctx, string(data)); err != nil {
		_ = drv.Close()
		return 1, "", drv.SessionID(), false, err
	}

	lastText, completed, turnErr := writeDriverEvents(ctx, os.Stdout, &outMu, drv)
	closeErr := drv.Close()
	if completed && isExpectedPostCompleteCloseErr(closeErr) {
		closeErr = nil
	}
	sessionID := drv.SessionID()
	resumeUsed := cfg.SessionID != "" && sessionID == cfg.SessionID
	if turnErr != nil {
		return 1, lastText, sessionID, resumeUsed, turnErr
	}
	if lastText != "" && closeErr == nil && readResponseFile(responseFile) == "" {
		_ = os.WriteFile(responseFile, []byte(lastText), 0600)
	}
	if closeErr != nil {
		return 1, lastText, sessionID, resumeUsed, closeErr
	}
	return 0, lastText, sessionID, resumeUsed, nil
}

// buildRuntimeSpec assembles the per-run harness contract. Secrets are
// referenced by env var name only.
func buildRuntimeSpec(taskSpec *agents.TaskSpec, workDir string, env []string) *contract.RuntimeSpec {
	spec := &contract.RuntimeSpec{
		ExecutionID:      strings.TrimSpace(taskSpec.ExecutionID),
		WorkDir:          workDir,
		ApprovalMode:     strings.TrimSpace(os.Getenv("BUDDY_APPROVAL_MODE")),
		InstructionsPath: strings.TrimSpace(os.Getenv("BUDDY_SYSTEM_PROMPT_FILE")),
		SkillsDir:        strings.TrimSpace(taskSpec.SkillsDir),
		Session:          contract.SessionSpec{ResumeID: strings.TrimSpace(taskSpec.HarnessSessionID)},
		Model: contract.ModelSpec{
			Provider: strings.TrimSpace(taskSpec.Provider),
			ID:       strings.TrimSpace(taskSpec.Model),
		},
		MCPServers: []contract.MCPServer{},
	}
	envLookup := func(key string) string {
		val := ""
		for _, entry := range env {
			if k, v, ok := strings.Cut(entry, "="); ok && k == key {
				val = strings.TrimSpace(v) // last entry wins, as in exec
			}
		}
		return val
	}
	switch {
	case envLookup("OPENAI_BASE_URL") != "":
		spec.Model.BaseURL = envLookup("OPENAI_BASE_URL")
		spec.Model.APIKeyEnv = "OPENAI_API_KEY"
	case envLookup("ANTHROPIC_BASE_URL") != "":
		spec.Model.BaseURL = envLookup("ANTHROPIC_BASE_URL")
		spec.Model.APIKeyEnv = "ANTHROPIC_API_KEY"
	}
	for _, srv := range drivers.BoundMCPServersFromEnv(env) {
		spec.MCPServers = append(spec.MCPServers, contract.MCPServer{
			Name:       srv.Name,
			URL:        srv.URL,
			HeaderName: srv.HeaderName,
			HeaderEnv:  srv.HeaderEnv,
		})
	}
	return spec
}

// writeRuntimeSpecBestEffort writes the spec only when dir exists and is
// writable. It reports whether the file was written.
func writeRuntimeSpecBestEffort(dir, path string, spec *contract.RuntimeSpec) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	if err := contract.WriteRuntimeSpecAtomic(path, spec); err != nil {
		fmt.Fprintf(os.Stderr, "buddy-runner: runtime spec not written: %v\n", err)
		return false
	}
	return true
}

func isExpectedPostCompleteCloseErr(err error) bool {
	if err == nil || errors.Is(err, os.ErrProcessDone) || errors.Is(err, context.Canceled) {
		return true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			sig := ws.Signal()
			return sig == syscall.SIGKILL || sig == syscall.SIGTERM
		}
	}
	return strings.Contains(err.Error(), "signal: killed") || strings.Contains(err.Error(), "signal: terminated")
}

func resolveAgentEntrypoint(entrypoint string) (string, []string, bool) {
	fields := strings.Fields(entrypoint)
	if len(fields) == 0 {
		fields = []string{agents.DefaultEntrypoint}
	}
	binary := fields[0]
	if _, err := os.Stat(binary); err != nil {
		if _, err := exec.LookPath(binary); err != nil {
			return "", nil, false
		}
	}
	return binary, fields[1:], true
}

func finalizeAgentRun(
	resultFile string,
	resultSpec agents.ResultSpec,
	taskSpec *agents.TaskSpec,
	harnessExitCode int,
	workDir, pristineDir string,
	sigCh <-chan os.Signal,
) error {
	// Supervisor Verification Gate & Oracle Integrity Checks
	if len(taskSpec.TestOracle) > 0 {
		if tamperMsg, tampered := checkOracleTampering(workDir, pristineDir); tampered {
			resultSpec.Status = statusFailed
			resultSpec.ExitCode = exitTamperDetected
			resultSpec.Verification = &agents.VerificationData{
				Passed:   false,
				ExitCode: exitTamperDetected,
				Output:   tamperMsg,
			}
			writeResultFile(resultFile, resultSpec)
			return sessionExitError(exitTamperDetected)
		}
	}

	if harnessExitCode == 0 && taskSpec.Verify != nil && strings.TrimSpace(taskSpec.Verify.Command) != "" {
		vData := runVerificationGate(taskSpec.Verify, workDir, sigCh)
		resultSpec.Verification = vData
		if vData.Passed {
			resultSpec.Status = statusSucceeded
		} else {
			resultSpec.Status = statusFailed
			resultSpec.ExitCode = vData.ExitCode
		}
	} else if harnessExitCode == 0 {
		resultSpec.Status = statusSucceeded
	} else {
		resultSpec.Status = statusFailed
	}

	if len(taskSpec.TestOracle) > 0 {
		if tamperMsg, tampered := checkOracleTampering(workDir, pristineDir); tampered {
			resultSpec.Status = statusFailed
			resultSpec.ExitCode = exitTamperDetected
			resultSpec.Verification = &agents.VerificationData{
				Passed:   false,
				ExitCode: exitTamperDetected,
				Output:   tamperMsg,
			}
		}
	}

	writeResultFile(resultFile, resultSpec)

	if resultSpec.ExitCode != 0 {
		return sessionExitError(resultSpec.ExitCode)
	}
	return nil
}

func readHarnessResultFields(path string) (string, []agents.ProposedMemory) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 || len(data) > 1<<20 {
		return "", nil
	}
	var harnessRes agents.ResultSpec
	if err := json.Unmarshal(data, &harnessRes); err != nil {
		return "", nil
	}
	return harnessRes.Summary, harnessRes.ProposedMemories
}

const maxResponseBytes = 1 << 20 // 1 MiB safety bound for structured responses

type boundedResponseWriter struct {
	mu        sync.Mutex
	limit     int
	buf       bytes.Buffer
	truncated bool
}

func (w *boundedResponseWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf.Len() < w.limit {
		remaining := w.limit - w.buf.Len()
		if len(p) > remaining {
			_, _ = w.buf.Write(p[:remaining])
			w.truncated = true
		} else {
			_, _ = w.buf.Write(p)
		}
	} else {
		w.truncated = true
	}
	return len(p), nil
}

func (w *boundedResponseWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return formatBoundedResponse(w.buf.Bytes(), w.truncated)
}

func formatBoundedResponse(data []byte, truncated bool) string {
	if len(data) == 0 {
		return ""
	}
	if truncated || len(data) > maxResponseBytes {
		const marker = "\n[TRUNCATED]"
		cut := maxResponseBytes - len(marker)
		if cut > len(data) {
			cut = len(data)
		}
		for cut > 0 && !utf8.RuneStart(data[cut]) {
			cut--
		}
		return strings.TrimSpace(string(data[:cut])) + marker
	}
	return strings.TrimSpace(string(data))
}

func readResponseFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxResponseBytes+1))
	if err != nil || len(data) == 0 {
		return ""
	}
	return formatBoundedResponse(data, len(data) > maxResponseBytes)
}

func setupAgentRunEnv(taskFile, resultFile, responseFile, pristineDir string, taskSpec *agents.TaskSpec) {
	for k, v := range taskSpec.Env {
		kTrim := strings.TrimSpace(k)
		if kTrim == "" || strings.Contains(kTrim, "=") {
			continue
		}
		upper := strings.ToUpper(kTrim)
		if upper == "PATH" || upper == "HOME" || upper == "USER" || upper == "SHELL" {
			continue
		}
		if strings.HasPrefix(upper, "BUDDY_") || strings.HasPrefix(upper, "OPENAI_") ||
			strings.HasPrefix(upper, "ANTHROPIC_") ||
			strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") {
			continue
		}
		_ = os.Setenv(kTrim, v)
	}
	for k, v := range taskSpec.ProviderEnv {
		kTrim := strings.TrimSpace(k)
		if kTrim == "" || strings.Contains(kTrim, "=") {
			continue
		}
		upper := strings.ToUpper(kTrim)
		if upper == "PATH" || upper == "HOME" || upper == "USER" || upper == "SHELL" ||
			strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") {
			continue
		}
		_ = os.Setenv(kTrim, v)
	}

	_ = os.Setenv("BUDDY_TASK_FILE", taskFile)
	_ = os.Setenv("BUDDY_RESULT_FILE", resultFile)
	_ = os.Setenv("BUDDY_RESPONSE_FILE", responseFile)
	if len(taskSpec.TestOracle) > 0 {
		_ = os.Setenv(agents.AgentEnvPristineTestsDir, filepath.Join(pristineDir, "files"))
		_ = os.Setenv("PYTHONDONTWRITEBYTECODE", "1")
		_ = os.Setenv("PYTHONPYCACHEPREFIX", "/tmp/buddy-pycache")
	}
	promptPath := filepath.Join(filepath.Dir(taskFile), "prompt.txt")
	if _, err := os.Stat(promptPath); err == nil {
		_ = os.Setenv("BUDDY_PROMPT_FILE", promptPath)
	}
	sysPromptPath := filepath.Join(filepath.Dir(taskFile), "system-prompt.txt")
	if _, err := os.Stat(sysPromptPath); err == nil {
		_ = os.Setenv("BUDDY_SYSTEM_PROMPT_FILE", sysPromptPath)
	}
	if model := strings.TrimSpace(taskSpec.Model); model != "" {
		_ = os.Setenv("BUDDY_MODEL", model)
		if os.Getenv("OPENAI_BASE_URL") != "" {
			_ = os.Setenv("OPENAI_MODEL", model)
		}
		if os.Getenv("ANTHROPIC_BASE_URL") != "" {
			_ = os.Setenv("ANTHROPIC_MODEL", model)
		}
	}
	if taskSpec.MaxSteps > 0 {
		_ = os.Setenv("BUDDY_MAX_STEPS", fmt.Sprintf("%d", taskSpec.MaxSteps))
	}
}

var harnessStdoutWaitDelay = 2 * time.Second

func executeHarnessSubprocess(
	epBinary string,
	epArgs []string,
	workDir string,
	sigCh <-chan os.Signal,
) (int, string, error) {
	var stdoutCapture boundedResponseWriter
	stdoutCapture.limit = maxResponseBytes

	harnessCmd := exec.Command(epBinary, epArgs...)
	harnessCmd.Dir = workDir
	harnessCmd.Stdin = os.Stdin
	harnessCmd.Stdout = io.MultiWriter(os.Stdout, &stdoutCapture)
	harnessCmd.Stderr = os.Stderr
	harnessCmd.WaitDelay = harnessStdoutWaitDelay
	harnessCmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := harnessCmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return exitConfig, "", err
		}
		return 1, "", err
	}

	harnessDone := make(chan error, 1)
	go func() {
		harnessDone <- harnessCmd.Wait()
	}()

	select {
	case sig := <-sigCh:
		if harnessCmd.Process != nil && harnessCmd.Process.Pid > 0 {
			_ = syscall.Kill(-harnessCmd.Process.Pid, syscall.SIGTERM)
			select {
			case <-time.After(2 * time.Second):
				_ = syscall.Kill(-harnessCmd.Process.Pid, syscall.SIGKILL)
			case <-harnessDone:
			}
		}
		termCode := 143
		if sig == syscall.SIGINT {
			termCode = 130
		}
		return termCode, "", fmt.Errorf("interrupted by signal %v", sig)
	case harnessErr := <-harnessDone:
		if harnessCmd.Process != nil && harnessCmd.Process.Pid > 0 {
			_ = syscall.Kill(-harnessCmd.Process.Pid, syscall.SIGKILL)
		}
		if harnessErr != nil {
			if errors.Is(harnessErr, exec.ErrWaitDelay) && harnessCmd.ProcessState != nil {
				if code := harnessCmd.ProcessState.ExitCode(); code == 0 {
					return 0, stdoutCapture.String(), nil
				} else if code > 0 {
					return code, "", nil
				}
			}
			var exitErr *exec.ExitError
			if errors.As(harnessErr, &exitErr) {
				return exitErr.ExitCode(), "", nil
			} else if errors.Is(harnessErr, exec.ErrNotFound) {
				return exitConfig, "", nil
			}
			return 1, "", nil
		}
		return 0, stdoutCapture.String(), nil
	}
}

func runVerificationGate(
	verifySpec *agents.VerifySpec,
	workDir string,
	sigCh <-chan os.Signal,
) *agents.VerificationData {
	verifyTimeout := verifySpec.Timeout
	if verifyTimeout <= 0 {
		verifyTimeout = 300
	}

	verifyCtx, verifyCancel := context.WithTimeout(context.Background(), time.Duration(verifyTimeout)*time.Second)
	defer verifyCancel()

	verifyCmd := exec.CommandContext(verifyCtx, "/bin/sh", "-c", verifySpec.Command)
	verifyCmd.Dir = workDir
	verifyCmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	verifyCmd.Cancel = func() error {
		if verifyCmd.Process != nil && verifyCmd.Process.Pid > 0 {
			return syscall.Kill(-verifyCmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	verifyCmd.WaitDelay = 2 * time.Second

	verifyBuf := NewRingBuffer(64 * 1024)
	verifyCmd.Stdout = io.MultiWriter(os.Stdout, verifyBuf)
	verifyCmd.Stderr = io.MultiWriter(os.Stderr, verifyBuf)

	if err := verifyCmd.Start(); err != nil {
		return &agents.VerificationData{
			Passed:   false,
			ExitCode: 1,
			Output:   fmt.Sprintf("start verification: %v", err),
		}
	}

	verifyDone := make(chan error, 1)
	go func() {
		verifyDone <- verifyCmd.Wait()
	}()

	var verifyErr error
	var sigInterrupted bool
	var sigCode int

	select {
	case sig := <-sigCh:
		sigInterrupted = true
		sigCode = 143
		if sig == syscall.SIGINT {
			sigCode = 130
		}
		if verifyCmd.Process != nil && verifyCmd.Process.Pid > 0 {
			_ = syscall.Kill(-verifyCmd.Process.Pid, syscall.SIGKILL)
		}
		verifyErr = <-verifyDone
	case verifyErr = <-verifyDone:
	}

	verifyExitCode := 0
	if sigInterrupted {
		verifyExitCode = sigCode
	} else if verifyErr != nil {
		var exitErr *exec.ExitError
		if errors.Is(verifyCtx.Err(), context.DeadlineExceeded) {
			verifyExitCode = 124
			_, _ = fmt.Fprintln(os.Stderr, "\n[VERIFICATION TIMED OUT]")
		} else if errors.As(verifyErr, &exitErr) {
			ws, ok := exitErr.Sys().(syscall.WaitStatus)
			if ok && ws.Signaled() && verifyCtx.Err() != nil {
				verifyExitCode = 124
				_, _ = fmt.Fprintln(os.Stderr, "\n[VERIFICATION TIMED OUT]")
			} else {
				verifyExitCode = exitErr.ExitCode()
			}
		} else {
			verifyExitCode = 1
		}
	}

	rawBytes := verifyBuf.Bytes()
	rawOutput := string(rawBytes)
	if verifyBuf.IsWrapped() {
		for len(rawBytes) > 0 && !utf8.RuneStart(rawBytes[0]) {
			rawBytes = rawBytes[1:]
		}
		rawOutput = "[TRUNCATED]\n" + string(rawBytes)
	}

	return &agents.VerificationData{
		Passed:   verifyExitCode == 0,
		ExitCode: verifyExitCode,
		Output:   rawOutput,
	}
}

func writeResultFile(path string, resultSpec agents.ResultSpec) {
	resultData, err := json.MarshalIndent(resultSpec, "", "  ")
	if err == nil {
		_ = os.MkdirAll(filepath.Dir(path), 0700)
		tmpPath := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
		if writeErr := os.WriteFile(tmpPath, resultData, 0600); writeErr == nil {
			_ = os.Rename(tmpPath, path)
		}
	}
}

func configuredSkillsDir(manifest *contract.Manifest) string {
	if manifest != nil {
		if dir := strings.TrimSpace(manifest.Capabilities.SkillsDir); dir != "" {
			return dir
		}
	}
	return strings.TrimSpace(os.Getenv("BUDDY_SKILLS_TARGET_DIR"))
}

func syncConfiguredSkills() error {
	var manifest *contract.Manifest
	if m, err := contract.LoadManifest(contract.DefaultManifestPath); err == nil {
		manifest = m
	}
	if target := configuredSkillsDir(manifest); target != "" {
		if !hasStagedSkillDirs("/run/buddy/skills") {
			return nil
		}
		if err := syncSkills("/run/buddy/skills", target); err != nil {
			return fmt.Errorf("sync skills: %w", err)
		}
	}
	return nil
}

func copyManifestArgs(m *contract.Manifest) []string {
	if m == nil || len(m.Args) == 0 {
		return nil
	}
	return append([]string(nil), m.Args...)
}
