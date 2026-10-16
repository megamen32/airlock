package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/airlockrun/agentsdk/chatruntime"
	"github.com/airlockrun/agentsdk/wire"
	"github.com/airlockrun/airlock/service/capabilities"
	"github.com/airlockrun/goai/stream"
	"github.com/airlockrun/goai/tool"
	"github.com/airlockrun/sol"
	"github.com/airlockrun/sol/bus"
	"github.com/airlockrun/sol/eventstream"
	"github.com/airlockrun/sol/session"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// Focused integration: exercise the actual production runtime dispatch with a
// fake prepared platform model. Expected 2s, maximum 20s excluding compilation.
type dispatchModel struct{}

func (dispatchModel) ID() string       { return "selected" }
func (dispatchModel) Provider() string { return "selected" }
func (dispatchModel) Stream(context.Context, *stream.CallOptions) (<-chan stream.Event, error) {
	ch := make(chan stream.Event, 2)
	ch <- stream.Event{Type: stream.EventTextDelta, Data: stream.TextDeltaEvent{Text: "native answer"}}
	ch <- stream.Event{Type: stream.EventFinish, Data: stream.FinishEvent{FinishReason: stream.FinishReasonStop, Usage: stream.UsageFrom(100, 10)}}
	close(ch)
	return ch, nil
}

type dispatchBroker struct{}

func (dispatchBroker) Invoke(context.Context, chatruntime.Invocation) (tool.Result, error) {
	panic("no tool requested")
}

type dispatchSink struct{}

func (dispatchSink) OnTextDelta(stream.TextDeltaEvent)                                    {}
func (dispatchSink) OnToolCall(stream.ToolCallEvent)                                      {}
func (dispatchSink) OnToolResult(stream.ToolResultEvent)                                  {}
func (dispatchSink) OnPermissionAsked(bus.PermissionAskedPayload)                         {}
func (dispatchSink) OnAutomaticCompactionStarted(bus.AutomaticCompactionStartedPayload)   {}
func (dispatchSink) OnAutomaticCompactionFinished(bus.AutomaticCompactionFinishedPayload) {}
func (dispatchSink) OnSuspension(*sol.SuspensionContext)                                  {}
func TestPreparedRuntimeDispatch(t *testing.T) {
	selected := uuid.New()
	pilot, err := newRuntimeRouter(selected.String(), "", registeredRuntimes())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		pilot runtimeRouter
		app   uuid.UUID
		want  string
	}{
		{"off", runtimeRouter{}, selected, "chat"},
		{"other app", pilot, uuid.New(), "chat"},
		{"exact pilot", pilot, selected, "airlock_adk_pilot"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &Service{runtimes: tc.pilot, logger: zap.NewNop()}
			in := chatruntime.Input{Message: "hello", Model: dispatchModel{}, ModelLimits: session.ModelLimits{Context: 100000, Input: 80000, Output: 4096}, SessionStore: session.MemoryStore{}, Backend: dispatchBroker{}, Sink: dispatchSink{}, MaxSteps: 2, DirectTools: true}
			adapter, err := svc.runtimes.preflight(capabilities.Scope{AgentID: tc.app}, wire.PromptInput{}, svc.logger)
			if err != nil {
				t.Fatal(err)
			}
			result, err := adapter.Run(t.Context(), in)
			if err != nil {
				t.Fatal(err)
			}
			if result.AgentName != tc.want || result.TotalText != "native answer" || result.Status != sol.RunCompleted {
				t.Fatalf("runtime dispatch: %+v", result)
			}
		})
	}
}
func TestPilotRejectsBeforePreparationAndLogsOnlyIdentity(t *testing.T) {
	id, run := uuid.New(), uuid.New()
	pilot, err := newRuntimeRouter(id.String(), "", registeredRuntimes())
	if err != nil {
		t.Fatal(err)
	}
	core, logs := observer.New(zap.InfoLevel)
	// Missing broker/backend are intentional: rejection must precede both.
	svc := &Service{runtimes: pilot, logger: zap.New(core)}
	_, err = svc.run(t.Context(), capabilities.Scope{AgentID: id, RunID: run}, wire.PromptInput{Message: "private prompt", ForceCompact: true}, nil)
	if err == nil || !strings.Contains(err.Error(), "сжатие") {
		t.Fatalf("preparation reached: %v", err)
	}
	if logs.Len() != 1 {
		t.Fatalf("selection logs=%d", logs.Len())
	}
	fields := logs.All()[0].ContextMap()
	if len(fields) != 4 || fields["engine"] != "google-adk" || fields["version"] != "v2.6.0" || fields["agent_id"] != id.String() || fields["run_id"] != run.String() {
		t.Fatalf("unsafe/incomplete selection fields: %v", fields)
	}
}

func dispatchInput(model stream.Model, sink eventstream.Sink) chatruntime.Input {
	return chatruntime.Input{Message: "hello", Model: model, ModelLimits: session.ModelLimits{Context: 100000, Input: 80000, Output: 4096}, SessionStore: session.MemoryStore{}, Backend: dispatchBroker{}, Sink: sink, MaxSteps: 2, DirectTools: true}
}

type dispatchHistory struct {
	session.MemoryStore
	messages []session.Message
}

func (s *dispatchHistory) Load(context.Context) ([]session.Message, error) { return s.messages, nil }
func (s *dispatchHistory) Append(_ context.Context, messages []session.Message) error {
	s.messages = append(s.messages, messages...)
	return nil
}

type dispatchTextSink struct {
	dispatchSink
	text string
}

func (s *dispatchTextSink) OnTextDelta(e stream.TextDeltaEvent) { s.text += e.Text }

type concurrentDispatchModel struct {
	dispatchModel
	text    string
	ready   chan<- struct{}
	release <-chan struct{}
}

func (m concurrentDispatchModel) Stream(ctx context.Context, _ *stream.CallOptions) (<-chan stream.Event, error) {
	m.ready <- struct{}{}
	select {
	case <-m.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	events := make(chan stream.Event, 2)
	events <- stream.Event{Type: stream.EventTextDelta, Data: stream.TextDeltaEvent{Text: m.text}}
	events <- stream.Event{Type: stream.EventFinish, Data: stream.FinishEvent{FinishReason: stream.FinishReasonStop}}
	close(events)
	return events, nil
}

func TestConcurrentRealRuntimeRoutesDoNotShareState(t *testing.T) {
	router, err := newRuntimeRouter("", fmt.Sprintf(`{%q:"adk",%q:"sol"}`, routeApp, otherRouteApp), registeredRuntimes())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready, release := make(chan struct{}, 2), make(chan struct{})
	type outcome struct {
		app, engine, text, events, history string
		err                                error
	}
	finished := make(chan outcome, 2)
	for app, engine := range map[string]string{routeApp: "airlock_adk_pilot", otherRouteApp: "chat"} {
		go func() {
			adapter, err := router.preflight(capabilities.Scope{AgentID: uuid.MustParse(app)}, wire.PromptInput{}, zap.NewNop())
			if err != nil {
				finished <- outcome{err: err}
				return
			}
			store, sink := &dispatchHistory{}, &dispatchTextSink{}
			in := dispatchInput(concurrentDispatchModel{text: app, ready: ready, release: release}, sink)
			in.SessionStore = store
			result, err := adapter.Run(ctx, in)
			history, _ := json.Marshal(store.messages)
			out := outcome{app: app, engine: engine, events: sink.text, history: string(history), err: err}
			if result != nil {
				out.text = result.TotalText
				if result.AgentName != engine {
					out.err = fmt.Errorf("wrong engine: %s", result.AgentName)
				}
			}
			finished <- out
		}()
	}
	// Both actual runners reach their own model before either may finish.
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("runners did not overlap")
		}
	}
	close(release)
	for range 2 {
		out := <-finished
		other := routeApp
		if out.app == routeApp {
			other = otherRouteApp
		}
		if out.err != nil || out.text != out.app || out.events != out.app || !strings.Contains(out.history, out.app) || strings.Contains(out.history, other) {
			t.Fatalf("cross-app state or dispatch failure: %+v", out)
		}
	}
}

type failedStreamWriter struct{}

func (failedStreamWriter) Write([]byte) (int, error) { return 0, errors.New("reader disconnected") }

func TestRoutedRuntimePreservesStreamDisconnectCancellation(t *testing.T) {
	check := func(t *testing.T, run func(context.Context, chatruntime.Input) (*sol.RunResult, error)) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		sink := &streamSink{encoder: json.NewEncoder(failedStreamWriter{}), cancel: cancel}
		_, err := run(ctx, dispatchInput(dispatchModel{}, sink))
		// Stock Sol may finish an already-buffered response with nil error.
		// The host contract is cancellation of the stream context in either case.
		if !errors.Is(ctx.Err(), context.Canceled) || (err != nil && !errors.Is(err, context.Canceled)) {
			t.Fatalf("disconnect cancellation lost: context=%v runtime=%v", ctx.Err(), err)
		}
		t.Logf("host context=%v, runner error=%v", ctx.Err(), err)
	}
	t.Run("stock reference", func(t *testing.T) { check(t, chatruntime.Run) })
	for _, tc := range []struct{ name, legacy string }{{"default route", ""}, {"adk route", routeApp}} {
		t.Run(tc.name, func(t *testing.T) {
			router, err := newRuntimeRouter(tc.legacy, "", registeredRuntimes())
			if err != nil {
				t.Fatal(err)
			}
			adapter, err := router.preflight(capabilities.Scope{AgentID: uuid.MustParse(routeApp)}, wire.PromptInput{}, zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			check(t, adapter.Run)
		})
	}
}

type failedDispatchModel struct {
	dispatchModel
	calls int
	err   error
}

func (m *failedDispatchModel) Stream(context.Context, *stream.CallOptions) (<-chan stream.Event, error) {
	m.calls++
	return nil, m.err
}

func TestRoutedADKFailureNeverFallsBack(t *testing.T) {
	stockCalls := 0
	adapters := registeredRuntimes()
	stock := adapters[0].Run
	adapters[0].Run = func(ctx context.Context, in chatruntime.Input) (*sol.RunResult, error) {
		stockCalls++
		return stock(ctx, in)
	}
	router, err := newRuntimeRouter(routeApp, "", adapters)
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := router.preflight(capabilities.Scope{AgentID: uuid.MustParse(routeApp)}, wire.PromptInput{}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("prepared model unavailable")
	model := &failedDispatchModel{err: failure}
	_, err = adapter.Run(t.Context(), dispatchInput(model, dispatchSink{}))
	if !errors.Is(err, failure) || model.calls != 1 || stockCalls != 0 {
		t.Fatalf("failure changed/retried/fell back: err=%v model=%d stock=%d", err, model.calls, stockCalls)
	}
}
