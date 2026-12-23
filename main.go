// MoneyTrack is a self-hosted family expense tracker in a single binary.
package main

import (
	_ "embed"
	"os"
	"strings"
	_ "time/tzdata"

	"github.com/eggtron/moneytrack/internal/app"
)

//go:embed VERSION
var version string

func main() {
	os.Exit(app.Main(strings.TrimSpace(version), os.Args[1:]))
}
