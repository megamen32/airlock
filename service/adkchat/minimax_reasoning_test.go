package adkchat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/airlockrun/goai/message"
	"github.com/airlockrun/goai/provider/openaicompat"
	"github.com/airlockrun/goai/stream"
	history "github.com/airlockrun/sol/session"
)

// Focused integration, expected 1s/max10s after compile. Real pinned SSE parser
// and ADK runner, in-memory HTTP transport; no credentials or provider requests.
func minimaxFixture(modelID string, bodies ...string) (stream.Model, *fixtureTransport) {
	transport := &fixtureTransport{bodies: bodies}
	p := openaicompat.New(openaicompat.Options{ProviderID: "openai-compatible", BaseURL: "https://fixture.invalid/v1", HTTPClient: &http.Client{Transport: transport}})
	return p.Model(modelID), transport
}
func contentDelta(text string) string {
	raw, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"content": text}}}})
	return "data: " + string(raw) + "\n\n"
}
func TestADKMiniMaxSplitThinkToolAndFinal(t *testing.T) {
	first := contentDelta("<thi") + contentDelta("nk>private tool reasoning</th") + contentDelta("ink>") + sseResponse(`{"tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"adk_echo","arguments":"{\"text\":\"84\"}"}}]}`, "tool_calls")
	second := contentDelta("<think>") + contentDelta("private final reasoning</thi") + sseResponse(`{"content":"nk>84"}`, "stop")
	in, store, broker, sink := input(textModel("unused"))
	model, transport := minimaxFixture("MiniMax-M3", first, second)
	in.Model = model
	result, err := Run(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalText != "84" || sink.text != "84" {
		t.Fatalf("reasoning leaked to native transcript: result=%q sink=%q", result.TotalText, sink.text)
	}
	if len(broker.calls) != 1 || string(broker.calls[0].Input) != `{"text":"84"}` || len(store.messages) != 4 || len(transport.requests) != 2 {
		t.Fatal("tool-only first turn or chronology lost")
	}
	var thoughts []string
	for _, msg := range history.MessagesToGoAI(store.messages) {
		for _, part := range msg.Content.Parts {
			if p, ok := part.(message.ReasoningPart); ok {
				thoughts = append(thoughts, p.Text)
			}
		}
	}
	if strings.Join(thoughts, "|") != "private tool reasoning|private final reasoning" {
		t.Fatalf("typed reasoning history lost: %q", thoughts)
	}
	var followup struct {
		Messages []struct {
			Role      string            `json:"role"`
			Content   string            `json:"content"`
			ToolCalls []json.RawMessage `json:"tool_calls"`
		}
	}
	if err := json.Unmarshal(transport.requests[1], &followup); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, msg := range followup.Messages {
		if msg.Role == "assistant" && len(msg.ToolCalls) == 1 && msg.Content == "<think>private tool reasoning</think>" {
			found = true
		}
	}
	if !found {
		t.Fatal("MiniMax provider history omitted its reasoning/tool-call turn")
	}
	if result.Usage.InputTotal() != 46 || result.Usage.OutputTotal() != 14 {
		t.Fatalf("usage not once per model call: %+v", result.Usage)
	}
}
func TestADKMiniMaxThinkBoundariesAndOtherModels(t *testing.T) {
	for _, tc := range []struct {
		name, id, text, want string
		bad                  bool
	}{
		{"empty block", "MiniMax-M3", "<think></think>answer", "answer", false},
		{"partial opening at EOF", "MiniMax-M3", "answer <thi", "answer <thi", false},
		{"partial closing stays reasoning", "MiniMax-M3", "<think>secret</thi", "", true},
		{"unclosed thought has no answer", "MiniMax-M3", "<think>secret", "", true},
		{"literal other model", "ordinary-model", "Example: `<think>literal code</think>`", "Example: `<think>literal code</think>`", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, _, _, sink := input(textModel("unused"))
			in.Model, _ = minimaxFixture(tc.id, sseResponse(stringContent(tc.text), "stop"))
			_, err := Run(t.Context(), in)
			if tc.bad {
				if err == nil || sink.text != "" {
					t.Fatal("incomplete reasoning became visible answer")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if sink.text != tc.want {
				t.Fatalf("text=%q want=%q", sink.text, tc.want)
			}
		})
	}
}
func stringContent(text string) string {
	raw, _ := json.Marshal(map[string]string{"content": text})
	return string(raw)
}

// Explicit identity wrapper exercises the same prepared-model policy as
// runtimeModel; the underlying fixture still supplies real streams.
type modelIdentity struct {
	stream.Model
	id, provider string
}

func (m modelIdentity) ID() string       { return m.id }
func (m modelIdentity) Provider() string { return m.provider }

func TestADKMiniMaxPolicyLeavesNativeAndUnrelatedLiteralText(t *testing.T) {
	for _, tc := range []struct{ provider, id string }{
		{"openai-compatible", "ordinary-model"}, {"anthropic", "MiniMax-M3"}, {"google", "MiniMax-M3"}, {"openai-compatible", "MiniMax-Music"},
	} {
		t.Run(tc.provider+"/"+tc.id, func(t *testing.T) {
			literal := "```xml\n<think>literal example</think>\n```"
			in, _, _, sink := input(textModel(literal))
			in.Model = modelIdentity{Model: in.Model, id: tc.id, provider: tc.provider}
			if _, err := Run(t.Context(), in); err != nil {
				t.Fatal(err)
			}
			if sink.text != literal {
				t.Fatal("unrelated literal text changed")
			}
		})
	}
	for _, id := range []string{"MiniMax-M2.7", "MiniMax-M3", "minimax/MiniMax-M3"} {
		in, _, _, sink := input(textModel("unused"))
		raw, _ := minimaxFixture(id, sseResponse(`{"content":"<think>secret</think>answer"}`, "stop"))
		in.Model = modelIdentity{Model: raw, id: id, provider: "openrouter"}
		if _, err := Run(t.Context(), in); err != nil {
			t.Fatal(err)
		}
		if sink.text != "answer" {
			t.Fatal("qualified MiniMax route not extracted")
		}
	}
}
func TestADKMiniMaxMetadataLifecycleAndEOFErrors(t *testing.T) {
	metadata := map[string]any{"signature": "must-not-be-erased"}
	finish := done(stream.FinishReasonStop)
	for name, data := range map[string][]stream.EventData{
		"text start metadata":         {stream.TextStartEvent{ProviderMetadata: metadata}, stream.TextDeltaEvent{Text: "<think></think>answer"}, stream.TextEndEvent{}, finish},
		"text delta metadata":         {stream.TextStartEvent{}, stream.TextDeltaEvent{Text: "<think>secret</think>answer", ProviderMetadata: metadata}, stream.TextEndEvent{}, finish},
		"text end metadata":           {stream.TextStartEvent{}, stream.TextDeltaEvent{Text: "<think></think>"}, stream.TextEndEvent{ProviderMetadata: metadata}, finish},
		"reasoning metadata":          {stream.ReasoningDeltaEvent{Text: "secret", ProviderMetadata: metadata}, finish},
		"summary mismatch":            {stream.StartStepEvent{}, stream.TextStartEvent{}, stream.TextDeltaEvent{Text: "<think>secret</think>answer"}, stream.TextEndEvent{}, stream.FinishStepEvent{FinishReason: stream.FinishReasonStop, Usage: stream.UsageFrom(1, 2)}, finish},
		"missing terminal":            {stream.StartStepEvent{}, stream.TextStartEvent{}, stream.TextDeltaEvent{Text: "<think>secret</thi"}},
		"unclosed text before finish": {stream.StartStepEvent{}, stream.TextStartEvent{}, stream.TextDeltaEvent{Text: "answer <thi"}, stream.FinishStepEvent{FinishReason: finish.FinishReason, Usage: finish.Usage}, finish},
	} {
		t.Run(name, func(t *testing.T) {
			raw := lifecycleModel(data...)
			in, store, broker, sink := input(raw)
			in.Model = modelIdentity{Model: raw, id: "MiniMax-M3", provider: "openai-compatible"}
			if _, err := Run(t.Context(), in); err == nil {
				t.Fatal("metadata/lifecycle failure erased by extraction")
			}
			if sink.text != "" || len(store.messages) != 1 || len(broker.calls) != 0 {
				t.Fatal("invalid stream escaped buffering")
			}
		})
	}
	for _, body := range []string{contentDelta("<think>secret</thi"), "data: {invalid-json}\n\n"} {
		in, store, broker, sink := input(textModel("unused"))
		in.Model, _ = minimaxFixture("MiniMax-M3", body)
		if _, err := Run(t.Context(), in); err == nil {
			t.Fatal("bad SSE stream accepted after extraction")
		}
		if sink.text != "" || len(store.messages) != 1 || len(broker.calls) != 0 {
			t.Fatal("bad SSE leaked output")
		}
	}
	// Mismatched transport discriminators must never reach the SDK's assertion.
	raw := &fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
		ch := make(chan stream.Event, 1)
		ch <- stream.Event{Type: stream.EventTextDelta, Data: stream.StartStepEvent{}}
		close(ch)
		return ch, nil
	}}
	in, _, _, _ := input(raw)
	in.Model = modelIdentity{Model: raw, id: "MiniMax-M3", provider: "openai-compatible"}
	if _, err := Run(t.Context(), in); err == nil {
		t.Fatal("type mismatch accepted")
	}
}
func TestADKMiniMaxCancellationDrainsExtraction(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	drained := make(chan struct{})
	raw := &fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
		ch := make(chan stream.Event)
		go func() {
			defer close(ch)
			defer close(drained)
			ch <- stream.Event{Type: stream.EventTextStart, Data: stream.TextStartEvent{}}
			ch <- stream.Event{Type: stream.EventTextDelta, Data: stream.TextDeltaEvent{Text: "<think>"}}
			for i := range 128 {
				if i == 64 {
					cancel()
				}
				ch <- stream.Event{Type: stream.EventTextDelta, Data: stream.TextDeltaEvent{Text: "private reasoning "}}
			}
		}()
		return ch, nil
	}}
	in, store, broker, sink := input(raw)
	in.Model = modelIdentity{Model: raw, id: "MiniMax-M3", provider: "openai-compatible"}
	_, err := Run(ctx, in)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation cause lost: %v", err)
	}
	select {
	case <-drained:
	default:
		t.Fatal("cancelled extraction left provider producer blocked")
	}
	if sink.text != "" || len(broker.calls) != 0 || len(store.messages) != 1 {
		t.Fatal("cancelled thought leaked")
	}
}
