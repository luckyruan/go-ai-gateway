package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/interview/go-ai-gateway/internal/config"
)

func TestFallbackAndRedirectDoesNotForwardCredentials(t *testing.T) {
	var unexpected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { unexpected.Add(1) }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	pool := New([]config.Provider{{Name: "redirect", BaseURL: redirect.URL, APIKey: "secret"}}, time.Second)
	response, _, err := pool.Do(context.Background(), "/v1/chat/completions", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusTemporaryRedirect || unexpected.Load() != 0 {
		t.Fatal("followed redirect")
	}
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer failed.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer good.Close()
	pool = New([]config.Provider{{Name: "bad", BaseURL: failed.URL, Priority: 1}, {Name: "good", BaseURL: good.URL, Priority: 2}}, time.Second)
	response, name, err := pool.Do(context.Background(), "/v1/chat/completions", []byte(`{}`))
	if err != nil || name != "good" {
		t.Fatalf("name=%s err=%v", name, err)
	}
	response.Body.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := pool.Do(ctx, "/", nil); err == nil {
		t.Fatal("ignored cancellation")
	}
}
