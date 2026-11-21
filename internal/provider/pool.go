package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/interview/go-ai-gateway/internal/config"
)

type State struct {
	Name      string    `json:"name"`
	Model     string    `json:"model"`
	Failures  int       `json:"failures"`
	OpenUntil time.Time `json:"openUntil,omitempty"`
}
type endpoint struct {
	config.Provider
	failures  int
	openUntil time.Time
}
type Pool struct {
	mu               sync.Mutex
	providers        []*endpoint
	client           *http.Client
	failureThreshold int
	cooldown         time.Duration
}

func New(items []config.Provider, timeout time.Duration) *Pool {
	items = append([]config.Provider(nil), items...)
	sort.Slice(items, func(i, j int) bool { return items[i].Priority < items[j].Priority })
	p := &Pool{client: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, failureThreshold: 3, cooldown: 30 * time.Second}
	for _, item := range items {
		p.providers = append(p.providers, &endpoint{Provider: item})
	}
	return p
}

func (p *Pool) Do(ctx context.Context, path string, payload []byte) (*http.Response, string, error) {
	for _, ep := range p.available() {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(ep.BaseURL, "/")+path, bytes.NewReader(payload))
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("Content-Type", "application/json")
		if ep.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+ep.APIKey)
		}
		resp, err := p.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, "", ctx.Err()
			}
			p.fail(ep)
			continue
		}
		if resp.StatusCode >= 500 {
			resp.Body.Close()
			p.fail(ep)
			continue
		}
		p.success(ep)
		return resp, ep.Name, nil
	}
	return nil, "", errors.New("all upstream providers are unavailable")
}

func (p *Pool) available() []*endpoint {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	out := []*endpoint{}
	for _, ep := range p.providers {
		if now.After(ep.openUntil) {
			out = append(out, ep)
		}
	}
	return out
}
func (p *Pool) fail(ep *endpoint) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ep.failures++
	if ep.failures >= p.failureThreshold {
		ep.openUntil = time.Now().Add(p.cooldown)
	}
}
func (p *Pool) success(ep *endpoint) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ep.failures = 0
	ep.openUntil = time.Time{}
}
func (p *Pool) States() []State {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]State, 0, len(p.providers))
	for _, ep := range p.providers {
		out = append(out, State{Name: ep.Name, Model: ep.Model, Failures: ep.failures, OpenUntil: ep.openUntil})
	}
	return out
}
func (p *Pool) DefaultModel() string {
	if len(p.providers) == 0 {
		return ""
	}
	return p.providers[0].Model
}
func (p *Pool) String() string { return fmt.Sprintf("providers=%d", len(p.providers)) }
