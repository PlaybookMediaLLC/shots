// Package platformai calls the platform's language models from Go. It uses
// OpenRouter, as the web does (lib/ai/models), with the same role catalog and
// overrides, and asks for JSON that matches a schema. Usage accounting
// returns each call's cost, which the caller records.
package platformai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Role names the kind of work a call does; lib/ai/models/catalog.ts maps the
// same roles to the same models.
type Role string

const (
	RoleFast     Role = "fast"
	RoleDrafting Role = "drafting"
	RoleDeep     Role = "deep"
	RoleNano     Role = "nano"
)

var defaultModels = map[Role]string{
	RoleDeep: "anthropic/claude-sonnet-5.5", RoleDrafting: "anthropic/claude-sonnet-5.5",
	RoleFast: "anthropic/claude-haiku-5.5", RoleNano: "anthropic/claude-haiku-5.5",
}

type modelPrice struct {
	inputPerMillion  float64
	outputPerMillion float64
}

// modelPrices mirrors clients/apps/web/lib/ai/metering/pricing.ts so Go-side
// metering never silently records $0 when OpenRouter omits usage.cost.
var modelPrices = map[string]modelPrice{
	"anthropic/claude-haiku-5.5":  {inputPerMillion: 0.5, outputPerMillion: 2.5},
	"anthropic/claude-opus-5.5":   {inputPerMillion: 4.0, outputPerMillion: 20.0},
	"anthropic/claude-sonnet-5.5": {inputPerMillion: 2.0, outputPerMillion: 10.0},
	"anthropic/claude-haiku-4.5":  {inputPerMillion: 1.0, outputPerMillion: 5.0},
	"google/gemini-2.5-flash":     {inputPerMillion: 0.3, outputPerMillion: 2.5},
}

// unlistedModelPrice matches UNLISTED_MODEL_PRICE (Opus) so unknown models never undercharge.
var unlistedModelPrice = modelPrices["anthropic/claude-opus-5.5"]

func fallbackTokenCostUSD(model string, inputTokens, outputTokens int) float64 {
	if inputTokens <= 0 && outputTokens <= 0 {
		return 0
	}
	price, ok := modelPrices[model]
	if !ok {
		price = unlistedModelPrice
	}
	return (float64(max(inputTokens, 0))*price.inputPerMillion + float64(max(outputTokens, 0))*price.outputPerMillion) / 1_000_000
}

var (
	fencedJSONBlock = regexp.MustCompile("(?is)```(?:jsonc?|javascript|js)?\\s*\\n?(.*?)\\s*```")
	safeErrToken    = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,64}$`)
)

func extractJSONPayload(content string) string {
	trimmed := strings.TrimSpace(content)
	if json.Valid([]byte(trimmed)) {
		return trimmed
	}
	if strings.HasPrefix(trimmed, "```") {
		if nl := strings.IndexByte(trimmed, '\n'); nl >= 0 {
			rest := trimmed[nl+1:]
			if end := strings.LastIndex(rest, "```"); end >= 0 {
				if inner := strings.TrimSpace(rest[:end]); inner != "" {
					return inner
				}
			}
		}
	}
	objStart, objEnd := strings.IndexByte(trimmed, '{'), strings.LastIndexByte(trimmed, '}')
	arrStart, arrEnd := strings.IndexByte(trimmed, '['), strings.LastIndexByte(trimmed, ']')
	switch {
	case objStart >= 0 && objEnd > objStart && (arrStart < 0 || objStart < arrStart):
		return strings.TrimSpace(trimmed[objStart : objEnd+1])
	case arrStart >= 0 && arrEnd > arrStart:
		return strings.TrimSpace(trimmed[arrStart : arrEnd+1])
	}
	if match := fencedJSONBlock.FindStringSubmatch(trimmed); len(match) == 2 {
		if inner := strings.TrimSpace(match[1]); inner != "" {
			return inner
		}
	}
	return trimmed
}

func sanitizedProviderErrorCode(body []byte) string {
	var parsed struct {
		Error struct {
			Code any    `json:"code"`
			Type string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return ""
	}
	for _, candidate := range []string{fmt.Sprint(parsed.Error.Code), parsed.Error.Type} {
		candidate = strings.TrimSpace(candidate)
		if candidate != "" && candidate != "<nil>" && safeErrToken.MatchString(candidate) {
			return candidate
		}
	}
	return ""
}

func baseURLOverrideAllowed() bool {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("NODE_ENV")))
	if env == "production" {
		return false
	}
	if os.Getenv("PLATFORM_E2E_HOOKS") == "1" {
		return true
	}
	return env == "test" || env == "development"
}

var modelEnv = map[Role]string{
	RoleFast: "PLATFORM_AI_MODEL_FAST", RoleDeep: "PLATFORM_AI_MODEL_DEEP",
	RoleNano: "PLATFORM_AI_MODEL_NANO", RoleDrafting: "PLATFORM_AI_MODEL_DRAFTING",
}

const defaultBaseURL = "https://openrouter.ai/api/v1"

// Client calls the configured structured chat completions endpoint.
type Client struct {
	APIKey  string
	BaseURL string
	HTTP    *http.Client
	Models  map[Role]string
	local   bool
}

// LocalNavigationClient accepts only an operator-configured loopback port.
// Neither redirects nor proxy settings may forward observations elsewhere.
func LocalNavigationClient() *Client {
	model := strings.TrimSpace(os.Getenv("SHOTS_RUNNER_NAVIGATION_MODEL"))
	port, err := strconv.ParseUint(os.Getenv("SHOTS_RUNNER_NAVIGATION_PORT"), 10, 16)
	if model == "" || err != nil || port == 0 {
		return nil
	}
	return &Client{
		local:   true,
		BaseURL: fmt.Sprintf("http://127.0.0.1:%d/v1", port),
		Models:  map[Role]string{RoleFast: model},
		HTTP: &http.Client{
			Timeout:       20 * time.Second,
			Transport:     &http.Transport{DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// FromEnvironment reads OPENROUTER_API_KEY and the PLATFORM_AI_MODEL_*
// overrides. OPENROUTER_BASE_URL points calls at a fake provider in tests
// and is ignored when NODE_ENV=production (docs/rfcs/036). It returns nil
// without a key, so callers degrade instead of calling a model.
func FromEnvironment() *Client {
	key := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY"))
	if key == "" {
		return nil
	}
	base := defaultBaseURL
	if override := strings.TrimRight(strings.TrimSpace(os.Getenv("OPENROUTER_BASE_URL")), "/"); override != "" && baseURLOverrideAllowed() {
		base = override
	}
	models := map[Role]string{}
	for role, model := range defaultModels {
		models[role] = model
		if override := strings.TrimSpace(os.Getenv(modelEnv[role])); override != "" {
			models[role] = override
		}
	}
	return &Client{APIKey: key, BaseURL: base, HTTP: &http.Client{Timeout: 2 * time.Minute}, Models: models}
}

// ImageInput is a base64-encoded image attached to a multimodal model request.
type ImageInput struct {
	MediaType string
	Base64    string
}

// Request is one schema-constrained call. Prompt holds the user turn; untrusted
// content belongs there, fenced, never in System.
type Request struct {
	Images     []ImageInput
	MaxTokens  int
	Prompt     string
	Role       Role
	Schema     json.RawMessage
	SchemaName string
	System     string
}

// Usage is what one call consumed.
type Usage struct {
	CostUSD      float64 `json:"costUsd"`
	InputTokens  int     `json:"inputTokens"`
	OutputTokens int     `json:"outputTokens"`
}

// Tokens is the call's total token count, which run budgets are kept in.
func (u Usage) Tokens() int { return u.InputTokens + u.OutputTokens }

// Error is a provider failure. Retryable is true for rate limits, server
// errors, and network failures; false for a request the provider refused.
type Error struct {
	Retryable bool
	Status    int
	message   string
}

func (e *Error) Error() string { return e.message }

// ErrSchema reports a reply that was not JSON matching the schema.
var ErrSchema = errors.New("the model reply did not match the schema")

// Structured sends the request and decodes the reply into out.
func (c *Client) Structured(ctx context.Context, request Request, out any) (Usage, error) {
	model := c.Models[request.Role]
	if model == "" {
		model = defaultModels[RoleFast]
	}
	maxTokens := request.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4_000
	}
	// Schema enforcement is carried in response_format with strict: true and
	// provider.require_parameters: true; duplicating the schema in the system
	// prompt wastes prompt tokens on every call.
	system := request.System
	var userContent any = request.Prompt
	if len(request.Images) > 0 {
		parts := []map[string]any{{"type": "text", "text": request.Prompt}}
		for _, img := range request.Images {
			if img.Base64 == "" || img.MediaType == "" {
				continue
			}
			parts = append(parts, map[string]any{
				"type":      "image_url",
				"image_url": map[string]string{"url": "data:" + img.MediaType + ";base64," + img.Base64},
			})
		}
		userContent = parts
	}
	payload := map[string]any{
		"max_tokens": maxTokens,
		"messages": []map[string]any{
			{"content": system, "role": "system"},
			{"content": userContent, "role": "user"},
		},
		"model": model,
		"response_format": map[string]any{"type": "json_schema", "json_schema": map[string]any{
			"name": request.SchemaName, "schema": request.Schema, "strict": true}},
	}
	// Keep hosted retention, parameter and accounting requirements intact.
	// Local models such as Gemma reject a request that asks for reasoning.
	if c.local {
		payload["temperature"] = 0
	} else {
		// Hosted Claude uses its default temperature. Low effort limits
		// reasoning tokens within the completion budget.
		payload["provider"] = map[string]any{"data_collection": "deny", "require_parameters": true, "zdr": true}
		payload["reasoning"] = map[string]string{"effort": "low"}
		payload["usage"] = map[string]bool{"include": true}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Usage{}, err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Usage{}, err
	}
	if !c.local {
		httpRequest.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	startedAt := time.Now()
	response, err := c.HTTP.Do(httpRequest)
	latencyMs := time.Since(startedAt).Milliseconds()
	if err != nil {
		slog.WarnContext(ctx, "platformai_call_failed",
			"model", model, "role", string(request.Role), "status", 0,
			"latency_ms", latencyMs, "retryable", true, "reason", "network")
		return Usage{}, &Error{Retryable: true, message: "the model provider is unreachable"}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		slog.WarnContext(ctx, "platformai_call_failed",
			"model", model, "role", string(request.Role), "status", response.StatusCode,
			"latency_ms", latencyMs, "retryable", true, "reason", "read_body")
		return Usage{}, &Error{Retryable: true, message: "the model reply was cut off"}
	}
	if response.StatusCode != http.StatusOK {
		retryable := response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500
		attrs := []any{
			"model", model, "role", string(request.Role), "status", response.StatusCode,
			"latency_ms", latencyMs, "retryable", retryable,
		}
		if code := sanitizedProviderErrorCode(data); code != "" {
			attrs = append(attrs, "provider_error_code", code)
		}
		slog.WarnContext(ctx, "platformai_call_failed", attrs...)
		return Usage{}, &Error{Retryable: retryable, Status: response.StatusCode, message: fmt.Sprintf("the model provider returned %d", response.StatusCode)}
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			CompletionTokens int     `json:"completion_tokens"`
			Cost             float64 `json:"cost"`
			PromptTokens     int     `json:"prompt_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &reply); err != nil || len(reply.Choices) == 0 {
		slog.WarnContext(ctx, "platformai_call_failed",
			"model", model, "role", string(request.Role), "status", response.StatusCode,
			"latency_ms", latencyMs, "retryable", false, "reason", "invalid_envelope")
		return Usage{}, ErrSchema
	}
	costUSD := reply.Usage.Cost
	if !c.local && (math.IsNaN(costUSD) || math.IsInf(costUSD, 0) || costUSD <= 0) && (reply.Usage.PromptTokens > 0 || reply.Usage.CompletionTokens > 0) {
		costUSD = fallbackTokenCostUSD(model, reply.Usage.PromptTokens, reply.Usage.CompletionTokens)
	}
	usage := Usage{CostUSD: costUSD, InputTokens: reply.Usage.PromptTokens, OutputTokens: reply.Usage.CompletionTokens}
	content := extractJSONPayload(reply.Choices[0].Message.Content)
	if err := json.Unmarshal([]byte(content), out); err != nil {
		slog.WarnContext(ctx, "platformai_call_failed",
			"model", model, "role", string(request.Role), "status", response.StatusCode,
			"latency_ms", latencyMs, "input_tokens", usage.InputTokens, "output_tokens", usage.OutputTokens,
			"retryable", false, "reason", "schema_mismatch")
		return usage, ErrSchema
	}
	slog.InfoContext(ctx, "platformai_call_completed",
		"model", model, "role", string(request.Role), "status", response.StatusCode,
		"latency_ms", latencyMs, "input_tokens", usage.InputTokens, "output_tokens", usage.OutputTokens,
		"retryable", false)
	return usage, nil
}

// CostMicros is the call's cost in USD micros. Onboarding records it on the
// run; the platform pays it, not the workspace's AI credits.
func (u Usage) CostMicros() int64 { return int64(math.Round(u.CostUSD * 1e6)) }
