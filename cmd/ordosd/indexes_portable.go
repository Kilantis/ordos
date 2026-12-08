//go:build !native

package main

import "context"

func (s *server) startIndexes(context.Context) error { return nil }
