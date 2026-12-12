// Package privaterunner defines the secret-free Temporal activity contract
// exchanged between the Shots control plane and customer-hosted outbound-only
// VPC shots-runner workers.
//
// Security invariant: credentials, session cookies, localStorage, IndexedDB,
// and decrypted access headers are NEVER placed in Task or Result — they never
// enter Temporal workflow history or cross the public control-plane boundary.
package privaterunner

import "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"

// ActivityName is registered by cmd/shots-runner on each runner's dedicated
// per-organization Temporal task queue (platform-capture-private:<org>:<id>).
const ActivityName = "platform-capture-private-run-v1"

// Task is the secret-free capture payload dispatched to a customer VPC runner.
type Task struct {
	ConnectionID     string                 `json:"connectionId,omitempty"`
	ReleaseChange    string                 `json:"releaseChange,omitempty"`
	CachedSteps      []browser.CompiledStep `json:"cachedSteps,omitempty"`
	JobID            string                 `json:"jobId"`
	AttemptID        string                 `json:"attemptId"`
	TargetOrigin     string                 `json:"targetOrigin"`
	ProtectedPath    string                 `json:"protectedPath"`
	ExpectedAccount  string                 `json:"expectedAccount"`
	IdentitySelector string                 `json:"identitySelector,omitempty"`
	Recipe           browser.Recipe         `json:"recipe"`
	ApprovedHosts    []string               `json:"approvedHosts"`
	ExpectedRevision string                 `json:"expectedRevision,omitempty"`
	// UploadURL is a short-lived, write-once presigned PUT URL for uploading the
	// captured PNG directly from the VPC runner to Shots object storage.
	UploadURL         string `json:"uploadUrl"`
	UploadContentType string `json:"uploadContentType"`
}

// Result reports sanitized capture telemetry from the VPC runner after uploading
// the PNG to UploadURL. Zero raw secrets, credentials, or raw page text are
// returned; PII scanning runs locally inside shots-runner and emits category
// labels only.
type Result struct {
	CompiledSteps    []browser.CompiledStep `json:"compiledSteps,omitempty"`
	CacheHit         bool                   `json:"cacheHit,omitempty"`
	Uploaded         bool                   `json:"uploaded"`
	AssetBytes       int                    `json:"assetBytes"`
	SourcePath       string                 `json:"sourcePath,omitempty"`
	ObservedRevision string                 `json:"observedRevision,omitempty"`
	Focus            *browser.Focus         `json:"focus,omitempty"`
	ClickPoints      []browser.ClickPoint   `json:"clickPoints,omitempty"`
	BrokenImages     int                    `json:"brokenImages"`
	HTTPErrors       int                    `json:"httpErrors"`
	RefusedRequests  int                    `json:"refusedRequests"`
	PIIFindings      []string               `json:"piiFindings,omitempty"`
	FailureStage     string                 `json:"failureStage,omitempty"`
	FailureCode      string                 `json:"failureCode,omitempty"`
}
