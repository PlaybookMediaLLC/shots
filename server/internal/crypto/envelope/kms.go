package envelope

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/credentials"
)

const (
	kmsServiceName    = "kms"
	kmsContentType    = "application/x-amz-json-1.1"
	kmsMaxResponseLen = 1 << 20
	kmsTimeout        = 10 * time.Second
)

var defaultKMSHTTPClient = &http.Client{
	Timeout:   kmsTimeout,
	Transport: publicnet.Transport(),
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// AWSKMSProvider wraps and unwraps per-record AES-256 DEKs via AWS KMS
// TrentService.GenerateDataKey and TrentService.Decrypt signed with AWS SigV4.
// Every call binds EncryptionContext (organization_id, purpose, resource_id,
// generation) so ciphertext cannot be replayed across tenants or resources.
type AWSKMSProvider struct {
	DefaultKeyID string
	Region       string
	Endpoint     string
	Credentials  aws.CredentialsProvider
	HTTP         *http.Client
	Now          func() time.Time

	resolvedMu         sync.RWMutex
	resolvedDefaultARN string
}

// AWSKMSFromEnvironment loads AWS KMS settings when PLATFORM_CAPTURE_AWS_KMS_KEY_ID
// is configured. Supports PLATFORM_CAPTURE_AWS_ACCESS_KEY_ID/SECRET_ACCESS_KEY
// or standard AWS_ACCESS_KEY_ID/AWS_SECRET_ACCESS_KEY(+AWS_SESSION_TOKEN).
func AWSKMSFromEnvironment() (*AWSKMSProvider, error) {
	return AWSKMSFromEnvironmentWithKey("PLATFORM_CAPTURE_AWS_KMS_KEY_ID")
}

// AWSKMSFromEnvironmentWithKey loads AWS KMS settings using keyEnv as the KMS
// key ID environment variable while sharing region, credentials, and endpoint
// configuration.
func AWSKMSFromEnvironmentWithKey(keyEnv string) (*AWSKMSProvider, error) {
	keyID := strings.TrimSpace(os.Getenv(keyEnv))
	if keyID == "" {
		return nil, nil
	}
	region := firstNonEmpty(
		os.Getenv("PLATFORM_CAPTURE_AWS_KMS_REGION"),
		os.Getenv("AWS_REGION"),
		os.Getenv("AWS_DEFAULT_REGION"),
	)
	if region == "" {
		return nil, fmt.Errorf("%w: PLATFORM_CAPTURE_AWS_KMS_REGION is required when AWS KMS is enabled", ErrInvalidConfig)
	}
	accessKey := firstNonEmpty(os.Getenv("PLATFORM_CAPTURE_AWS_ACCESS_KEY_ID"), os.Getenv("AWS_ACCESS_KEY_ID"))
	secretKey := firstNonEmpty(os.Getenv("PLATFORM_CAPTURE_AWS_SECRET_ACCESS_KEY"), os.Getenv("AWS_SECRET_ACCESS_KEY"))
	sessionToken := firstNonEmpty(os.Getenv("PLATFORM_CAPTURE_AWS_SESSION_TOKEN"), os.Getenv("AWS_SESSION_TOKEN"))
	if accessKey == "" || secretKey == "" {
		return nil, fmt.Errorf("%w: AWS credentials are required when %s is set", ErrInvalidConfig, keyEnv)
	}
	customEndpoint := strings.TrimSpace(os.Getenv("PLATFORM_CAPTURE_AWS_KMS_ENDPOINT"))
	endpoint := customEndpoint
	if endpoint == "" {
		endpoint = fmt.Sprintf("https://kms.%s.amazonaws.com/", region)
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return nil, fmt.Errorf("%w: invalid AWS KMS endpoint", ErrInvalidConfig)
	}
	// Standard public AWS endpoints use publicnet.Transport(); explicit custom
	// endpoints (e.g., AWS PrivateLink VPC endpoints or LocalStack) use a pooled
	// standard transport with redirects disabled.
	client := defaultKMSHTTPClient
	if customEndpoint != "" {
		client = &http.Client{
			Timeout: kmsTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &AWSKMSProvider{
		DefaultKeyID: keyID,
		Region:       region,
		Endpoint:     endpoint,
		Credentials:  credentials.NewStaticCredentialsProvider(accessKey, secretKey, sessionToken),
		HTTP:         client,
		Now:          time.Now,
	}, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func (p *AWSKMSProvider) Name() string { return "aws-kms" }

func (p *AWSKMSProvider) callKMS(ctx context.Context, target string, reqBody any, out any) error {
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", kmsContentType)
	req.Header.Set("X-Amz-Target", target)
	creds, err := p.Credentials.Retrieve(ctx)
	if err != nil {
		return fmt.Errorf("%w: aws kms credentials unavailable", ErrProviderUnavailable)
	}
	hash := sha256.Sum256(payload)
	now := time.Now().UTC()
	if p.Now != nil {
		now = p.Now().UTC()
	}
	signer := v4.NewSigner()
	if err := signer.SignHTTP(ctx, creds, req, hex.EncodeToString(hash[:]), kmsServiceName, p.Region, now); err != nil {
		return err
	}
	httpClient := p.HTTP
	if httpClient == nil {
		httpClient = defaultKMSHTTPClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: aws kms request failed", ErrProviderUnavailable)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, kmsMaxResponseLen))
	if err != nil {
		return fmt.Errorf("%w: aws kms response read failed", ErrProviderUnavailable)
	}
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 || isRetryableKMSError(data) {
			return fmt.Errorf("%w: aws kms %s status %d", ErrProviderUnavailable, target, resp.StatusCode)
		}
		return fmt.Errorf("%w: aws kms rejected %s: status %d", ErrRefused, target, resp.StatusCode)
	}
	return json.Unmarshal(data, out)
}

func isRetryableKMSError(body []byte) bool {
	var apiErr struct {
		Type string `json:"__type"`
	}
	if err := json.Unmarshal(body, &apiErr); err != nil {
		return false
	}
	lower := strings.ToLower(apiErr.Type)
	return strings.Contains(lower, "throttling") || strings.Contains(lower, "dependencytimeout") || strings.Contains(lower, "kmsinternal")
}

func (p *AWSKMSProvider) GenerateDataKey(ctx context.Context, keyIDOverride string, ec map[string]string) ([]byte, []byte, string, error) {
	keyID := p.DefaultKeyID
	if keyIDOverride != "" {
		keyID = keyIDOverride
	}
	if keyID == "" {
		return nil, nil, "", ErrInvalidConfig
	}
	var resp struct {
		KeyID          string `json:"KeyId"`
		Plaintext      string `json:"Plaintext"`
		CiphertextBlob string `json:"CiphertextBlob"`
	}
	err := p.callKMS(ctx, "TrentService.GenerateDataKey", map[string]any{
		"KeyId":             keyID,
		"KeySpec":           "AES_256",
		"EncryptionContext": ec,
	}, &resp)
	if err != nil {
		return nil, nil, "", err
	}
	plain, err := base64.StdEncoding.DecodeString(resp.Plaintext)
	if err != nil || len(plain) != dekBytes {
		return nil, nil, "", ErrRefused
	}
	wrapped, err := base64.StdEncoding.DecodeString(resp.CiphertextBlob)
	if err != nil || len(wrapped) == 0 {
		clear(plain)
		return nil, nil, "", ErrRefused
	}
	usedKey := resp.KeyID
	if usedKey == "" {
		usedKey = keyID
	}
	if keyIDOverride == "" && strings.HasPrefix(resp.KeyID, "arn:") {
		p.resolvedMu.Lock()
		p.resolvedDefaultARN = resp.KeyID
		p.resolvedMu.Unlock()
	}
	return plain, wrapped, usedKey, nil
}

func (p *AWSKMSProvider) DecryptDataKey(ctx context.Context, keyID string, wrappedDEK []byte, ec map[string]string) ([]byte, bool, error) {
	var resp struct {
		KeyID     string `json:"KeyId"`
		Plaintext string `json:"Plaintext"`
	}
	req := map[string]any{
		"CiphertextBlob":    base64.StdEncoding.EncodeToString(wrappedDEK),
		"EncryptionContext": ec,
	}
	if keyID != "" {
		req["KeyId"] = keyID
	}
	if err := p.callKMS(ctx, "TrentService.Decrypt", req, &resp); err != nil {
		return nil, false, err
	}
	plain, err := base64.StdEncoding.DecodeString(resp.Plaintext)
	if err != nil || len(plain) != dekBytes {
		return nil, false, ErrRefused
	}
	// Avoid false-positive stale flags when DefaultKeyID is an alias ("alias/...")
	// or bare UUID while KMS returns the full Key ARN in resp.KeyID.
	stale := false
	if resp.KeyID != "" {
		if strings.HasPrefix(p.DefaultKeyID, "arn:") {
			stale = resp.KeyID != p.DefaultKeyID && keyID != p.DefaultKeyID
		} else {
			p.resolvedMu.RLock()
			resolved := p.resolvedDefaultARN
			p.resolvedMu.RUnlock()
			if resolved != "" {
				stale = resp.KeyID != resolved
			} else if p.DefaultKeyID != "" && !strings.HasPrefix(p.DefaultKeyID, "alias/") && !strings.HasSuffix(resp.KeyID, "/"+p.DefaultKeyID) && resp.KeyID != p.DefaultKeyID {
				stale = true
			}
		}
	}
	return plain, stale, nil
}
