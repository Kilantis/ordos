// Package cliargs parses interspersed command-line flags.
package cliargs

import (
	"errors"
	"flag"
	"strings"
)

// Parse keeps positional arguments in order while allowing interspersed
// flags. A standalone -- ends parsing; a flag may still consume -- as its value.
func Parse(set *flag.FlagSet, args []string) ([]string, error) {
	var options, positional []string
	for i := 0; i < len(args); i++ {
		argument := args[i]
		if argument == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if argument == "-" || !strings.HasPrefix(argument, "-") {
			positional = append(positional, argument)
			continue
		}
		options = append(options, argument)
		name, _, inline := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(argument, "-"), "-"), "=")
		if inline {
			continue
		}
		option := set.Lookup(name)
		if option == nil {
			continue
		} // Parse reports unknown flags and help.
		boolean, ok := option.Value.(interface{ IsBoolFlag() bool })
		if ok && boolean.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			options = append(options, args[i])
		}
	}
	if err := set.Parse(options); err != nil {
		return nil, err
	}
	return positional, nil
}

// NonEmptyString registers an optional flag whose absence has a separate
// meaning. An empty shell variable must not silently select that default.
func NonEmptyString(set *flag.FlagSet, target *string, name, usage string) {
	set.Func(name, usage, func(value string) error {
		if value == "" {
			return errors.New("value must not be empty")
		}
		*target = value
		return nil
	})
}
