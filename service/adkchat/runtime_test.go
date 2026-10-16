package adkchat

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/airlockrun/agentsdk/capability"
	"github.com/airlockrun/agentsdk/chatruntime"
	"github.com/airlockrun/agentsdk/wire"
	"github.com/airlockrun/goai/message"
	"github.com/airlockrun/goai/stream"
	"github.com/airlockrun/goai/tool"
	"github.com/airlockrun/sol"
	"github.com/airlockrun/sol/bus"
	history "github.com/airlockrun/sol/session"
	"github.com/google/uuid"
	"google.golang.org/genai"
)

// Focused integration: real ADK runner+llmagent, fake scoped model/broker/store.
// Purpose: detect orchestration, persistence, fencing and translation failures.
// Expected 10s after compile; emergency maximum 100s. No live services or DB.
type fakeModel struct {
	requests []*stream.CallOptions
	reply    func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error)
}

func (*fakeModel) ID() string       { return "platform-selected-model" }
func (*fakeModel) Provider() string { return "platform-selected-provider" }
func (m *fakeModel) Stream(ctx context.Context, o *stream.CallOptions) (<-chan stream.Event, error) {
	m.requests = append(m.requests, o)
	return m.reply(ctx, o, len(m.requests))
}
func events(data ...stream.EventData) <-chan stream.Event {
	ch := make(chan stream.Event, len(data))
	for _, d := range data {
		ch <- stream.Event{Data: d}
	}
	close(ch)
	return ch
}
func done(reason stream.FinishReason) stream.FinishEvent {
	return stream.FinishEvent{FinishReason: reason, Usage: stream.UsageFrom(100, 10)}
}
func textModel(text string) *fakeModel {
	return &fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
		return events(stream.TextDeltaEvent{Text: text}, done(stream.FinishReasonStop)), nil
	}}
}

type memoryStore struct {
	messages []history.Message
	failAt   int
	appends  int
	trace    *[]string
}

func (s *memoryStore) Load(context.Context) ([]history.Message, error) {
	return append([]history.Message{}, s.messages...), nil
}
func (s *memoryStore) Append(_ context.Context, m []history.Message) error {
	s.appends++
	if s.appends == s.failAt {
		return errors.New("store unavailable")
	}
	s.messages = append(s.messages, m...)
	if s.trace != nil {
		for _, msg := range m {
			*s.trace = append(*s.trace, "persist:"+msg.Role)
		}
	}
	return nil
}
func (*memoryStore) Compact(context.Context, []history.Message, int) error {
	panic("ADK must not compact")
}

type fakeBroker struct {
	calls  []chatruntime.Invocation
	invoke func(context.Context, chatruntime.Invocation) (tool.Result, error)
}

func (b *fakeBroker) Invoke(ctx context.Context, c chatruntime.Invocation) (tool.Result, error) {
	b.calls = append(b.calls, c)
	if b.invoke != nil {
		return b.invoke(ctx, c)
	}
	return tool.Result{Output: "broker-result"}, nil
}

type sink struct {
	text    string
	calls   []stream.ToolCallEvent
	results []stream.ToolResultEvent
	trace   *[]string
}

func (s *sink) OnTextDelta(e stream.TextDeltaEvent) {
	s.text += e.Text
	if s.trace != nil {
		*s.trace = append(*s.trace, "sink:text")
	}
}
func (s *sink) OnToolCall(e stream.ToolCallEvent) {
	s.calls = append(s.calls, e)
	if s.trace != nil {
		*s.trace = append(*s.trace, "sink:call")
	}
}
func (s *sink) OnToolResult(e stream.ToolResultEvent) {
	s.results = append(s.results, e)
	if s.trace != nil {
		*s.trace = append(*s.trace, "sink:result")
	}
}
func (*sink) OnPermissionAsked(bus.PermissionAskedPayload) { panic("unexpected permission") }
func (*sink) OnAutomaticCompactionStarted(bus.AutomaticCompactionStartedPayload) {
	panic("unexpected compaction")
}
func (*sink) OnAutomaticCompactionFinished(bus.AutomaticCompactionFinishedPayload) {
	panic("unexpected compaction")
}
func (*sink) OnSuspension(*sol.SuspensionContext) { panic("unexpected suspension") }
func definition(name string) capability.Definition {
	return capability.Definition{Path: capability.Local(capability.Tool, "", name), Target: capability.App, Description: "Read-only test tool", InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"additionalProperties":false}`)}
}
func input(m *fakeModel) (chatruntime.Input, *memoryStore, *fakeBroker, *sink) {
	st, b, s := &memoryStore{}, &fakeBroker{}, &sink{}
	return chatruntime.Input{Message: "hello", Instructions: `Trusted platform instructions with literal {json}.`, Model: m, ModelLimits: history.ModelLimits{Context: 100000, Input: 80000, Output: 4096}, SessionStore: st, Backend: b, Sink: s, MaxSteps: 4, Capabilities: []capability.Definition{definition("adk_echo"), definition("file_write")}}, st, b, s
}
func TestADKTextAndFollowup(t *testing.T) {
	m := textModel("first")
	in, st, b, s := input(m)
	result, err := Run(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if result.AgentName != agentName || result.Status != sol.RunCompleted || result.TotalText != "first" || s.text != "first" || len(b.calls) != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.Usage.InputTotal() != 100 || len(st.messages) != 2 {
		t.Fatalf("usage/history %+v %d", result.Usage, len(st.messages))
	}
	if !strings.Contains(m.requests[0].Messages[0].Content.Text, "literal {json}") {
		t.Fatal("instructions interpolated or lost")
	}
	in.Message = "follow up"
	in.Model = textModel("second")
	m2 := in.Model.(*fakeModel)
	if _, err := Run(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	req := m2.requests[0]
	if len(req.Messages) != 4 {
		t.Fatalf("followup omitted stored history: %+v", req.Messages)
	}
	if got := req.Messages[2].Content.Parts[0].(message.TextPart).Text; got != "first" {
		t.Fatalf("history=%q", got)
	}
	if req.Messages[3].Content.Text != "" || req.Messages[3].Content.Parts[0].(message.TextPart).Text != "follow up" {
		t.Fatal("new user input missing")
	}
}
func TestADKToolsSerialAndDurable(t *testing.T) {
	var trace []string
	m := &fakeModel{reply: func(_ context.Context, o *stream.CallOptions, n int) (<-chan stream.Event, error) {
		if len(o.Tools) != 1 || o.Tools[0].Name != "adk_echo" {
			t.Fatalf("allowlist tools: %+v", o.Tools)
		}
		if n == 1 {
			return events(stream.ToolCallEvent{ToolCallID: "c1", ToolName: "adk_echo", Input: json.RawMessage(`{"text":"one"}`)}, stream.ToolCallEvent{ToolCallID: "c2", ToolName: "adk_echo", Input: json.RawMessage(`{"text":"two"}`)}, done(stream.FinishReasonToolCalls)), nil
		}
		if len(o.Messages) != 4 {
			t.Fatalf("tool chronology: %+v", o.Messages)
		}
		if o.Messages[3].Role != message.RoleTool || len(o.Messages[3].Content.Parts) != 2 {
			t.Fatal("tool results missing")
		}
		return events(stream.TextDeltaEvent{Text: "finished"}, done(stream.FinishReasonStop)), nil
	}}
	in, st, b, s := input(m)
	st.trace = &trace
	s.trace = &trace
	b.invoke = func(_ context.Context, c chatruntime.Invocation) (tool.Result, error) {
		trace = append(trace, "invoke:"+c.ToolCallID)
		if len(st.messages) < 2 {
			t.Fatal("broker ran before durable call")
		}
		return tool.Result{Output: "output:" + c.ToolCallID}, nil
	}
	result, err := Run(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"persist:user", "persist:assistant", "sink:call", "sink:call", "invoke:c1", "invoke:c2", "persist:tool", "sink:result", "sink:result", "persist:assistant", "sink:text"}
	if !reflect.DeepEqual(trace, want) {
		t.Fatalf("chronology: %v", trace)
	}
	if result.Usage.InputTotal() != 200 || len(b.calls) != 2 || b.calls[0].CapabilityID != definition("adk_echo").Path.ID() {
		t.Fatal("scoped call identity/usage lost")
	}
	// Reconstruct the ADK session and follow up without replaying old calls.
	in.Message = "next"
	in.Model = textModel("next answer")
	if _, err := Run(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if len(b.calls) != 2 {
		t.Fatal("historical tool replayed")
	}
}
func TestADKRejectsUnknownWriteAndDuplicateCalls(t *testing.T) {
	for _, name := range []string{"file_write", "run_js", "air__file_write", "unknown", "transfer_to_agent", "adk_request_confirmation"} {
		t.Run(name, func(t *testing.T) {
			m := &fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
				return events(stream.ToolCallEvent{ToolCallID: "good", ToolName: "adk_echo", Input: json.RawMessage(`{}`)}, stream.ToolCallEvent{ToolCallID: "bad", ToolName: name, Input: json.RawMessage(`{}`)}, done(stream.FinishReasonToolCalls)), nil
			}}
			in, st, b, s := input(m)
			if _, err := Run(t.Context(), in); err == nil {
				t.Fatal("forbidden tool accepted")
			}
			if len(b.calls) != 0 || len(s.calls) != 0 || len(st.messages) != 1 {
				t.Fatal("partial tool response escaped validation")
			}
		})
	}
	m := &fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
		return events(stream.ToolCallEvent{ToolCallID: "same", ToolName: "adk_echo", Input: json.RawMessage(`{}`)}, stream.ToolCallEvent{ToolCallID: "same", ToolName: "adk_echo", Input: json.RawMessage(`{}`)}, done(stream.FinishReasonToolCalls)), nil
	}}
	in, _, b, _ := input(m)
	if _, err := Run(t.Context(), in); err == nil || len(b.calls) != 0 {
		t.Fatal("duplicate calls executed")
	}
}
func TestADKCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := &fakeModel{reply: func(ctx context.Context, _ *stream.CallOptions, _ int) (<-chan stream.Event, error) {
		ch := make(chan stream.Event)
		cancel()
		return ch, nil
	}}
	in, _, b, _ := input(m)
	start := time.Now()
	_, err := Run(ctx, in)
	if !errors.Is(err, context.Canceled) || len(b.calls) != 0 || time.Since(start) > time.Second {
		t.Fatalf("cancellation: %v", err)
	}
}
func TestADKNoReplayAfterBrokerErrorOrPersistenceFailure(t *testing.T) {
	for _, failStore := range []bool{false, true} {
		t.Run(map[bool]string{false: "broker", true: "store"}[failStore], func(t *testing.T) {
			m := &fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
				return events(stream.ToolCallEvent{ToolCallID: "once", ToolName: "adk_echo", Input: json.RawMessage(`{}`)}, done(stream.FinishReasonToolCalls)), nil
			}}
			in, st, b, _ := input(m)
			if failStore {
				st.failAt = 3
			} else {
				b.invoke = func(context.Context, chatruntime.Invocation) (tool.Result, error) {
					return tool.Result{}, errors.New("unknown outcome")
				}
			}
			if _, err := Run(t.Context(), in); err == nil {
				t.Fatal("error swallowed")
			}
			if len(b.calls) != 1 || len(m.requests) != 1 {
				t.Fatal("automatic retry")
			}
			st.failAt = 0
			in.Model = textModel("followup")
			if _, err := Run(t.Context(), in); failStore && err == nil {
				t.Fatal("unknown pending call was silently repaired")
			}
			if len(b.calls) != 1 {
				t.Fatal("broker replayed")
			}
		})
	}
	in, st, b, s := input(&fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
		return events(stream.ToolCallEvent{ToolCallID: "c", ToolName: "adk_echo", Input: json.RawMessage(`{}`)}, done(stream.FinishReasonToolCalls)), nil
	}})
	st.failAt = 2
	if _, err := Run(t.Context(), in); err == nil || len(b.calls) != 0 || len(s.calls) != 0 {
		t.Fatal("tool ran despite failed call persistence")
	}
}
func TestADKLimitsAndTruncatedStream(t *testing.T) {
	cases := map[string]func(*chatruntime.Input, *fakeModel){
		"context": func(in *chatruntime.Input, _ *fakeModel) { in.ModelLimits.Input = 10 },
		"output":  func(in *chatruntime.Input, _ *fakeModel) { in.ModelLimits.Output = 2 },
		"truncated": func(_ *chatruntime.Input, m *fakeModel) {
			m.reply = func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
				return events(stream.TextDeltaEvent{Text: "partial"}), nil
			}
		},
		"length": func(_ *chatruntime.Input, m *fakeModel) {
			m.reply = func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
				return events(stream.TextDeltaEvent{Text: "partial"}, done(stream.FinishReasonLength)), nil
			}
		},
		"steps": func(in *chatruntime.Input, m *fakeModel) {
			in.MaxSteps = 1
			m.reply = func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
				return events(stream.ToolCallEvent{ToolCallID: "c", ToolName: "adk_echo", Input: json.RawMessage(`{}`)}, done(stream.FinishReasonToolCalls)), nil
			}
		},
	}
	for name, configure := range cases {
		t.Run(name, func(t *testing.T) {
			m := textModel("answer")
			in, _, _, s := input(m)
			configure(&in, m)
			if _, err := Run(t.Context(), in); err == nil {
				t.Fatal("limit accepted")
			}
			if len(m.requests) > 1 || s.text != "" {
				t.Fatal("partial answer or extra model call escaped")
			}
		})
	}
}
func TestADKRedactionAcrossChunks(t *testing.T) {
	m := &fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
		return events(stream.TextDeltaEvent{Text: "my SEC"}, stream.TextDeltaEvent{Text: "RET"}, done(stream.FinishReasonStop)), nil
	}}
	in, st, _, s := input(m)
	in.Redactor = func(s string) string { return strings.ReplaceAll(s, "SECRET", "[redacted]") }
	result, err := Run(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(st.messages)
	if strings.Contains(string(raw), "SECRET") || result.TotalText != "my [redacted]" || s.text != result.TotalText {
		t.Fatal("unredacted output escaped")
	}
}

// Fast unit: unsupported features. Expected <1s; max 10s.
func TestValidatePromptRejection(t *testing.T) {
	yes := true
	for _, prompt := range []wire.PromptInput{{Files: []wire.FileInfo{{}}}, {ForceCompact: true}, {ResumeRunID: uuid.NewString()}, {Approved: &yes}} {
		if ValidatePrompt(prompt) == nil {
			t.Fatal("unsupported prompt accepted")
		}
	}
}
func TestADKUnsupportedHistoryAndNilDependencies(t *testing.T) {
	in, st, _, _ := input(textModel("answer"))
	st.messages = []history.Message{{Role: "user", Parts: []history.Part{{Type: "file", File: &history.FilePart{Data: "attachment"}}}}}
	if _, err := Run(t.Context(), in); err == nil {
		t.Fatal("attachment silently dropped")
	}
	in.Model = nil
	defer func() {
		if recover() == nil {
			t.Fatal("missing required dependency must panic")
		}
	}()
	_, _ = Run(t.Context(), in)
}

func TestADKNativeObjectInputAndNumberPrecision(t *testing.T) {
	m := &fakeModel{reply: func(_ context.Context, _ *stream.CallOptions, n int) (<-chan stream.Event, error) {
		if n == 1 {
			return events(stream.ToolCallEvent{ToolCallID: "sum", ToolName: "adk_sum", Input: json.RawMessage(`{"a":9007199254740993,"b":2}`)}, done(stream.FinishReasonToolCalls)), nil
		}
		return events(stream.TextDeltaEvent{Text: "sum from broker"}, done(stream.FinishReasonStop)), nil
	}}
	in, _, b, _ := input(m)
	sum := definition("adk_sum")
	sum.InputSchema = json.RawMessage(`{"type":"object","properties":{"a":{"type":"integer"},"b":{"type":"integer"}},"required":["a","b"],"additionalProperties":false}`)
	in.Capabilities = append(in.Capabilities, sum, definition("adk_runtime_info"))
	b.invoke = func(_ context.Context, c chatruntime.Invocation) (tool.Result, error) {
		if string(c.Input) != `{"a":9007199254740993,"b":2}` {
			t.Fatalf("native object changed or became JS positional array: %s", c.Input)
		}
		return tool.Result{Output: "9007199254740995"}, nil
	}
	if _, err := Run(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if len(b.calls) != 1 {
		t.Fatal("native broker not called exactly once")
	}
}
func TestADKRejectsExternalSchemaAndWrongCapabilityKind(t *testing.T) {
	in, _, _, _ := input(textModel("answer"))
	external := definition("adk_echo")
	external.InputSchema = json.RawMessage(`{"$ref":"https://unscoped.invalid/schema.json"}`)
	in.Capabilities = []capability.Definition{external}
	if _, err := Run(t.Context(), in); err == nil {
		t.Fatal("external schema reference allowed")
	}
	for _, d := range []capability.Definition{
		{Path: capability.Local(capability.Air, "", "adk_echo"), Target: capability.App},
		{Path: capability.Local(capability.Tool, "other", "adk_echo"), Target: capability.App},
		{Path: capability.Local(capability.Tool, "", "adk_echo"), Target: capability.Platform},
	} {
		if allowed(d) {
			t.Fatal("non-app-tool identity admitted")
		}
	}
}

func TestADKRejectsUnsupportedModelContent(t *testing.T) {
	for _, p := range []*genai.Part{
		{InlineData: &genai.Blob{MIMEType: "image/png", Data: []byte("not supported")}},
		{Text: "signed", ThoughtSignature: []byte("signature")},
		{FunctionCall: &genai.FunctionCall{ID: "c", Name: "adk_echo", Args: map[string]any{}}, FunctionResponse: &genai.FunctionResponse{ID: "c", Name: "adk_echo"}},
	} {
		if _, err := fromContent(&genai.Content{Role: "model", Parts: []*genai.Part{p}}); err == nil {
			t.Fatal("unsupported ADK content silently dropped")
		}
	}
}
func TestADKRedactedCancellationRetainsCause(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	in, _, _, _ := input(textModel("answer"))
	in.Redactor = func(s string) string { return s }
	if _, err := Run(ctx, in); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation identity lost: %v", err)
	}
}

func TestADKRejectsProviderMetadataAndExcessiveCalls(t *testing.T) {
	for _, data := range []stream.EventData{
		stream.TextDeltaEvent{Text: "signed", ProviderMetadata: map[string]any{"google": map[string]any{"thoughtSignature": "opaque"}}},
		stream.ReasoningDeltaEvent{Text: "thought", ProviderMetadata: map[string]any{"signature": "opaque"}},
		stream.ToolCallEvent{ToolCallID: "signed", ToolName: "adk_echo", Input: json.RawMessage(`{}`), ProviderMetadata: map[string]any{"signature": "opaque"}},
	} {
		m := &fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
			return events(data, done(stream.FinishReasonStop)), nil
		}}
		in, st, b, s := input(m)
		if _, err := Run(t.Context(), in); err == nil {
			t.Fatal("provider metadata silently discarded")
		}
		if len(b.calls) != 0 || s.text != "" || len(st.messages) != 1 {
			t.Fatal("unsupported response escaped")
		}
	}
	m := &fakeModel{reply: func(context.Context, *stream.CallOptions, int) (<-chan stream.Event, error) {
		var data []stream.EventData
		for range 17 {
			data = append(data, stream.ToolCallEvent{ToolCallID: uuid.NewString(), ToolName: "adk_echo", Input: json.RawMessage(`{}`)})
		}
		data = append(data, done(stream.FinishReasonToolCalls))
		return events(data...), nil
	}}
	in, _, b, _ := input(m)
	if _, err := Run(t.Context(), in); err == nil || len(b.calls) != 0 {
		t.Fatal("excessive batch admitted")
	}
}
