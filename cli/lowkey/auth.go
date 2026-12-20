package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func confirm(prompt string) bool {
	fmt.Fprintf(os.Stderr, "%s [y/N]: ", prompt)
	reader := bufio.NewReader(os.Stdin)
	line, _ := reader.ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

func promptLine(label string) string {
	fmt.Fprintf(os.Stderr, "%s: ", label)
	reader := bufio.NewReader(os.Stdin)
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(line)
}

func promptPassword(label string) (string, error) {
	fmt.Fprintf(os.Stderr, "%s: ", label)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func cmdLogin() *cobra.Command {
	var email, password string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Authenticate the CLI and store a scoped API token",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadConfig()
			if cfg.URL == "" {
				return errors.New("pass --url https://panel.example.com (or set LOWKEY_API_URL)")
			}
			client := newAPIClient(cliConfig{URL: cfg.URL})
			// Token login: verify and store.
			if flagToken != "" {
				client.token = flagToken
				var me struct {
					Admin struct {
						Email string `json:"email"`
						Role  string `json:"role"`
					} `json:"admin"`
				}
				if err := client.do("GET", "/api/v1/auth/me", nil, &me); err != nil {
					return fmt.Errorf("token verification failed: %w", err)
				}
				if err := saveConfig(cliConfig{URL: cfg.URL, Token: flagToken}); err != nil {
					return err
				}
				fmt.Printf("Authenticated as %s (%s). Token saved to %s\n", me.Admin.Email, me.Admin.Role, configPath())
				return nil
			}
			if email == "" {
				email = promptLine("Email")
			}
			if password == "" {
				pw, err := promptPassword("Password")
				if err != nil {
					return err
				}
				password = pw
			}
			body := map[string]string{"email": email, "password": password}
			var loginResp struct {
				Requires2FA    bool   `json:"requires_2fa"`
				ChallengeToken string `json:"challenge_token"`
				Admin          struct {
					Email string `json:"email"`
					Role  string `json:"role"`
				} `json:"admin"`
			}
			if err := client.do("POST", "/api/v1/auth/login", body, &loginResp); err != nil {
				return err
			}
			if loginResp.Requires2FA {
				code := promptLine("Two-factor authentication code")
				var r2 struct {
					Admin struct {
						Email string `json:"email"`
						Role  string `json:"role"`
					} `json:"admin"`
				}
				if err := client.do("POST", "/api/v1/auth/login/2fa", map[string]string{"challenge_token": loginResp.ChallengeToken, "code": code}, &r2); err != nil {
					return err
				}
				loginResp.Admin = r2.Admin
			}
			hostname, _ := os.Hostname()
			var tok struct {
				Token string `json:"token"`
			}
			if err := client.do("POST", "/api/v1/auth/api-tokens", map[string]any{
				"name": "CLI (" + hostname + ")", "scopes": []string{"admin"},
			}, &tok); err != nil {
				return fmt.Errorf("create API token: %w", err)
			}
			// End the interactive session; subsequent commands use the token only.
			_ = client.do("POST", "/api/v1/auth/logout", nil, nil)
			if err := saveConfig(cliConfig{URL: cfg.URL, Token: tok.Token}); err != nil {
				return err
			}
			fmt.Printf("Logged in as %s (%s).\nAPI token stored in %s (mode 0600).\n", firstNonEmptyStr(loginResp.Admin.Email, email), loginResp.Admin.Role, configPath())
			return nil
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "administrator email")
	cmd.Flags().StringVar(&password, "password", "", "administrator password (prefer the interactive prompt)")
	return cmd
}

func cmdLogout() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Remove the stored API token",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadConfig()
			if err := saveConfig(cliConfig{URL: cfg.URL}); err != nil {
				return err
			}
			fmt.Println("Stored API token removed.")
			return nil
		},
	}
}

func cmdWhoami() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the authenticated administrator and control plane",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadConfig()
			client := newAPIClient(cfg)
			if err := client.requireAuth(); err != nil {
				return err
			}
			var me struct {
				Admin struct {
					Name  string `json:"name"`
					Email string `json:"email"`
					Role  string `json:"role"`
				} `json:"admin"`
				Permissions []string `json:"permissions"`
			}
			if err := client.do("GET", "/api/v1/auth/me", nil, &me); err != nil {
				return err
			}
			fmt.Printf("Control plane: %s\nAdministrator: %s <%s> (%s)\nPermissions:   %s\n", cfg.URL, me.Admin.Name, me.Admin.Email, me.Admin.Role, strings.Join(me.Permissions, ", "))
			return nil
		},
	}
}

// printJSON pretty-prints a JSON value.
func printJSON(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}
