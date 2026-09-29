// Command burrow exposes local servers through a self-hosted tunnel.
package main

import (
	"os"

	"github.com/Nick-800/burrow/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
