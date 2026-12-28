package ordoscli

import (
	"code.kilantis.com/ordos/internal/cliargs"
	"flag"
)

func parseFlags(set *flag.FlagSet, args []string) ([]string, error) {
	return cliargs.Parse(set, args)
}
