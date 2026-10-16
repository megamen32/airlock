package adkchat

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/airlockrun/goai/message"
	"github.com/airlockrun/goai/middleware"
	"github.com/airlockrun/goai/stream"
)

// Only the MiniMax M-series on OpenAI-compatible routes embeds reasoning as
// <think> content. Do not interpret arbitrary literal tags for other models or
// native providers, whose typed reasoning already crosses the prepared model.
func inlineMiniMaxReasoning(m stream.Model) bool {
	switch m.Provider() {
	case "openai-compatible", "openrouter":
	default:
		return false
	}
	id := strings.ToLower(strings.TrimPrefix(m.ID(), "minimax/"))
	return id == "minimax-m2" || strings.HasPrefix(id, "minimax-m2.") || strings.HasPrefix(id, "minimax-m2-") ||
		id == "minimax-m3" || strings.HasPrefix(id, "minimax-m3.") || strings.HasPrefix(id, "minimax-m3-")
}

// Reuse the pinned SDK's incremental tag parser. The local shell preserves
// Airlock's metadata rejection and the MiniMax follow-up wire history contract.
// No provider client, credential, retry, model selection or API flag changes.
type miniMaxReasoning struct {
	middleware.ExtractReasoningMiddleware
}

func (m *miniMaxReasoning) TransformOptions(opts *stream.CallOptions) *stream.CallOptions {
	copied := *opts
	copied.Messages = slices.Clone(opts.Messages)
	for i := range copied.Messages {
		msg := &copied.Messages[i]
		if msg.Role != message.RoleAssistant {
			continue
		}
		msg.Content.Parts = slices.Clone(msg.Content.Parts)
		for j, part := range msg.Content.Parts {
			if reasoning, ok := part.(message.ReasoningPart); ok {
				// openaicompat drops ReasoningPart. Restore its documented tagged wire
				// form only in this request copy; persisted/ADK history remains typed.
				msg.Content.Parts[j] = message.TextPart{Text: "<think>" + reasoning.Text + "</think>"}
			}
		}
	}
	return &copied
}

func (m *miniMaxReasoning) WrapStream(ctx context.Context, opts *stream.CallOptions, doStream middleware.StreamFunc) (<-chan stream.Event, error) {
	return m.ExtractReasoningMiddleware.WrapStream(ctx, opts, func(ctx context.Context, opts *stream.CallOptions) (<-chan stream.Event, error) {
		inner, err := doStream(ctx, opts)
		if err != nil {
			return nil, err
		}
		if inner == nil {
			return nil, errors.New("adkchat: model returned nil stream")
		}
		out := make(chan stream.Event)
		go func() {
			defer close(out)
			forward := true
			textOpen := false
			for ev := range inner {
				// Drain after cancellation/error so the prepared model can settle usage.
				if !forward {
					continue
				}
				ev, err := extractionEvent(ev)
				if err == nil {
					switch ev.Data.(type) {
					case stream.TextStartEvent:
						if textOpen {
							err = errors.New("adkchat: nested text block before reasoning extraction")
						}
						textOpen = true
					case stream.TextDeltaEvent, stream.TextEndEvent:
						if !textOpen {
							err = errors.New("adkchat: text event outside extraction block")
						}
						if _, end := ev.Data.(stream.TextEndEvent); end {
							textOpen = false
						}
					case stream.FinishStepEvent, stream.FinishEvent:
						if textOpen {
							err = errors.New("adkchat: unfinished text block before model finish")
						}
					}
				}
				if err != nil {
					ev = stream.Event{Type: stream.EventError, Data: stream.ErrorEvent{Error: err}}
					forward = false
				}
				select {
				case out <- ev:
				case <-ctx.Done():
					forward = false
				}
			}
		}()
		return out, nil
	})
}

// The SDK regenerates text deltas and can suppress empty text boundaries. Check
// their metadata and transport types BEFORE extraction, so neither is erased.
func extractionEvent(ev stream.Event) (stream.Event, error) {
	if err := lifecycleEventKind(ev); err != nil {
		return ev, err
	}
	var expected stream.EventType
	var metadata map[string]any
	switch v := ev.Data.(type) {
	case stream.TextStartEvent:
		expected, metadata = stream.EventTextStart, v.ProviderMetadata
	case stream.TextDeltaEvent:
		expected, metadata = stream.EventTextDelta, v.ProviderMetadata
	case stream.TextEndEvent:
		expected, metadata = stream.EventTextEnd, v.ProviderMetadata
	}
	if len(metadata) != 0 {
		return ev, unsupportedMetadata()
	}
	if expected != "" {
		if ev.Type != "" && ev.Type != expected {
			return ev, errors.New("adkchat: text event type does not match payload")
		}
		ev.Type = expected
	} else if ev.Type == stream.EventTextStart || ev.Type == stream.EventTextDelta || ev.Type == stream.EventTextEnd {
		return ev, errors.New("adkchat: text event missing typed payload")
	}
	return ev, nil
}
