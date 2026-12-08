//go:build generate

// Command generate writes the API schema for the frontend type generator.
package main

import (
	"fmt"
	"os"

	"code.kilantis.com/ordos/internal/api"
)

func main() {
	document, err := api.FrontendSchema()
	if err == nil {
		_, err = os.Stdout.Write(document)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
