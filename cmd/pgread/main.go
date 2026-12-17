// Command pgread is a read-only PostgreSQL triage helper.
package main

import (
	"os"

	"pgread/internal/app"
)

func main() {
	os.Exit(app.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
