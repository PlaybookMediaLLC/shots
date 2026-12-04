package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

type capturePlatformConfiguration struct {
	fakeConfiguration
	capturePlatformStore
	heartbeatID    string
	heartbeatToken string
	heartbeatVer   string
	webhookID      string
	webhookSig     string
	webhookBody    string
	webhookErr     error
	webhookCalls   int
}

func (c *capturePlatformConfiguration) HeartbeatPrivateRunner(_ context.Context, id, token, version string) (*product.PrivateRunnerRecord, error) {
	c.heartbeatID = id
	c.heartbeatToken = token
	c.heartbeatVer = version
	return &product.PrivateRunnerRecord{ID: id, Name: "vpc-runner", Status: "ONLINE"}, nil
}

func (c *capturePlatformConfiguration) IngestFeatureFlagWebhook(_ context.Context, id, signature string, body []byte) (bool, error) {
	c.webhookCalls++
	c.webhookID = id
	c.webhookSig = signature
	c.webhookBody = string(body)
	if c.webhookErr != nil {
		return false, c.webhookErr
	}
	return true, nil
}

func TestPrivateRunnerHeartbeatRequiresBearerToken(t *testing.T) {
	cfg := &capturePlatformConfiguration{}
	h := NewWithConfiguration(&fakeStore{}, &fakeScheduler{}, &fakeVerifier{}, "service-secret", cfg)

	req := httptest.NewRequest(http.MethodPost, "/v1/private-runners/run_1/heartbeat", strings.NewReader(`{"version":"1.2.3"}`))
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer token, got %d", res.Code)
	}

	shortReq := httptest.NewRequest(http.MethodPost, "/v1/private-runners/run_1/heartbeat", strings.NewReader(`{"version":"1.2.3"}`))
	shortReq.Header.Set("Authorization", "Bearer short")
	shortRes := httptest.NewRecorder()
	h.ServeHTTP(shortRes, shortReq)
	if shortRes.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for short bearer token, got %d", shortRes.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/private-runners/run_1/heartbeat", strings.NewReader(`{"version":"1.2.3"}`))
	req.Header.Set("Authorization", "Bearer runner-tok-abcdef01")
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200 with bearer token, got %d: %s", res.Code, res.Body.String())
	}
	if cfg.heartbeatID != "run_1" || cfg.heartbeatToken != "runner-tok-abcdef01" || cfg.heartbeatVer != "1.2.3" {
		t.Fatalf("unexpected heartbeat call: id=%q token=%q ver=%q", cfg.heartbeatID, cfg.heartbeatToken, cfg.heartbeatVer)
	}

	// Public listener mount (`PUBLIC_PORT`) must propagate bearer token into context too.
	pubMux := http.NewServeMux()
	pubMux.Handle("POST /v1/private-runners/{id}/heartbeat", PrivateRunnerHeartbeatHandler(cfg))

	pubNoAuth := httptest.NewRequest(http.MethodPost, "/v1/private-runners/run_pub/heartbeat", strings.NewReader(`{"version":"2.0.0"}`))
	pubNoAuthRes := httptest.NewRecorder()
	pubMux.ServeHTTP(pubNoAuthRes, pubNoAuth)
	if pubNoAuthRes.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 from public handler without bearer token, got %d", pubNoAuthRes.Code)
	}

	pubReq := httptest.NewRequest(http.MethodPost, "/v1/private-runners/run_pub/heartbeat", strings.NewReader(`{"version":"2.0.0"}`))
	pubReq.Header.Set("Authorization", "Bearer runner-public-token-123456")
	pubRes := httptest.NewRecorder()
	pubMux.ServeHTTP(pubRes, pubReq)
	if pubRes.Code != http.StatusOK {
		t.Fatalf("expected 200 from public handler with bearer token, got %d: %s", pubRes.Code, pubRes.Body.String())
	}
	if cfg.heartbeatID != "run_pub" || cfg.heartbeatToken != "runner-public-token-123456" || cfg.heartbeatVer != "2.0.0" {
		t.Fatalf("unexpected public heartbeat call: id=%q token=%q ver=%q", cfg.heartbeatID, cfg.heartbeatToken, cfg.heartbeatVer)
	}
}

func TestFeatureFlagWebhookRequiresServiceAuthAndPreservesExactBody(t *testing.T) {
	cfg := &capturePlatformConfiguration{}
	h := NewWithConfiguration(&fakeStore{}, &fakeScheduler{}, &fakeVerifier{}, "service-secret", cfg)

	raw := "{\"kind\":\"flag\",\"title\":\"Rolled out é\"}\n"
	payload, _ := json.Marshal(map[string]string{"signature": "sig-hex-123", "body": raw})

	req := httptest.NewRequest(http.MethodPost, "/v1/internal/feature-flag-webhooks/ff_1", strings.NewReader(string(payload)))
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized || cfg.webhookCalls != 0 {
		t.Fatalf("expected 401 without service auth, got %d calls=%d", res.Code, cfg.webhookCalls)
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/internal/feature-flag-webhooks/ff_1", strings.NewReader(string(payload)))
	req.Header.Set("Authorization", "Bearer service-secret")
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || cfg.webhookBody != raw || cfg.webhookSig != "sig-hex-123" || cfg.webhookID != "ff_1" {
		t.Fatalf("unexpected webhook result: code=%d body=%q sig=%q", res.Code, cfg.webhookBody, cfg.webhookSig)
	}

	cfg.webhookErr = publishing.ErrUnauthorized
	req = httptest.NewRequest(http.MethodPost, "/v1/internal/feature-flag-webhooks/ff_1", strings.NewReader(string(payload)))
	req.Header.Set("Authorization", "Bearer service-secret")
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on signature failure, got %d", res.Code)
	}
}
