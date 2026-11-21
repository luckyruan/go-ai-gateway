package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/interview/go-ai-gateway/internal/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Postgres struct{ pool *pgxpool.Pool }

func Open(ctx context.Context, url string) (*Postgres, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Postgres{pool: pool}, nil
}
func (p *Postgres) Close() { p.pool.Close() }

func HashKey(key string) string { sum := sha256.Sum256([]byte(key)); return hex.EncodeToString(sum[:]) }

func (p *Postgres) Authenticate(ctx context.Context, rawKey string) (string, int, error) {
	var id string
	var limit int
	err := p.pool.QueryRow(ctx, `SELECT id::text, rate_limit_per_minute FROM api_keys WHERE key_hash=$1 AND enabled=true`, HashKey(rawKey)).Scan(&id, &limit)
	return id, limit, err
}

func (p *Postgres) Record(ctx context.Context, r domain.UsageRecord) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO request_logs(request_id,api_key_id,provider,model,path,status,latency_ms,prompt_tokens,completion_tokens) VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9)`, r.RequestID, r.APIKeyID, r.Provider, r.Model, r.Path, r.Status, r.LatencyMS, r.PromptTokens, r.CompletionTokens)
	return err
}

type UsageSummary struct {
	Day              time.Time `json:"day"`
	Requests         int64     `json:"requests"`
	Tokens           int64     `json:"tokens"`
	AverageLatencyMS float64   `json:"averageLatencyMs"`
}

func (p *Postgres) Usage(ctx context.Context) ([]UsageSummary, error) {
	rows, err := p.pool.Query(ctx, `SELECT date_trunc('day',created_at),count(*),coalesce(sum(prompt_tokens+completion_tokens),0),coalesce(avg(latency_ms),0) FROM request_logs WHERE created_at>now()-interval '7 days' GROUP BY 1 ORDER BY 1 DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []UsageSummary{}
	for rows.Next() {
		var s UsageSummary
		if err := rows.Scan(&s.Day, &s.Requests, &s.Tokens, &s.AverageLatencyMS); err != nil {
			return nil, err
		}
		result = append(result, s)
	}
	return result, rows.Err()
}
