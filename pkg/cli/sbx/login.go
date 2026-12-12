package sbx

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hoangndst/buddy-sandboxes/pkg/client"
)

//nolint:gocyclo // Login validates one credential source and persists it through the command lifecycle.
func newLoginCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagLoginToken   string
		flagTokenFile    string
		flagLoginLocal   bool
		flagLoginContext string
		flagDeviceName   string
	)

	cmd := &cobra.Command{
		Use:   "login [flags] [endpoint]",
		Short: "Authenticate with a Buddy Sandboxes gateway and configure local context",
		Long: `Login authenticates with a browser-approved CLI credential or an administrator-issued token,
verifies identity via GET /api/v1/auth/whoami, and saves the connection
context to ~/.buddy/config.yaml.`,
		Example: `  # Log in with browser approval
  buddy-sbx login https://gateway.buddy.example.com

  # Log in using an administrator-issued token
  buddy-sbx login --token <admin-token> https://gateway.buddy.example.com

  # Log in using a token read from a local file
  buddy-sbx login --token-file /secrets/admin.token https://gateway.buddy.example.com`,
		RunE: func(cmd *cobra.Command, args []string) error {
			var deviceExpiry time.Time
			endpoint := ""
			if len(args) > 0 {
				endpoint = args[0]
			} else if opt.Endpoint != "" {
				endpoint = opt.Endpoint
			} else if opt.Config != nil && opt.Config.ActiveContext() != nil && opt.Config.ActiveContext().Endpoint != "" {
				endpoint = opt.Config.ActiveContext().Endpoint
			} else {
				endpoint = defaultEndpoint
			}

			token := flagLoginToken
			if flagLoginLocal {
				endpoint = defaultEndpoint
			}
			if flagLoginLocal && flagTokenFile == "" && token == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return fmt.Errorf("cannot locate token file: %w", err)
				}
				flagTokenFile = filepath.Join(home, ".buddy", "api-token")
			}
			if flagTokenFile != "" {
				if token != "" {
					return fmt.Errorf("--token-file cannot be combined with --token")
				}
				info, err := os.Stat(flagTokenFile)
				if err != nil {
					return fmt.Errorf("cannot read token file: %w", err)
				}
				if runtime.GOOS != osWindows && info.Mode().Perm()&0o077 != 0 {
					return fmt.Errorf("token file permissions must not allow group or other access")
				}
				data, err := os.ReadFile(flagTokenFile)
				if err != nil {
					return fmt.Errorf("cannot read token file: %w", err)
				}
				token = strings.TrimSpace(string(data))
			}

			if token == "" {
				deviceName := strings.TrimSpace(flagDeviceName)
				if deviceName == "" {
					deviceName, _ = os.Hostname()
				}
				if deviceName == "" {
					deviceName = "Buddy CLI"
				}
				deviceToken, expiresAt, err := runDeviceLogin(cmd.Context(), endpoint, deviceName, cmd.OutOrStdout())
				if err != nil {
					return err
				}
				token = deviceToken
				deviceExpiry = expiresAt
			}

			if token == "" {
				return fmt.Errorf("token cannot be empty")
			}

			c, err := client.NewClient(client.Config{
				Endpoint: endpoint,
				Token:    token,
			})
			if err != nil {
				return fmt.Errorf("failed to initialize client: %w", err)
			}

			whoami, err := c.WhoAmI(cmd.Context())
			if err != nil {
				return fmt.Errorf("authentication verification failed: %w", err)
			}

			ctxName := flagLoginContext
			if ctxName == "" {
				ctxName = defaultContextName
			}

			if opt.Config == nil {
				opt.Config = &CLIConfig{}
			}

			found := false
			for i := range opt.Config.Contexts {
				if opt.Config.Contexts[i].Name == ctxName {
					opt.Config.Contexts[i].Endpoint = endpoint
					opt.Config.Contexts[i].Token = token
					found = true
					break
				}
			}
			if !found {
				opt.Config.Contexts = append(opt.Config.Contexts, ContextConfig{
					Name:     ctxName,
					Endpoint: endpoint,
					Token:    token,
				})
			}
			opt.Config.CurrentContext = ctxName

			if err := saveConfig(opt.ConfigFile, opt.Config); err != nil {
				return fmt.Errorf("failed to save configuration: %w", err)
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Successfully logged in as %s to %s\n", whoami.User, endpoint)
			if !deviceExpiry.IsZero() {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "CLI credential expires: %s\n", deviceExpiry.Local().Format(time.RFC1123))
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&flagLoginToken, "token", "", "Authentication bearer token")
	cmd.Flags().StringVar(&flagTokenFile, "token-file", "", "Read the authentication bearer token from a private file")
	cmd.Flags().BoolVar(&flagLoginLocal, "local", false,
		"Use the loopback gateway and ~/.buddy/api-token")
	cmd.Flags().StringVar(&flagLoginContext, "context", "", "Context name to assign")
	cmd.Flags().StringVar(&flagDeviceName, "device-name", "", "Name shown when approving this CLI login")

	return cmd
}
