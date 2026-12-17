package product

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaignpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/captureattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/surfacecapture"
	automation "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releaseautomation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releasenotes"
)

// AutomationRenderRequest asks the web renderer to fill design templates
// with a product capture and render them into a campaign. Renders are
// idempotent per campaign, node, and template, so a retry reuses them.
type AutomationRenderRequest struct {
	OrganizationID string   `json:"organizationId"`
	CampaignID     string   `json:"campaignId"`
	RunID          string   `json:"runId"`
	NodeID         string   `json:"nodeId"`
	BrandKitID     string   `json:"brandKitId,omitempty"`
	CaptureAssetID string   `json:"captureAssetId"`
	Headline       string   `json:"headline"`
	Subheadline    string   `json:"subheadline,omitempty"`
	TemplateIDs    []string `json:"templateIds"`
	// Part numbers each capture a node renders; 0 is the node's first and only
	// capture before release matching, so its designs keep their names.
	Part int `json:"part,omitempty"`
	// Focus is the captured marker's normalized bounding box (0-1 viewport fractions).
	Focus map[string]float64 `json:"focus,omitempty"`
	// ClickPoint is the final navigation click's normalized (0..1) x/y point.
	ClickPoint map[string]float64 `json:"clickPoint,omitempty"`
	// BaselineAssetID optionally names the previous surface capture asset for before/after layouts.
	BaselineAssetID string `json:"baselineAssetId,omitempty"`
}

// AutomationRender is one rendered creative.
type AutomationRender struct {
	TemplateID string `json:"templateId"`
	DesignID   string `json:"designId"`
	AssetID    string `json:"assetId"`
}

// AutomationRenderer renders campaign creatives; the web app owns the design
// templates, brand styling, and the headless renderer.
type AutomationRenderer interface {
	Render(ctx context.Context, request AutomationRenderRequest) ([]AutomationRender, error)
}

// WithAutomationRenderer enables the render_creatives action on this worker.
func (c *Configuration) WithAutomationRenderer(renderer AutomationRenderer) *Configuration {
	c.automationRenderer = renderer
	return c
}

// HTTPAutomationRenderer calls the web's internal render endpoint with an
// HMAC over the timestamp and exact body; the web rejects stale signatures.
type HTTPAutomationRenderer struct {
	URL string
	// CanvasURL is the canvas builder beside the renderer.
	CanvasURL string
	Key       []byte
	HTTP      *http.Client
}

// AutomationRendererFromEnvironment reads PLATFORM_WORKFLOW_RENDER_URL (the
// web app's base URL as the worker reaches it) and PLATFORM_WORKFLOW_RENDER_KEY.
// Without both the worker does not advertise rendering.
func AutomationRendererFromEnvironment() *HTTPAutomationRenderer {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("PLATFORM_WORKFLOW_RENDER_URL")), "/")
	key := strings.TrimSpace(os.Getenv("PLATFORM_WORKFLOW_RENDER_KEY"))
	if base == "" || len(key) < 32 {
		return nil
	}
	return &HTTPAutomationRenderer{URL: base + "/api/internal/workflow-renders", CanvasURL: base + "/api/internal/workflow-canvases",
		Key: []byte(key), HTTP: &http.Client{Timeout: 4 * time.Minute}}
}

// ErrRendererRefused is a render request the web rejected as invalid; retrying cannot help.
var ErrRendererRefused = errors.New("the renderer refused the request")

// SignWorkflowRender is the signature header value for a render request body.
func SignWorkflowRender(key, body []byte, at time.Time) string {
	stamp := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	return "t=" + stamp + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

func (r *HTTPAutomationRenderer) Render(ctx context.Context, request AutomationRenderRequest) ([]AutomationRender, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("x-shots-signature", SignWorkflowRender(r.Key, body, time.Now()))
	response, err := r.HTTP.Do(httpRequest)
	if err != nil {
		return nil, errors.New("the renderer is unreachable")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 400 && response.StatusCode < 500 && response.StatusCode != http.StatusTooManyRequests {
		return nil, ErrRendererRefused
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the renderer returned %d", response.StatusCode)
	}
	var result struct {
		Renders []AutomationRender `json:"renders"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return result.Renders, nil
}

// automationRenderCreatives renders the action's templates with the chosen
// surface's current product capture into the run's campaign. The renderer
// reuses designs and renders it already made for this node, so retries and
// lost acknowledgements never duplicate creatives.
func (c *Configuration) automationRenderCreatives(ctx context.Context, org, runID, nodeID string, event *ent.ReleaseSourceEvent, input automation.Outputs, action *automation.Action) (automation.Outputs, error) {
	if c.automationRenderer == nil {
		return automation.Outputs{}, ErrAutomationRendererUnavailable
	}
	if input.CampaignID == "" {
		return automation.Outputs{}, ErrInvalidInput
	}
	if err := c.requireWorkspaceFeature(ctx, org, "campaign:workflow"); err != nil {
		return automation.Outputs{}, err
	}
	// Captures taken earlier in this run win, with no fallback to the latest
	// image; a graph without one keeps the meaning it was activated with.
	captures := input.CaptureAssetIDs
	if len(captures) == 0 && input.CaptureAssetID != "" {
		captures = []string{input.CaptureAssetID}
	}
	if len(captures) == 0 {
		captureAssetID, err := c.currentCapture(ctx, org, action.SurfaceID)
		if err != nil {
			return automation.Outputs{}, err
		}
		captures = []string{captureAssetID}
	}
	headline, err := c.automationHeadline(ctx, org, event, input)
	if err != nil {
		return automation.Outputs{}, err
	}
	subheadline, _, _ := strings.Cut(releasenotes.Clean(event.Snapshot.Notes, 400), "\n")
	outputs := input
	outputs.CreditsCharged = 0
	outputs.DesignIDs, outputs.RenderedAssetIDs = []string{}, []string{}
	renderContexts := c.batchCaptureRenderContext(ctx, org, captures)
	// One capture fills every template; several each fill one, in turn, so
	// every captured change gets its own creative and its own headline.
	for part, captureAssetID := range captures {
		templates := action.TemplateIDs
		if len(captures) > 1 {
			templates = []string{action.TemplateIDs[part%len(action.TemplateIDs)]}
		}
		title := headline
		if part < len(input.CaptureFeatures) && input.CaptureFeatures[part] != "" {
			// The change came from release notes: a prohibited term keeps the usual headline.
			err := requireAllowedCopy(ctx, c.client, org, nil, input.CaptureFeatures[part])
			var prohibited *ProhibitedTermsError
			switch {
			case err == nil:
				title = input.CaptureFeatures[part]
			case !errors.As(err, &prohibited):
				return automation.Outputs{}, err
			}
		}
		rc := renderContexts[captureAssetID]
		renders, err := c.automationRenderer.Render(ctx, AutomationRenderRequest{
			OrganizationID: org, CampaignID: input.CampaignID, RunID: runID, NodeID: nodeID,
			BrandKitID: input.BrandKitID, CaptureAssetID: captureAssetID,
			Headline: releasenotes.Clean(title, 60), Subheadline: releasenotes.Clean(subheadline, 100),
			TemplateIDs: templates, Part: part, Focus: rc.focus, ClickPoint: rc.clickPoint, BaselineAssetID: rc.baselineAssetID,
		})
		if errors.Is(err, ErrRendererRefused) {
			return automation.Outputs{}, ErrInvalidInput
		}
		if err != nil {
			return automation.Outputs{}, err
		}
		if len(renders) != len(templates) {
			return automation.Outputs{}, errors.New("the renderer returned an incomplete result")
		}
		for _, render := range renders {
			outputs.DesignIDs = append(outputs.DesignIDs, render.DesignID)
			outputs.RenderedAssetIDs = append(outputs.RenderedAssetIDs, render.AssetID)
		}
	}
	return outputs, nil
}

// automationHeadline is the first sentence of the campaign's first post: the
// release title, until generated copy or a person rewrites it.
func (c *Configuration) automationHeadline(ctx context.Context, org string, event *ent.ReleaseSourceEvent, input automation.Outputs) (string, error) {
	headline := strings.TrimSpace(event.Snapshot.Title)
	if len(input.PostIDs) == 0 {
		return headline, nil
	}
	post, err := c.client.CampaignPost.Query().Where(campaignpost.ID(input.PostIDs[0]), campaignpost.OrganizationID(org)).Only(ctx)
	if ent.IsNotFound(err) {
		return headline, nil
	}
	if err != nil {
		return "", err
	}
	if first := firstSentence(post.Copy); first != "" {
		headline = first
	}
	return headline, nil
}

// firstSentence is a copy's first line, cut after its first sentence.
func firstSentence(copy string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(copy), "\n")
	for i, r := range line {
		if (r == '.' || r == '!' || r == '?') && i+1 < len(line) && line[i+1] == ' ' {
			return strings.TrimSpace(line[:i+1])
		}
	}
	return strings.TrimSpace(line)
}

// currentCapture is the newest current capture with an uploaded image, of one
// surface or of whichever surface was captured last.
func (c *Configuration) currentCapture(ctx context.Context, org, surfaceID string) (string, error) {
	query := c.client.SurfaceCapture.Query().Where(
		surfacecapture.OrganizationID(org),
		surfacecapture.SupersededAtIsNil(),
		func(s *entsql.Selector) {
			a := entsql.Table(asset.Table)
			s.Where(entsql.Exists(
				entsql.Select(a.C(asset.FieldID)).From(a).Where(entsql.And(
					entsql.ColumnsEQ(a.C(asset.FieldID), s.C(surfacecapture.FieldAssetID)),
					entsql.EQ(a.C(asset.FieldOrganizationID), org),
					entsql.EQ(a.C(asset.FieldStatus), string(asset.StatusUPLOADED)),
				)),
			))
		},
	)
	if surfaceID != "" {
		query.Where(surfacecapture.SurfaceID(surfaceID))
	}
	capture, err := query.Order(ent.Desc(surfacecapture.FieldCapturedAt), ent.Desc(surfacecapture.FieldID)).
		Select(surfacecapture.FieldAssetID).
		First(ctx)
	if ent.IsNotFound(err) {
		return "", ErrCaptureMissing
	}
	if err != nil {
		return "", err
	}
	return capture.AssetID, nil
}

type captureRenderCtx struct {
	focus           map[string]float64
	clickPoint      map[string]float64
	baselineAssetID string
}

func (c *Configuration) batchCaptureRenderContext(ctx context.Context, org string, assetIDs []string) map[string]captureRenderCtx {
	ids := make([]string, 0, len(assetIDs))
	for _, id := range assetIDs {
		if id != "" {
			ids = append(ids, id)
		}
	}
	ids = sortedUnique(ids)
	result := make(map[string]captureRenderCtx, len(ids))
	if len(ids) == 0 {
		return result
	}
	assets, err := c.client.Asset.Query().
		Where(asset.IDIn(ids...), asset.OrganizationID(org)).
		Select(asset.FieldID, asset.FieldCaptureID).
		All(ctx)
	if err == nil {
		captureIDs := make([]string, 0, len(assets))
		captureByAsset := make(map[string]string, len(assets))
		for _, row := range assets {
			if row.CaptureID != nil && *row.CaptureID != "" {
				captureIDs = append(captureIDs, *row.CaptureID)
				captureByAsset[row.ID] = *row.CaptureID
			}
		}
		if len(captureIDs) > 0 {
			attempts, aErr := c.client.CaptureAttempt.Query().
				Where(captureattempt.IDIn(sortedUnique(captureIDs)...), captureattempt.OrganizationID(org)).
				Select(captureattempt.FieldID, captureattempt.FieldAssetID, captureattempt.FieldFocusBox, captureattempt.FieldClickPoints).
				All(ctx)
			if aErr == nil {
				attemptByID := make(map[string]*ent.CaptureAttempt, len(attempts))
				for _, att := range attempts {
					attemptByID[att.ID] = att
				}
				for aid, cid := range captureByAsset {
					att := attemptByID[cid]
					if att == nil || att.AssetID == nil || *att.AssetID != aid {
						continue
					}
					rc := result[aid]
					if len(att.FocusBox) > 0 {
						rc.focus = att.FocusBox
					}
					if n := len(att.ClickPoints); n > 0 {
						last := att.ClickPoints[n-1]
						if x, hasX := last["x"]; hasX {
							if y, hasY := last["y"]; hasY {
								pt := map[string]float64{"x": x, "y": y}
								if idx, hasIdx := last["stepIndex"]; hasIdx && idx >= 0 {
									pt["stepNumber"] = idx + 1
								} else if num, hasNum := last["stepNumber"]; hasNum && num >= 1 {
									pt["stepNumber"] = num
								}
								rc.clickPoint = pt
							}
						}
					}
					result[aid] = rc
				}
			}
		}
	}
	_ = c.client.PlatformQuery(ctx, `SELECT DISTINCT ON (sc."assetId") sc."assetId", prev."assetId"
		FROM surface_capture sc
		JOIN surface_capture prev
		  ON prev.id = sc."baselineCaptureId" AND prev."organizationId" = sc."organizationId"
		WHERE sc."organizationId" = $1
		  AND sc."assetId" = ANY($2::text[])
		  AND sc."baselineCaptureId" IS NOT NULL
		  AND prev."assetId" <> ''
		  AND prev."assetId" <> sc."assetId"
		ORDER BY sc."assetId", sc.id ASC`, []any{org, ids}, func(row entsql.ColumnScanner) error {
		var aid, baseID string
		if err := row.Scan(&aid, &baseID); err != nil {
			return err
		}
		rc := result[aid]
		rc.baselineAssetID = baseID
		result[aid] = rc
		return nil
	})
	return result
}

// captureRenderContext loads the persisted marker bounding box, final click point,
// and optional previous surface capture baseline asset ID for Studio rendering.
func (c *Configuration) captureRenderContext(ctx context.Context, org, assetID string) (map[string]float64, map[string]float64, string) {
	if assetID == "" {
		return nil, nil, ""
	}
	rc := c.batchCaptureRenderContext(ctx, org, []string{assetID})[assetID]
	return rc.focus, rc.clickPoint, rc.baselineAssetID
}

// ErrAutomationRendererUnavailable is retryable: another worker may render.
var ErrAutomationRendererUnavailable = errors.New("no renderer is configured on this worker")

// ErrCaptureMissing means no product surface has a current capture to show.
var ErrCaptureMissing = errors.New("no current product capture")
