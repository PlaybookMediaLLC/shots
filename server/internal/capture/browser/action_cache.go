package browser

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// CompiledStep captures one deterministic semantic navigation action recorded
// during an AI capture run so subsequent runs replay at zero LLM token cost,
// falling back to single-step AI healing only if the UI changed.
type CompiledStep struct {
	Kind     string `json:"kind"` // link, tab, button, fill, scroll, frame
	Role     string `json:"role,omitempty"`
	Name     string `json:"name,omitempty"`
	TestID   string `json:"testId,omitempty"`
	Selector string `json:"selector,omitempty"`
	Path     string `json:"path,omitempty"`
	// Destination binds the last action to a safe path and visible landmarks.
	// Never persist the heading or selected tab text as proof.
	// ControlHash is the only control identifier carried by a private task.
	ControlHash string `json:"controlHash,omitempty"`
	Destination string `json:"destination,omitempty"`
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
		case "frame":
			if len(steps) == 1 && st.Destination != "" {
				out = append(out, st)
			}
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
	kind := step.Kind
	if kind == "fill" {
		kind = "search"
	}
	label := strings.TrimSpace(step.Name)
	var match NavigationControl
	found := false
	for _, c := range controls {
		if c.Kind != kind {
			continue
		}
		if step.ControlHash != "" {
			if controlHash(c.Kind, c.Label, c.Path) != step.ControlHash {
				continue
			}
			if kind == "link" {
				return c, true
			}
			if found {
				return NavigationControl{}, false
			}
			match, found = c, true
			continue
		}
		if kind == "link" && step.Path != "" {
			if c.Path == step.Path {
				return c, true // links navigate to the validated URL, never click a selector
			}
			continue
		}
		if label != "" && strings.EqualFold(strings.TrimSpace(c.Label), label) {
			if found {
				return NavigationControl{}, false
			}
			match, found = c, true
		}
	}
	return match, found
}

func controlHash(kind, label, path string) string {
	key := strings.ToLower(strings.TrimSpace(label))
	if kind == "link" {
		key = path
	}
	sum := sha256.Sum256([]byte(kind + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

// PrivateRoute removes all page text and selectors before crossing a runner
// boundary. A search needs its original value, so that route stays local.
func PrivateRoute(steps []CompiledStep) []CompiledStep {
	if len(steps) == 0 || len(steps) > MaxNavigationSteps {
		return nil
	}
	out := make([]CompiledStep, len(steps))
	for i, step := range steps {
		out[i].Kind = step.Kind
		switch step.Kind {
		case "link", "tab", "button":
			hash := step.ControlHash
			if hash == "" {
				hash = controlHash(step.Kind, step.Name, step.Path)
			}
			if raw, err := hex.DecodeString(hash); err != nil || len(raw) != sha256.Size {
				return nil
			}
			out[i].ControlHash = hash
		case "frame":
			if len(steps) != 1 {
				return nil
			}
		case "scroll":
		default:
			return nil
		}
	}
	last := len(steps) - 1
	if raw, err := hex.DecodeString(steps[last].Destination); err != nil || len(raw) != sha256.Size {
		return nil
	}
	out[last].Destination = steps[last].Destination
	return out
}

func (view NavigationObservation) destination() string {
	heading := ""
	if len(view.Headings) != 0 {
		heading = view.Headings[0]
	}
	data, _ := json.Marshal([]any{view.Path, heading, view.Current})
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// replayChoice proposes only IDs from this observation. The same executor
// enforces permissions, limits, framing and postconditions for both sources.
func replayChoice(steps []CompiledStep, index int, view NavigationObservation) (NavigationChoice, bool) {
	none := -1
	if index == len(steps) || (len(steps) == 1 && steps[0].Kind == "frame") {
		want := steps[len(steps)-1].Destination
		return NavigationChoice{Action: "capture", ControlID: &none}, view.Ready && (want == "" || want == view.destination())
	}
	step := steps[index]
	if step.Kind == "scroll" {
		return NavigationChoice{Action: "scroll", ControlID: &none}, view.CanScroll
	}
	control, ok := findMatchingControl(step, view.Controls)
	if !ok {
		return NavigationChoice{}, false
	}
	if step.Kind == "fill" {
		value, valid := validSearchValue(step.SearchValue)
		return NavigationChoice{Action: "fill", ControlID: &control.ID, Value: value}, valid
	}
	return NavigationChoice{Action: "select", ControlID: &control.ID}, true
}
