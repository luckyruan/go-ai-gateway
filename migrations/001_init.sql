CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE IF NOT EXISTS api_keys (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL,
  key_hash text NOT NULL UNIQUE,
  rate_limit_per_minute integer NOT NULL DEFAULT 60 CHECK (rate_limit_per_minute > 0),
  enabled boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS request_logs (
  id bigserial PRIMARY KEY,
  request_id text NOT NULL UNIQUE,
  api_key_id uuid NOT NULL REFERENCES api_keys(id),
  provider text NOT NULL,
  model text NOT NULL,
  path text NOT NULL,
  status integer NOT NULL,
  latency_ms bigint NOT NULL,
  prompt_tokens integer NOT NULL DEFAULT 0,
  completion_tokens integer NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_request_logs_created_at ON request_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_request_logs_api_key_time ON request_logs(api_key_id,created_at DESC);

INSERT INTO api_keys(name,key_hash,rate_limit_per_minute)
VALUES('local-demo',encode(digest('sk-local-demo','sha256'),'hex'),60)
ON CONFLICT(key_hash) DO NOTHING;
