//go:build squo

// Package squo opens the database pools on squo, a SQLite-compatible engine that
// keeps its database in a local directory and publishes its commits to an S3
// bucket. It is built with the build tag squo and links squo's static C library.
//
// Both pools are connectors of one squo database: a writer pool and a read-only
// pool, as for SQLite. A commit returns once synced to the local write-ahead log;
// publication to the bucket follows in the background.
package squo

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/squo"
)

// Bucket is the S3 bucket the database publishes to, under Prefix.
type Bucket struct {
	Endpoint, Bucket, Region string
	AccessKey, SecretKey     string
	Prefix                   string
}

// The database settings squo requires. Commits wait for the local sync only;
// publication batches them for up to maxBufferDelay. Writes are refused when
// the bucket has been unreachable for maxRemoteLag or the unpublished commits
// reach maxPendingBytes.
const (
	maxBufferDelay       = 500 * time.Millisecond
	publicationAllowance = 30 * time.Second
	maxRemoteLag         = time.Hour
	maxBatchBytes        = 16 << 20
	maxPendingBytes      = 256 << 20
	// maxRecordBytes bounds one stored row; the database keeps the value it was
	// created with.
	maxRecordBytes       = 16 << 20
	maxValidationHistory = 10_000
	memtableBytes        = 128 << 20
	blockCacheBytes      = 128 << 20
	diskBytes            = 16 << 30
	maxRuns              = 8
	tailMaxBytes         = 256 << 20
	tailMaxRecords       = 10_000
	tailMaxAge           = time.Hour
	readerGrace          = 15 * time.Minute
	requestTimeout       = 30 * time.Second
	// defaultRegion signs requests for S3 services that ignore the region.
	defaultRegion = "us-east-1"
)

// Open opens the database in dir, creating it when dir holds none, with a
// writer pool and a read-only pool of readers connections. wait is the busy
// timeout of both.
func Open(ctx context.Context, dir string, bucket Bucket, readers int, wait time.Duration) (writing, reading *sql.DB, err error) {
	region := bucket.Region
	if region == "" {
		region = defaultRegion
	}
	store := squo.Store{
		Kind:           squo.StoreS3,
		Endpoint:       bucket.Endpoint,
		Bucket:         bucket.Bucket,
		Region:         region,
		AccessKey:      bucket.AccessKey,
		SecretKey:      bucket.SecretKey,
		PathStyle:      pathStyle(bucket.Endpoint),
		Prefix:         bucket.Prefix,
		RequestTimeout: requestTimeout,
	}
	return open(ctx, dir, store, readers, wait)
}

// pathStyle addresses buckets by path (MinIO, RustFS and most self-hosted
// services) unless the endpoint is Amazon's, which addresses them by host name.
func pathStyle(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return true
	}
	return !strings.HasSuffix(parsed.Hostname(), ".amazonaws.com")
}

// open opens both pools on store. The writer opens the database first, so a
// failure to reach the bucket or to open the directory is reported once.
func open(ctx context.Context, dir string, store squo.Store, readers int, wait time.Duration) (writing, reading *sql.DB, err error) {
	busyTimeout := "busy_timeout = " + strconv.FormatInt(wait.Milliseconds(), 10)
	writing, err = pool(dir, store, squo.Connection{
		Pragmas: []string{busyTimeout, "foreign_keys = ON"},
		// The write transaction starts at BEGIN, so the busy timeout covers
		// contention instead of a later failure to upgrade a read.
		TxLock: squo.Immediate,
	})
	if err != nil {
		return nil, nil, err
	}
	writing.SetMaxOpenConns(1)
	if err := writing.PingContext(ctx); err != nil {
		return nil, nil, errors.Join(err, writing.Close())
	}

	reading, err = pool(dir, store, squo.Connection{
		Pragmas: []string{busyTimeout, "foreign_keys = ON", "query_only = true"},
	})
	if err != nil {
		return nil, nil, errors.Join(err, writing.Close())
	}
	reading.SetMaxOpenConns(readers)
	reading.SetMaxIdleConns(readers)
	if err := reading.PingContext(ctx); err != nil {
		return nil, nil, errors.Join(err, reading.Close(), writing.Close())
	}
	return writing, reading, nil
}

// pool returns a pool of connections with the given settings. Pools with the
// same database settings share the database, which closes with the last pool.
func pool(dir string, store squo.Store, connection squo.Connection) (*sql.DB, error) {
	connector, err := squo.NewConnector(squo.Config{
		Dir:                  dir,
		Mode:                 squo.OpenOrCreate,
		Store:                store,
		DefaultConfirmation:  squo.ConfirmLocal,
		MaxBufferDelay:       maxBufferDelay,
		PublicationAllowance: publicationAllowance,
		MaxBatchBytes:        maxBatchBytes,
		MaxRemoteLag:         maxRemoteLag,
		MaxPendingBytes:      maxPendingBytes,
		MaxRecordBytes:       maxRecordBytes,
		MaxValidationHistory: maxValidationHistory,
		MemtableBytes:        memtableBytes,
		BlockCacheBytes:      blockCacheBytes,
		DiskBytes:            diskBytes,
		MaxRuns:              maxRuns,
		TailMaxBytes:         tailMaxBytes,
		TailMaxRecords:       tailMaxRecords,
		TailMaxAge:           tailMaxAge,
		ReaderGrace:          readerGrace,
		Synchronous:          squo.SyncFull,
		Connection:           connection,
	})
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(connector), nil
}
