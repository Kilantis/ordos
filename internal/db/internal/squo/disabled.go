//go:build !squo

// Package squo opens the database pools on squo in builds with the build tag
// squo. This build has no squo, so Open fails.
package squo

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Bucket is the S3 bucket the database publishes to, under Prefix.
type Bucket struct {
	Endpoint, Bucket, Region string
	AccessKey, SecretKey     string
	Prefix                   string
}

// Open fails: this build has no squo.
func Open(ctx context.Context, dir string, bucket Bucket, readers int, wait time.Duration) (writing, reading *sql.DB, err error) {
	return nil, nil, errors.New("this build of ordos has no squo support; build it with the build tag squo")
}
