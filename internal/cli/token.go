package cli

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"github.com/spf13/cobra"
)

func newTokenCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "token", Short: "Manage client tokens"}
	cmd.AddCommand(&cobra.Command{
		Use:   "new",
		Short: "Generate a random client token",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var b [32]byte
			if _, err := rand.Read(b[:]); err != nil {
				return err
			}
			tok := base64.RawURLEncoding.EncodeToString(b[:])
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n\nAdd it to the server config:\n  tokens = [\"%s\"]\nThen on your laptop:\n  burrow login --server https://<your-domain> --token %s\n", tok, tok, tok)
			return err
		},
	})
	return cmd
}
