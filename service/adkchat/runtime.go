package adkchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/airlockrun/agentsdk/capability"
	"github.com/airlockrun/agentsdk/chatruntime"
	"github.com/airlockrun/goai/message"
	"github.com/airlockrun/goai/stream"
	"github.com/airlockrun/sol"
	history "github.com/airlockrun/sol/session"
	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v5"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/platform"
	"google.golang.org/adk/v2/runner"
	adksession "google.golang.org/adk/v2/session"
	adktool "google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"
)

const agentName = "airlock_adk_pilot"

// Run runs actual ADK llmagent+runner. It never calls the Sol runner. Required
// dependencies are programmer invariants; unsupported pilot features are errors.
func Run(ctx context.Context, in chatruntime.Input) (result *sol.RunResult, err error) {
	if in.Model == nil || in.SessionStore == nil || in.Backend == nil || in.Sink == nil {
		panic("adkchat: Model, SessionStore, Backend and Sink are required")
	}
	ctx = platform.WithTaskRunner(ctx, func(ctx context.Context, tasks []func(context.Context)) {
		for _, task := range tasks {
			task(ctx)
		}
	})
	rt := &runtime{in: in, seen: map[string]bool{}, emitted: map[string]stream.ToolResultEvent{}}
	defer func() {
		if err != nil && in.Redactor != nil {
			err = &redactedError{cause: err, text: "Пилот ADK: " + in.Redactor(err.Error())}
		}
	}()
	if in.Resume != nil || in.Approved != nil || in.ForceCompact {
		return nil, errors.New("Пилот ADK не поддерживает подтверждения, возобновление и сжатие истории.")
	}
	if in.MaxSteps <= 0 {
		return nil, errors.New("adkchat: positive MaxSteps required")
	}
	if err := in.ModelLimits.Validate(true); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tools, err := rt.tools()
	if err != nil {
		return nil, err
	}
	stored, err := in.SessionStore.Load(ctx)
	if err != nil {
		return nil, err
	}
	contents, err := rt.loadHistory(stored)
	if err != nil {
		return nil, err
	}
	inner := adksession.InMemoryService()
	sid := uuid.NewString()
	created, err := inner.Create(ctx, &adksession.CreateRequest{AppName: agentName, UserID: sid, SessionID: sid})
	if err != nil {
		return nil, err
	}
	for _, c := range contents {
		e := adksession.NewEvent(ctx, "history")
		e.Author = agentName
		if c.Role == "user" {
			e.Author = "user"
		}
		e.Content = c
		if err := inner.AppendEvent(ctx, created.Session, e); err != nil {
			return nil, err
		}
	}
	store := &persistentSession{Service: inner, rt: rt}
	a, err := llmagent.New(llmagent.Config{
		Name: agentName, Model: &platformModel{rt: rt}, Tools: tools,
		InstructionProvider: func(agent.ReadonlyContext) (string, error) {
			return in.Instructions + "\nПилот ADK: только текст и разрешённые read-only инструменты приложения. Не выполняйте код и внешние действия.", nil
		},
		DisallowTransferToParent: true, DisallowTransferToPeers: true,
	})
	if err != nil {
		return nil, err
	}
	r, err := runner.New(runner.Config{AppName: agentName, Agent: a, SessionService: store})
	if err != nil {
		return nil, err
	}
	final := false
	for event, runErr := range r.Run(ctx, sid, sid, genai.NewContentFromText(in.Message, genai.RoleUser), agent.RunConfig{StreamingMode: agent.StreamingModeNone}) {
		if runErr != nil {
			return nil, runErr
		}
		if rt.failure != nil {
			return nil, rt.failure
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if event == nil || event.Partial || event.ErrorCode != "" {
			return nil, errors.New("Пилот ADK получил неподдерживаемое событие.")
		}
		final = event.IsFinalResponse()
	}
	if rt.failure != nil {
		return nil, rt.failure
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !final {
		return nil, errors.New("Пилот ADK завершился без окончательного ответа.")
	}
	return &sol.RunResult{AgentName: agentName, Status: sol.RunCompleted, TotalText: rt.text, Usage: rt.usage, Messages: append(history.MessagesToGoAI(stored), rt.added...), NewMessages: rt.added}, nil
}

type runtime struct {
	in      chatruntime.Input
	steps   int
	usage   stream.Usage
	text    string
	added   []message.Message
	seen    map[string]bool
	emitted map[string]stream.ToolResultEvent
	failure error
	toolMu  sync.Mutex
}

func (r *runtime) redact(s string) string {
	if r.in.Redactor != nil {
		return r.in.Redactor(s)
	}
	return s
}

func allowed(d capability.Definition) bool {
	if d.Target != capability.App || d.Path.Kind() != capability.Tool {
		return false
	}
	switch d.Path.CanonicalOperation() {
	case "adk_echo", "adk_sum", "adk_runtime_info":
		return d.Path.ID() == capability.Local(capability.Tool, "", d.Path.CanonicalOperation()).ID()
	}
	return false
}

func (r *runtime) tools() ([]adktool.Tool, error) {
	var tools []adktool.Tool
	seen := map[string]bool{}
	for _, d := range r.in.Capabilities {
		if !allowed(d) {
			continue
		}
		name := d.Path.CanonicalOperation()
		if seen[name] {
			return nil, fmt.Errorf("adkchat: duplicate pilot tool %s", name)
		}
		seen[name] = true
		var schema any
		if err := json.Unmarshal(d.InputSchema, &schema); err != nil {
			return nil, err
		}
		if err := localSchema(schema); err != nil {
			return nil, err
		}
		validator, err := jsonschema.CompileString("pilot-"+name+".json", string(d.InputSchema))
		if err != nil {
			return nil, err
		}
		tools = append(tools, &brokerTool{rt: r, definition: d, schema: schema, validator: validator})
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name() < tools[j].Name() })
	return tools, nil
}

type brokerTool struct {
	rt         *runtime
	definition capability.Definition
	schema     any
	validator  *jsonschema.Schema
}

func (t *brokerTool) Name() string        { return t.definition.Path.CanonicalOperation() }
func (t *brokerTool) Description() string { return t.definition.Description }
func (*brokerTool) IsLongRunning() bool   { return false }
func (t *brokerTool) Declaration() *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{Name: t.Name(), Description: t.Description(), ParametersJsonSchema: t.schema}
}
func (t *brokerTool) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, t)
}
func (t *brokerTool) Run(ctx agent.Context, args any) (map[string]any, error) {
	t.rt.toolMu.Lock()
	defer t.rt.toolMu.Unlock()
	fail := func(err error) (map[string]any, error) {
		t.rt.failure = err
		return nil, errors.New("Инструмент пилота ADK не выполнен; автоматический повтор запрещён.")
	}
	if t.rt.failure != nil {
		return fail(t.rt.failure)
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if !allowed(t.definition) || ctx.FunctionCallID() == "" {
		return fail(errors.New("Пилот ADK отклонил инструмент без разрешённой идентичности."))
	}
	if err := t.validator.Validate(args); err != nil {
		return fail(errors.New("Некорректные аргументы инструмента пилота ADK."))
	}
	input, err := json.Marshal(args)
	if err != nil {
		return fail(err)
	}
	result, err := t.rt.in.Backend.Invoke(ctx, chatruntime.Invocation{CapabilityID: t.definition.Path.ID(), ToolCallID: ctx.FunctionCallID(), Input: input})
	if err != nil {
		return fail(err)
	}
	if len(result.Attachments) > 0 {
		return fail(errors.New("Пилот ADK не поддерживает вложения в ответе инструмента."))
	}
	if len(result.Output) > 1<<20 {
		return fail(errors.New("Ответ инструмента пилота ADK превышает 1 МиБ."))
	}
	output := t.rt.redact(result.Output)
	t.rt.emitted[ctx.FunctionCallID()] = stream.ToolResultEvent{ToolCallID: ctx.FunctionCallID(), ToolName: t.Name(), Input: input, Output: message.TextOutput{Value: output}, Title: t.rt.redact(result.Title)}
	return map[string]any{"output": output}, nil
}

// Catalogue schemas must not turn tool setup into an unscoped network request.
func localSchema(value any) error {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if key == "$ref" || key == "$dynamicRef" || key == "$recursiveRef" {
				ref, ok := child.(string)
				if !ok || !strings.HasPrefix(ref, "#") {
					return errors.New("Пилот ADK не поддерживает внешние ссылки в схеме инструмента.")
				}
			}
			if err := localSchema(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range v {
			if err := localSchema(child); err != nil {
				return err
			}
		}
	}
	return nil
}

type redactedError struct {
	cause error
	text  string
}

func (e *redactedError) Error() string { return e.text }
func (e *redactedError) Unwrap() error { return e.cause }
