package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/interview/go-ai-gateway/internal/domain"
	"github.com/interview/go-ai-gateway/internal/provider"
	"github.com/interview/go-ai-gateway/internal/ratelimit"
	"github.com/interview/go-ai-gateway/internal/store"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type contextKey string

const identityKey contextKey = "identity"

type identity struct {
	id    string
	limit int
}

type Server struct {
	store     *store.Postgres
	limiter   *ratelimit.Limiter
	providers *provider.Pool
	adminKey  string
	requests  *prometheus.CounterVec
	latency   *prometheus.HistogramVec
	registry  *prometheus.Registry
}

func New(db *store.Postgres, limiter *ratelimit.Limiter, providers *provider.Pool, adminKey string) *Server {
	s := &Server{store: db, limiter: limiter, providers: providers, adminKey: adminKey,
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "ai_gateway_requests_total", Help: "Gateway requests"}, []string{"provider", "status"}),
		latency:  prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "ai_gateway_request_duration_seconds", Help: "Upstream latency", Buckets: prometheus.DefBuckets}, []string{"provider"})}
	s.registry = prometheus.NewRegistry()
	s.registry.MustRegister(s.requests, s.latency)
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.Handle("GET /metrics", promhttp.HandlerFor(s.registry, promhttp.HandlerOpts{}))
	mux.HandleFunc("POST /mock/v1/chat/completions", mockChat)
	mux.HandleFunc("POST /v1/chat/completions", s.auth(s.chat))
	mux.HandleFunc("POST /v1/agent/run", s.auth(s.agent))
	mux.HandleFunc("GET /v1/models", s.auth(s.models))
	mux.HandleFunc("GET /admin/providers", s.admin(s.providerStates))
	mux.HandleFunc("GET /admin/usage", s.admin(s.usage))
	return logRequests(mux)
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if raw == "" {
			raw = r.Header.Get("X-API-Key")
		}
		if raw == "" {
			writeJSON(w, 401, map[string]string{"error": "missing API key"})
			return
		}
		authCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		id, limit, err := s.store.Authenticate(authCtx, raw)
		if err != nil {
			writeJSON(w, 401, map[string]string{"error": "invalid API key"})
			return
		}
		allowed, remaining, retry, err := s.limiter.Allow(authCtx, id, limit)
		if err != nil {
			writeJSON(w, 503, map[string]string{"error": "rate limiter unavailable"})
			return
		}
		w.Header().Set("X-RateLimit-Remaining", strconv.FormatInt(remaining, 10))
		if !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
			writeJSON(w, 429, map[string]string{"error": "rate limit exceeded"})
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), identityKey, identity{id: id, limit: limit})))
	}
}
func (s *Server) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.adminKey == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Admin-Key")), []byte(s.adminKey)) != 1 {
			writeJSON(w, 401, map[string]string{"error": "invalid admin key"})
			return
		}
		next(w, r)
	}
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	requestID := newID()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "request too large"})
		return
	}
	var chat domain.ChatRequest
	if err = json.Unmarshal(body, &chat); err != nil || len(chat.Messages) == 0 {
		writeJSON(w, 400, map[string]string{"error": "messages are required"})
		return
	}
	if chat.Model == "" {
		chat.Model = s.providers.DefaultModel()
		body, err = withDefaultModel(body, chat.Model)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid JSON object"})
			return
		}
	}
	resp, providerName, err := s.providers.Do(r.Context(), "/v1/chat/completions", body)
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": err.Error()})
		return
	}
	defer resp.Body.Close()
	var data []byte
	if !chat.Stream {
		data, err = readLimited(resp.Body, 8<<20)
		if err != nil {
			writeJSON(w, 502, map[string]string{"error": "upstream response unavailable or too large"})
			return
		}
	}
	for _, header := range []string{"Content-Type", "Cache-Control"} {
		if value := resp.Header.Get(header); value != "" {
			w.Header().Set(header, value)
		}
	}
	w.Header().Set("X-Request-ID", requestID)
	w.Header().Set("X-Upstream-Provider", providerName)
	w.WriteHeader(resp.StatusCode)
	var usage domain.Usage
	if chat.Stream {
		stream := &usageStreamReader{reader: resp.Body}
		if err := forwardStream(w, stream); err != nil {
			slog.Warn("stream interrupted", "requestId", requestID, "error", err)
		}
		usage = stream.usage
		if !stream.reported {
			slog.Info("stream token usage unknown", "requestId", requestID)
		}
	} else {
		_, _ = w.Write(data)
		var parsed domain.ChatResponse
		if json.Unmarshal(data, &parsed) == nil {
			usage = parsed.Usage
		}
	}
	duration := time.Since(started)
	s.requests.WithLabelValues(providerName, strconv.Itoa(resp.StatusCode)).Inc()
	s.latency.WithLabelValues(providerName).Observe(duration.Seconds())
	ident := r.Context().Value(identityKey).(identity)
	auditCtx, auditCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	defer auditCancel()
	if err := s.store.Record(auditCtx, domain.UsageRecord{RequestID: requestID, APIKeyID: ident.id, Provider: providerName, Model: chat.Model, Path: r.URL.Path, Status: resp.StatusCode, LatencyMS: duration.Milliseconds(), PromptTokens: usage.PromptTokens, CompletionTokens: usage.CompletionTokens}); err != nil {
		slog.Error("usage audit failed", "requestId", requestID, "error", err)
	}
}

func (s *Server) agent(w http.ResponseWriter, r *http.Request) {
	var input domain.AgentRequest
	if !decode(w, r, &input) {
		return
	}
	if len(input.Messages) == 0 {
		writeJSON(w, 400, map[string]string{"error": "messages are required"})
		return
	}
	if input.Model == "" {
		input.Model = s.providers.DefaultModel()
	}
	request := domain.ChatRequest{Model: input.Model, Messages: input.Messages, Tools: agentTools()}
	first, providerName, err := s.callJSON(r.Context(), request)
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": err.Error()})
		return
	}
	if len(first.Choices) == 0 || len(first.Choices[0].Message.ToolCalls) == 0 {
		writeJSON(w, 200, map[string]any{"provider": providerName, "response": first, "steps": 0})
		return
	}
	assistant := first.Choices[0].Message
	request.Messages = append(request.Messages, assistant)
	steps := []map[string]any{}
	if len(assistant.ToolCalls) > 16 {
		writeJSON(w, 502, map[string]string{"error": "too many upstream tool calls"})
		return
	}
	for _, call := range assistant.ToolCalls {
		result, toolErr := executeTool(call.Function)
		if toolErr != nil {
			result = "error: " + toolErr.Error()
		}
		request.Messages = append(request.Messages, domain.Message{Role: "tool", ToolCallID: call.ID, Content: result})
		steps = append(steps, map[string]any{"tool": call.Function.Name, "result": result})
	}
	second, secondProvider, err := s.callJSON(r.Context(), request)
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"provider": secondProvider, "response": second, "steps": steps})
}

func (s *Server) callJSON(ctx context.Context, request domain.ChatRequest) (domain.ChatResponse, string, error) {
	resp, name, err := s.providers.Do(ctx, "/v1/chat/completions", domain.Marshal(request))
	if err != nil {
		return domain.ChatResponse{}, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return domain.ChatResponse{}, name, fmt.Errorf("upstream returned HTTP %d", resp.StatusCode)
	}
	data, err := readLimited(resp.Body, 8<<20)
	if err != nil {
		return domain.ChatResponse{}, name, err
	}
	var output domain.ChatResponse
	err = json.Unmarshal(data, &output)
	return output, name, err
}
func (s *Server) models(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"object": "list", "data": []map[string]string{{"id": s.providers.DefaultModel(), "object": "model"}}})
}
func (s *Server) providerStates(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, s.providers.States())
}
func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	summary, err := s.store.Usage(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, summary)
}
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.limiter.Ping(r.Context()); err != nil {
		writeJSON(w, 503, map[string]string{"status": "DOWN", "component": "redis"})
		return
	}
	writeJSON(w, 200, map[string]string{"status": "UP"})
}

func agentTools() []domain.Tool {
	return []domain.Tool{
		{Type: "function", Function: domain.ToolFunction{Name: "current_time", Description: "Get current time for an IANA timezone", Parameters: map[string]any{"type": "object", "properties": map[string]any{"timezone": map[string]string{"type": "string"}}, "required": []string{"timezone"}}}},
		{Type: "function", Function: domain.ToolFunction{Name: "calculator", Description: "Perform basic arithmetic", Parameters: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]string{"type": "number"}, "b": map[string]string{"type": "number"}, "operator": map[string]string{"type": "string"}}, "required": []string{"a", "b", "operator"}}}},
	}
}
func executeTool(call domain.FunctionCall) (string, error) {
	if len(call.Arguments) > 64<<10 {
		return "", fmt.Errorf("tool arguments too large")
	}
	switch call.Name {
	case "current_time":
		var a struct {
			Timezone string `json:"timezone"`
		}
		if err := json.Unmarshal([]byte(call.Arguments), &a); err != nil {
			return "", err
		}
		location, err := time.LoadLocation(a.Timezone)
		if err != nil {
			return "", err
		}
		return time.Now().In(location).Format(time.RFC3339), nil
	case "calculator":
		var a struct {
			A        float64 `json:"a"`
			B        float64 `json:"b"`
			Operator string  `json:"operator"`
		}
		if err := json.Unmarshal([]byte(call.Arguments), &a); err != nil {
			return "", err
		}
		var result float64
		switch a.Operator {
		case "+":
			result = a.A + a.B
		case "-":
			result = a.A - a.B
		case "*":
			result = a.A * a.B
		case "/":
			if a.B == 0 {
				return "", fmt.Errorf("division by zero")
			}
			result = a.A / a.B
		default:
			return "", fmt.Errorf("unsupported operator")
		}
		return strconv.FormatFloat(result, 'f', -1, 64), nil
	default:
		return "", fmt.Errorf("tool is not allowed")
	}
}

func mockChat(w http.ResponseWriter, r *http.Request) {
	var request domain.ChatRequest
	if !decode(w, r, &request) {
		return
	}
	if request.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n")
		return
	}
	last := ""
	for i := len(request.Messages) - 1; i >= 0; i-- {
		if request.Messages[i].Role == "tool" {
			last = request.Messages[i].Content
			response := domain.ChatResponse{ID: "mock-2", Choices: []domain.Choice{{Message: domain.Message{Role: "assistant", Content: "工具执行结果是：" + last}, FinishReason: "stop"}}, Usage: domain.Usage{PromptTokens: 20, CompletionTokens: 8, TotalTokens: 28}}
			writeJSON(w, 200, response)
			return
		}
		if request.Messages[i].Role == "user" {
			last = request.Messages[i].Content
			break
		}
	}
	message := domain.Message{Role: "assistant", Content: "Mock 模型回复：" + last}
	if len(request.Tools) > 0 && (strings.Contains(strings.ToLower(last), "time") || strings.Contains(last, "时间")) {
		message.Content = ""
		message.ToolCalls = []domain.ToolCall{{ID: "call_time_1", Type: "function", Function: domain.FunctionCall{Name: "current_time", Arguments: `{"timezone":"Asia/Shanghai"}`}}}
	}
	writeJSON(w, 200, domain.ChatResponse{ID: "mock-1", Choices: []domain.Choice{{Message: message, FinishReason: "stop"}}, Usage: domain.Usage{PromptTokens: 12, CompletionTokens: 6, TotalTokens: 18}})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(v); err != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid JSON"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, 400, map[string]string{"error": "one JSON value is required"})
		return false
	}
	return true
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func serverError(w http.ResponseWriter, err error) {
	slog.Error("request failed", "error", err)
	writeJSON(w, 500, map[string]string{"error": "internal server error"})
}
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		next.ServeHTTP(w, r)
		slog.Info("request", "method", r.Method, "path", r.URL.Path, "duration", time.Since(started))
	})
}
func newID() string {
	bytes := make([]byte, 16)
	_, _ = rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("upstream response too large")
	}
	return data, nil
}

// Flush after each upstream read; a plain io.Copy may buffer the entire short SSE response.
// Once headers/bytes are sent, errors are logged rather than retried on another provider.
func forwardStream(writer http.ResponseWriter, reader io.Reader) error {
	controller := http.NewResponseController(writer)
	buffer := make([]byte, 32*1024)
	for {
		n, err := reader.Read(buffer)
		if n > 0 {
			if _, writeErr := writer.Write(buffer[:n]); writeErr != nil {
				return writeErr
			}
			if flushErr := controller.Flush(); flushErr != nil {
				return flushErr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func withDefaultModel(body []byte, model string) ([]byte, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil {
		return nil, err
	}
	if object == nil {
		return nil, errors.New("JSON object required")
	}
	encoded, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	object["model"] = encoded
	return json.Marshal(object)
}

type usageStreamReader struct {
	reader     io.Reader
	line       []byte
	discarding bool
	usage      domain.Usage
	reported   bool
}

func (s *usageStreamReader) Read(p []byte) (int, error) {
	n, err := s.reader.Read(p)
	for _, b := range p[:n] {
		if b == '\n' {
			if !s.discarding {
				line := strings.TrimSpace(string(s.line))
				if strings.HasPrefix(line, "data:") {
					var event struct {
						Usage *domain.Usage `json:"usage"`
					}
					if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event) == nil && event.Usage != nil {
						s.usage = *event.Usage
						s.reported = true
					}
				}
			}
			s.line = s.line[:0]
			s.discarding = false
		} else if !s.discarding {
			if len(s.line) >= 64<<10 {
				s.line = s.line[:0]
				s.discarding = true
			} else {
				s.line = append(s.line, b)
			}
		}
	}
	return n, err
}
