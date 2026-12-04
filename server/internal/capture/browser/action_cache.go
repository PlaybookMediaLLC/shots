package browser

import (
	"context"
	"encoding/json"
	"strings"
)

// CompiledStep captures one deterministic semantic navigation action recorded
// during an AI capture run so subsequent runs replay at zero LLM token cost,
// falling back to single-step AI healing only if the UI changed.
type CompiledStep struct {
	Kind        string `json:"kind"` // link, tab, button, fill, scroll
	Role        string `json:"role,omitempty"`
	Name        string `json:"name,omitempty"`
	TestID      string `json:"testId,omitempty"`
	Selector    string `json:"selector,omitempty"`
	Path        string `json:"path,omitempty"`
	SearchValue string `json:"searchValue,omitempty"`
}

// ClickPoint records normalized (0..1) viewport coordinates of an executed UI
// interaction so the creative studio can place cursor rings, step badges, or
// zoom callouts automatically.
type ClickPoint struct {
	StepIndex int     `json:"stepIndex"`
	Kind      string  `json:"kind"`
	Label     string  `json:"label,omitempty"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
}

// normalizeCompiledSteps returns a defensive copy limited to MaxNavigationSteps.
func normalizeCompiledSteps(steps []CompiledStep) []CompiledStep {
	if len(steps) == 0 {
		return nil
	}
	limit := min(len(steps), MaxNavigationSteps)
	out := make([]CompiledStep, 0, limit)
	for _, st := range steps[:limit] {
		switch st.Kind {
		case "link", "tab", "button", "fill", "scroll":
			out = append(out, st)
		}
	}
	return out
}

// measureClickPoint returns normalized viewport center coordinates for selector.
func (s *scope) measureClickPoint(ctx context.Context, stepIdx int, kind, label, selector string) *ClickPoint {
	if selector == "" {
		return nil
	}
	res, err := s.page.Context(ctx).Eval(`(selector) => {
		const e = document.querySelector(selector);
		if (!e) return null;
		const r = e.getBoundingClientRect();
		if (r.width <= 0 || r.height <= 0 || innerWidth <= 0 || innerHeight <= 0) return null;
		const x = Math.max(0, Math.min(1, (r.left + r.width / 2) / innerWidth));
		const y = Math.max(0, Math.min(1, (r.top + r.height / 2) / innerHeight));
		return JSON.stringify({x, y});
	}`, selector)
	if err != nil || res.Value.Nil() || res.Value.Str() == "" {
		return nil
	}
	var pt struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	if json.Unmarshal([]byte(res.Value.Str()), &pt) != nil {
		return nil
	}
	return &ClickPoint{StepIndex: stepIdx, Kind: kind, Label: label, X: pt.X, Y: pt.Y}
}

// findMatchingControl resolves a cached semantic step against the currently
// observed safe navigation controls without invoking any LLM.
func findMatchingControl(step CompiledStep, controls []NavigationControl) (NavigationControl, bool) {
	wantLabel := strings.ToLower(strings.TrimSpace(step.Name))
	for _, c := range controls {
		if c.Kind != step.Kind {
			continue
		}
		if step.Kind == "link" && step.Path != "" && c.Path == step.Path {
			return c, true
		}
		if wantLabel != "" && strings.ToLower(strings.TrimSpace(c.Label)) == wantLabel {
			return c, true
		}
	}
	return NavigationControl{}, false
}

// replayCachedNavigation attempts deterministic zero-LLM replay of compiled
// steps. If all cached steps succeed and the destination markers are ready, it
// returns cacheHit=true without ever calling input.NextNavigation. If any step
// fails to match (e.g. a renamed button), it reports cacheHit=false so the caller
// can heal cleanly from the current screen via navigateFeature.
func (s *scope) replayCachedNavigation(ctx context.Context, input RunInput) (actions []NavigationAction, sequence []SequenceShot, clicks []ClickPoint, compiled []CompiledStep, hit bool) {
	steps := normalizeCompiledSteps(input.CachedSteps)
	if len(steps) == 0 {
		return nil, nil, nil, nil, false
	}
	maxIntermediate := max(0, input.Recipe.SequenceShots-1)
	recordFrame := func() {
		if len(sequence) >= maxIntermediate {
			return
		}
		if frame, err := s.captureMaskedSequenceFrame(ctx, input); err == nil && frame != nil {
			sequence = append(sequence, *frame)
		}
	}
	for idx, step := range steps {
		view, err := s.observeNavigation(ctx, input, false)
		if err != nil {
			return actions, sequence, clicks, compiled, false
		}
		switch step.Kind {
		case "scroll":
			if !view.CanScroll {
				return actions, sequence, clicks, compiled, false
			}
			recordFrame()
			scrolled, err := s.evalBool(ctx, `() => {
				const before = window.scrollY || 0;
				window.scrollBy({top: Math.max(200, Math.round(window.innerHeight * 0.7)), behavior: 'instant'});
				return (window.scrollY || 0) > before;
			}`)
			if err != nil || !scrolled {
				return actions, sequence, clicks, compiled, false
			}
			s.settle(ctx)
			actions = append(actions, NavigationAction{Kind: "scroll", Path: view.Path})
			compiled = append(compiled, step)
		case "link":
			ctrl, ok := findMatchingControl(step, view.Controls)
			if !ok || ctrl.Path == "" {
				return actions, sequence, clicks, compiled, false
			}
			recordFrame()
			if pt := s.measureClickPoint(ctx, idx, ctrl.Kind, ctrl.Label, ctrl.selector); pt != nil {
				clicks = append(clicks, *pt)
			}
			if err := s.navigate(ctx, input.Target, ctrl.Path, defaultStepTimeout); err != nil {
				return actions, sequence, clicks, compiled, false
			}
			if err := s.waitNavigation(ctx, input, view); err != nil {
				return actions, sequence, clicks, compiled, false
			}
			s.settle(ctx)
			actions = append(actions, NavigationAction{Kind: "link", Path: ctrl.Path})
			compiled = append(compiled, CompiledStep{Kind: "link", Name: ctrl.Label, Path: ctrl.Path})
		case "tab":
			ctrl, ok := findMatchingControl(step, view.Controls)
			if !ok {
				return actions, sequence, clicks, compiled, false
			}
			recordFrame()
			if pt := s.measureClickPoint(ctx, idx, ctrl.Kind, ctrl.Label, ctrl.selector); pt != nil {
				clicks = append(clicks, *pt)
			}
			if err := s.selectTab(ctx, Step{Selector: ctrl.selector}, view.Path, ctrl.Label); err != nil {
				return actions, sequence, clicks, compiled, false
			}
			if err := s.waitNavigation(ctx, input, view); err != nil {
				return actions, sequence, clicks, compiled, false
			}
			s.settle(ctx)
			actions = append(actions, NavigationAction{Kind: "tab", Path: view.Path})
			compiled = append(compiled, CompiledStep{Kind: "tab", Name: ctrl.Label})
		case "button":
			ctrl, ok := findMatchingControl(step, view.Controls)
			if !ok {
				return actions, sequence, clicks, compiled, false
			}
			recordFrame()
			if pt := s.measureClickPoint(ctx, idx, ctrl.Kind, ctrl.Label, ctrl.selector); pt != nil {
				clicks = append(clicks, *pt)
			}
			if err := s.pressButton(ctx, input, ctrl.selector, ctrl.Label); err != nil {
				return actions, sequence, clicks, compiled, false
			}
			if err := s.waitNavigation(ctx, input, view); err != nil {
				return actions, sequence, clicks, compiled, false
			}
			s.settle(ctx)
			actions = append(actions, NavigationAction{Kind: "button", Path: view.Path})
			compiled = append(compiled, CompiledStep{Kind: "button", Name: ctrl.Label})
		case "fill":
			if input.Recipe.Navigation == nil || !input.Recipe.Navigation.AllowSearchFill || len(input.Recipe.AllowedPostPaths) > 0 {
				return actions, sequence, clicks, compiled, false
			}
			ctrl, ok := findMatchingControl(step, view.Controls)
			if !ok {
				return actions, sequence, clicks, compiled, false
			}
			recordFrame()
			if pt := s.measureClickPoint(ctx, idx, ctrl.Kind, ctrl.Label, ctrl.selector); pt != nil {
				clicks = append(clicks, *pt)
			}
			if err := s.fillSearch(ctx, input, ctrl.selector, ctrl.Label, step.SearchValue); err != nil {
				return actions, sequence, clicks, compiled, false
			}
			if err := s.waitNavigation(ctx, input, view); err != nil {
				return actions, sequence, clicks, compiled, false
			}
			s.settle(ctx)
			actions = append(actions, NavigationAction{Kind: "fill", Path: view.Path})
			compiled = append(compiled, CompiledStep{Kind: "fill", Name: ctrl.Label, SearchValue: step.SearchValue})
		default:
			return actions, sequence, clicks, compiled, false
		}
	}
	finalView, err := s.observeNavigation(ctx, input, false)
	if err != nil || !finalView.Ready {
		return actions, sequence, clicks, compiled, false
	}
	actions = append(actions, NavigationAction{Kind: "frame", Path: finalView.Path})
	return actions, sequence, clicks, compiled, true
}
