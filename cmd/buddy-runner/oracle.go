package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
)

const exitTamperDetected = 86

func runSnapshotOracle(args []string) error {
	fs := flag.NewFlagSet("snapshot-oracle", flag.ContinueOnError)
	workDir := fs.String("workdir", "/workspace", "Workspace directory to snapshot")
	outDir := fs.String("out", "/pristine-tests", "Output directory for pristine test files and manifest")
	patternsJSON := fs.String("patterns-json", "",
		"JSON array of testOracle patterns (defaults to BUDDY_TEST_ORACLE_JSON)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	raw := strings.TrimSpace(*patternsJSON)
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv(agents.AgentEnvTestOracleJSON))
	}
	if raw == "" {
		return fmt.Errorf("testOracle patterns JSON is required")
	}

	var patterns []string
	if err := json.Unmarshal([]byte(raw), &patterns); err != nil {
		return fmt.Errorf("parse testOracle patterns JSON: %w", err)
	}
	if len(patterns) == 0 {
		return nil
	}

	_, err := agents.SnapshotOracle(*workDir, *outDir, patterns)
	return err
}

func runVerifyOracle(args []string) error {
	fs := flag.NewFlagSet("verify-oracle", flag.ContinueOnError)
	workDir := fs.String("workdir", "/workspace", "Workspace directory to verify")
	pristineDir := fs.String("pristine", agents.DefaultPristineTestsMountPath, "Pristine tests mount directory")
	if err := fs.Parse(args); err != nil {
		return err
	}

	report, err := agents.VerifyOracle(*workDir, *pristineDir)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(report)
	fmt.Println(string(raw))
	if !report.Clean {
		return sessionExitError(exitTamperDetected)
	}
	return nil
}

func checkOracleTampering(workDir, pristineDir string) (string, bool) {
	report, err := agents.VerifyOracle(workDir, pristineDir)
	if err != nil {
		return fmt.Sprintf("oracle integrity check failed: %v", err), true
	}
	if !report.Clean {
		return fmt.Sprintf("test oracle tampering detected: %s", strings.Join(report.AllViolations(), ", ")), true
	}
	return "", false
}
