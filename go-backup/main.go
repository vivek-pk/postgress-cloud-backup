package main

// PostgreSQL → Cloudflare R2 backup.
//
// Pipeline (zero disk I/O):
//   pg_dump stdout (-Fc -Z1) → io.Pipe → S3 multipart upload
//
// Custom format (-Fc) handles compression internally at level 1 (-Z1).
// All config comes from environment variables.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// ---------------------------------------------------------------------------
// Config
// ---------------------------------------------------------------------------

type appConfig struct {
	// Postgres
	pgHost     string
	pgPort     string
	pgDB       string
	pgUser     string
	pgPassword string

	// Cloudflare R2
	r2AccountID string
	r2AccessKey string
	r2SecretKey string
	r2Bucket    string
	r2Folder    string

	retentionDays int
}

func loadConfig() (*appConfig, error) {
	var missing []string

	req := func(key string) string {
		v := strings.TrimSpace(os.Getenv(key))
		if v == "" {
			missing = append(missing, key)
		}
		return v
	}
	opt := func(key, def string) string {
		v := strings.TrimSpace(os.Getenv(key))
		if v == "" {
			return def
		}
		return v
	}

	cfg := &appConfig{
		pgHost:     req("POSTGRES_HOST"),
		pgPort:     opt("POSTGRES_PORT", "5432"),
		pgDB:       req("POSTGRES_DB"),
		pgUser:     req("POSTGRES_USER"),
		pgPassword: req("POSTGRES_PASSWORD"),

		r2AccountID: req("R2_ACCOUNT_ID"),
		r2AccessKey: req("R2_ACCESS_KEY_ID"),
		r2SecretKey: req("R2_SECRET_ACCESS_KEY"),
		r2Bucket:    req("R2_BUCKET_NAME"),
		r2Folder:    opt("R2_FOLDER", "db-backups"),
	}

	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}

	days, err := strconv.Atoi(opt("BACKUP_RETENTION_DAYS", "7"))
	if err != nil {
		return nil, fmt.Errorf("BACKUP_RETENTION_DAYS must be a number: %w", err)
	}
	cfg.retentionDays = days

	return cfg, nil
}

// ---------------------------------------------------------------------------
// S3 / R2 client
// ---------------------------------------------------------------------------

func newR2Client(ctx context.Context, cfg *appConfig) (*s3.Client, error) {
	endpoint := fmt.Sprintf("https://%s.r2.cloudflarestorage.com", cfg.r2AccountID)

	sdkCfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(cfg.r2AccessKey, cfg.r2SecretKey, ""),
		),
		awsconfig.WithRegion("auto"),
	)
	if err != nil {
		return nil, fmt.Errorf("aws config: %w", err)
	}

	client := s3.NewFromConfig(sdkCfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true // required when BaseEndpoint is set
	})

	return client, nil
}

// ---------------------------------------------------------------------------
// Streaming backup + upload
// ---------------------------------------------------------------------------

// streamBackup pipes pg_dump directly into an R2 multipart upload without touching disk.
// pg_dump -Fc -Z1 handles compression internally — no extra gzip step needed.
// Peak memory: ~5 MB (one S3 part buffer), regardless of DB size.
func streamBackup(ctx context.Context, cfg *appConfig, uploader *manager.Uploader, r2Key string) error {
	cmd := exec.CommandContext(ctx,
		"pg_dump",
		"-h", cfg.pgHost,
		"-p", cfg.pgPort,
		"-U", cfg.pgUser,
		"-d", cfg.pgDB,
		"--no-password",
		"-Fc", // custom binary format (supports selective + parallel restore)
		"-Z1", // compression level 1 — fastest, least CPU
	)
	// Pass password via env — never as a CLI flag
	cmd.Env = append(os.Environ(), "PGPASSWORD="+cfg.pgPassword)

	pgStdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("stdout pipe: %w", err)
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	log.Printf("pg_dump  %s@%s:%s/%s", cfg.pgUser, cfg.pgHost, cfg.pgPort, cfg.pgDB)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start pg_dump: %w", err)
	}

	// pr → S3 uploader (reads)
	// pw ← pg_dump stdout (writes compressed binary directly)
	pr, pw := io.Pipe()
	dumpDone := make(chan error, 1)

	go func() {
		// pg_dump -Fc already compresses; stream bytes straight through
		_, copyErr := io.Copy(pw, pgStdout)
		waitErr := cmd.Wait()

		switch {
		case copyErr != nil:
			pw.CloseWithError(copyErr)
			dumpDone <- copyErr
		case waitErr != nil:
			msg := strings.TrimSpace(stderrBuf.String())
			e := fmt.Errorf("pg_dump: %w — %s", waitErr, msg)
			pw.CloseWithError(e)
			dumpDone <- e
		default:
			pw.Close()
			dumpDone <- nil
		}
	}()

	log.Printf("uploading → r2://%s/%s", cfg.r2Bucket, r2Key)
	_, uploadErr := uploader.Upload(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(cfg.r2Bucket),
		Key:         aws.String(r2Key),
		Body:        pr,
		ContentType: aws.String("application/octet-stream"),
	})

	// Always wait for the dump goroutine
	dumpErr := <-dumpDone

	if uploadErr != nil {
		return fmt.Errorf("upload: %w", uploadErr)
	}
	if dumpErr != nil {
		return dumpErr
	}

	log.Printf("upload complete: %s", r2Key)
	return nil
}

// ---------------------------------------------------------------------------
// Retention cleanup
// ---------------------------------------------------------------------------

func deleteOldBackups(ctx context.Context, client *s3.Client, cfg *appConfig) {
	cutoff := time.Now().UTC().AddDate(0, 0, -cfg.retentionDays)
	prefix := fmt.Sprintf("%s/%s_", strings.Trim(cfg.r2Folder, "/"), cfg.pgDB)

	log.Printf("retention: removing backups older than %d day(s) (prefix: %s)", cfg.retentionDays, prefix)

	paginator := s3.NewListObjectsV2Paginator(client, &s3.ListObjectsV2Input{
		Bucket: aws.String(cfg.r2Bucket),
		Prefix: aws.String(prefix),
	})

	var toDelete []types.ObjectIdentifier
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			log.Printf("WARNING: list objects failed: %v", err)
			return
		}
		for _, obj := range page.Contents {
			if obj.LastModified != nil && obj.LastModified.Before(cutoff) {
				toDelete = append(toDelete, types.ObjectIdentifier{Key: obj.Key})
			}
		}
	}

	if len(toDelete) == 0 {
		log.Println("no old backups to delete")
		return
	}

	_, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
		Bucket: aws.String(cfg.r2Bucket),
		Delete: &types.Delete{Objects: toDelete},
	})
	if err != nil {
		log.Printf("WARNING: delete old backups failed: %v", err)
		return
	}
	log.Printf("deleted %d old backup(s)", len(toDelete))
}

// ---------------------------------------------------------------------------
// Main
// ---------------------------------------------------------------------------

func main() {
	log.SetFlags(log.Ldate | log.Ltime)

	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("ERROR config: %v", err)
	}

	ctx := context.Background()

	s3Client, err := newR2Client(ctx, cfg)
	if err != nil {
		log.Fatalf("ERROR r2 client: %v", err)
	}

	// Single-part concurrency = constant 5 MB memory ceiling
	uploader := manager.NewUploader(s3Client, func(u *manager.Uploader) {
		u.PartSize = 5 * 1024 * 1024 // 5 MB
		u.Concurrency = 1            // one part at a time → minimal RAM
	})

	timestamp := time.Now().UTC().Format("20060102_150405")
	filename := fmt.Sprintf("%s_%s.dump", cfg.pgDB, timestamp)
	r2Key := fmt.Sprintf("%s/%s", strings.Trim(cfg.r2Folder, "/"), filename)

	log.Println("=== backup started ===")

	if err := streamBackup(ctx, cfg, uploader, r2Key); err != nil {
		log.Fatalf("ERROR backup: %v", err)
	}

	if cfg.retentionDays > 0 {
		deleteOldBackups(ctx, s3Client, cfg)
	}

	log.Println("=== backup finished ===")
}
