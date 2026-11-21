package config

import (
	"encoding/json"
	"log"
	"os"
	"time"
)

type Provider struct {
	Name     string `json:"name"`
	BaseURL  string `json:"baseUrl"`
	APIKey   string `json:"apiKey"`
	Model    string `json:"model"`
	Priority int    `json:"priority"`
}

type Config struct {
	Address        string
	DatabaseURL    string
	RedisAddress   string
	AdminKey       string
	Providers      []Provider
	RequestTimeout time.Duration
}

func Load() Config {
	c := Config{
		Address:        env("ADDRESS", ":8091"),
		DatabaseURL:    env("DATABASE_URL", "postgres://gateway:gateway_dev_password@localhost:5433/gateway?sslmode=disable"),
		RedisAddress:   env("REDIS_ADDRESS", "localhost:6380"),
		AdminKey:       env("ADMIN_API_KEY", "local-admin-key"),
		RequestTimeout: duration("REQUEST_TIMEOUT", 60*time.Second),
	}
	raw := env("PROVIDERS_JSON", `[{"name":"mock-primary","baseUrl":"http://localhost:8091/mock","model":"mock-chat","priority":1}]`)
	if err := json.Unmarshal([]byte(raw), &c.Providers); err != nil || len(c.Providers) == 0 {
		log.Fatalf("invalid PROVIDERS_JSON: %v", err)
	}
	return c
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
func duration(key string, fallback time.Duration) time.Duration {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 || parsed > time.Hour {
		return fallback
	}
	return parsed
}
