package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/Nick-800/burrow/internal/client"
	"github.com/Nick-800/burrow/internal/config"
)

func newLoginCmd() *cobra.Command {
	var server, token, connectTo string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Check a server and token, then save them for `burrow http`",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if server == "" || token == "" {
				return errors.New("--server and --token are required")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 15*time.Second)
			defer cancel()
			if err := client.Probe(ctx, client.Options{Server: server, ConnectTo: connectTo, Token: token}); err != nil {
				return fmt.Errorf("couldn't log in to %s: %w", server, err)
			}
			path, err := config.DefaultClientPath()
			if err != nil {
				return err
			}
			if err := config.SaveClient(path, config.Client{Server: server, Token: token}); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Logged in to %s. Saved to %s\n", server, path)
			return err
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "server base URL, e.g. https://burrow.example.com")
	cmd.Flags().StringVar(&token, "token", "", "client token from `burrow token new`")
	cmd.Flags().StringVar(&connectTo, "connect-to", "", "dial this host:port instead of the server URL's host")
	return cmd
}
