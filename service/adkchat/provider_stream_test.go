package adkchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/airlockrun/goai/provider/openaicompat"
	"github.com/airlockrun/goai/stream"
	"github.com/airlockrun/sol"
)

// Focused integration, expected 1s/max10s after compile. Exercise the installed
// provider's real SSE parser, not a hand-built subset of stream.Event. The
// prepared runtimeModel.forwardEvents forwards these same typed events and
// meters only FinishEvent. This client has an in-memory transport: no sockets,
// provider credentials, runtime services, DB, or live model requests.
type fixtureTransport struct {
	bodies   []string
	requests []json.RawMessage
}

func (f *fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	n := len(f.requests)
	f.requests = append(f.requests, raw)
	if n >= len(f.bodies) {
		return nil, fmt.Errorf("unexpected extra provider call %d", n+1)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(f.bodies[n])), Request: req}, nil
}
func sseResponse(delta, reason string) string {
	return "data: {\"choices\":[{\"index\":0,\"delta\":" + delta + "}]}\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"" + reason + "\"}]}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":23,\"completion_tokens\":7,\"total_tokens\":30,\"prompt_tokens_details\":{\"cached_tokens\":5},\"completion_tokens_details\":{\"reasoning_tokens\":2}}}\n\n" +
		"data: [DONE]\n\n"
}
func providerFixture(bodies ...string) (stream.Model, *fixtureTransport) {
	transport := &fixtureTransport{bodies: bodies}
	provider := openaicompat.New(openaicompat.Options{ProviderID: "offline-fixture", BaseURL: "https://fixture.invalid/v1", HTTPClient: &http.Client{Transport: transport}})
	return provider.Model("platform-selected-model"), transport
}
func TestADKProviderStreamTextLifecycle(t *testing.T) {
	in, store, broker, sink := input(textModel("unused"))
	model, transport := providerFixture(sseResponse(`{"content":"provider answer"}`, "stop"))
	in.Model = model
	result, err := Run(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != sol.RunCompleted || result.TotalText != "provider answer" || sink.text != result.TotalText || len(store.messages) != 2 || len(broker.calls) != 0 {
		t.Fatalf("actual provider stream result: %+v", result)
	}
	if result.Usage.InputTotal() != 23 || result.Usage.OutputTotal() != 7 || len(transport.requests) != 1 {
		t.Fatalf("duplicated or missing terminal usage: %+v", result.Usage)
	}
	if result.Usage.InputTokens.CacheRead == nil || *result.Usage.InputTokens.CacheRead != 5 || result.Usage.OutputTokens.Reasoning == nil || *result.Usage.OutputTokens.Reasoning != 2 {
		t.Fatalf("usage breakdown lost: %+v", result.Usage)
	}
}
func TestADKProviderStreamToolLifecycle(t *testing.T) {
	in, store, broker, _ := input(textModel("unused"))
	model, transport := providerFixture(sseResponse(`{"tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"adk_echo","arguments":"{\"text\":\"hello\"}"}}]}`, "tool_calls"), sseResponse(`{"content":"tool result received"}`, "stop"))
	in.Model = model
	result, err := Run(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(broker.calls) != 1 || string(broker.calls[0].Input) != `{"text":"hello"}` || len(store.messages) != 4 || len(transport.requests) != 2 {
		t.Fatalf("tool chronology: calls=%+v history=%d requests=%d", broker.calls, len(store.messages), len(transport.requests))
	}
	if result.Usage.InputTotal() != 46 || result.Usage.OutputTotal() != 14 {
		t.Fatalf("usage counted per step and finish: %+v", result.Usage)
	}
	var followup struct {
		Messages []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(transport.requests[1], &followup); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, msg := range followup.Messages {
		if msg.Role == "tool" && msg.ToolCallID == "call-1" {
			found = true
		}
	}
	if !found {
		t.Fatal("ADK did not send broker result in actual provider follow-up")
	}
}

// Keep an explicit cancellation fixture at the prepared model boundary.
func lifecycleModel(data ...stream.EventData) *fakeModel {
	return &fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
		return events(data...), nil
	}}
}

func TestADKProviderStreamErrorsStayVisible(t *testing.T) {
	for name, body := range map[string]string{
		"truncated": "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"}}]}\n\n",
		"malformed": "data: {invalid-json}\n\n",
		"length":    sseResponse(`{"content":"partial"}`, "length"),
	} {
		t.Run(name, func(t *testing.T) {
			in, store, broker, sink := input(textModel("unused"))
			in.Model, _ = providerFixture(body)
			if _, err := Run(t.Context(), in); err == nil {
				t.Fatal("bad provider stream accepted")
			}
			if sink.text != "" || len(broker.calls) != 0 || len(store.messages) != 1 {
				t.Fatal("bad stream leaked a response or tool execution")
			}
		})
	}
}
func TestADKLifecycleValidationAndOnceOnlyUsage(t *testing.T) {
	text := stream.TextDeltaEvent{Text: "answer"}
	finish := done(stream.FinishReasonStop)
	step := stream.FinishStepEvent{FinishReason: finish.FinishReason, Usage: finish.Usage}
	providerErr := errors.New("fixture provider interrupted")
	cases := map[string][]stream.EventData{
		"missing terminal":          {stream.StartStepEvent{}, text, step},
		"missing finish-step":       {stream.StartStepEvent{}, text, finish},
		"finish-step without start": {text, step, finish},
		"duplicate start":           {stream.StartStepEvent{}, stream.StartStepEvent{}, text, step, finish},
		"late start":                {text, stream.StartStepEvent{}, step, finish},
		"content after step":        {stream.StartStepEvent{}, text, step, text, finish},
		"duplicate finish-step":     {stream.StartStepEvent{}, text, step, step, finish},
		"duplicate terminal":        {stream.StartStepEvent{}, text, step, finish, finish},
		"reason mismatch":           {stream.StartStepEvent{}, text, step, done(stream.FinishReasonLength)},
		"usage mismatch":            {stream.StartStepEvent{}, text, stream.FinishStepEvent{FinishReason: stream.FinishReasonStop, Usage: stream.UsageFrom(1, 1)}, finish},
		"metadata mismatch":         {stream.StartStepEvent{}, text, stream.FinishStepEvent{FinishReason: stream.FinishReasonStop, Usage: finish.Usage, ProviderMetadata: map[string]any{"unexpected": "value"}}, finish},
		"error after step":          {stream.StartStepEvent{}, text, step, stream.ErrorEvent{Error: providerErr}},
		"error after terminal":      {stream.StartStepEvent{}, text, step, finish, stream.ErrorEvent{Error: providerErr}},
		"unknown event":             {stream.StartStepEvent{}, stream.SourceEvent{}, step, finish},
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			in, store, broker, sink := input(lifecycleModel(data...))
			_, err := Run(t.Context(), in)
			if err == nil {
				t.Fatal("malformed lifecycle accepted")
			}
			if strings.HasPrefix(name, "error after") && !errors.Is(err, providerErr) {
				t.Fatalf("provider cause hidden: %v", err)
			}
			if len(broker.calls) != 0 || sink.text != "" || len(store.messages) != 1 {
				t.Fatal("malformed lifecycle escaped buffering")
			}
		})
	}
	for _, event := range []stream.Event{
		{Type: stream.EventTextDelta, Data: stream.StartStepEvent{}},
		{Type: stream.EventFinishStep, Data: text},
	} {
		if err := lifecycleEventKind(event); err == nil {
			t.Fatal("transport/payload mismatch allowed")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	in, _, _, _ := input(&fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
		cancel()
		return events(stream.StartStepEvent{}), nil
	}})
	if _, err := Run(ctx, in); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}
