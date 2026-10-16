package adkchat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"reflect"
	"strings"

	"github.com/airlockrun/goai/message"
	"github.com/airlockrun/goai/middleware"
	"github.com/airlockrun/goai/stream"
	"github.com/airlockrun/goai/tool"
	history "github.com/airlockrun/sol/session"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

var _ model.LLM = (*platformModel)(nil)

type platformModel struct{ rt *runtime }

func (m *platformModel) Name() string { return m.rt.in.Model.ID() }

// GenerateContent buffers ONE platform stream into ONE ADK response. ADK owns
// the loop and execution. No provider client, retry, credentials or model choice
// is created here. Buffering makes redaction safe across provider chunk borders.
func (m *platformModel) GenerateContent(ctx context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		response, err := m.generate(ctx, req)
		yield(response, err)
	}
}

func (m *platformModel) generate(ctx context.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	r := m.rt
	if r.failure != nil {
		return nil, r.failure
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.steps >= r.in.MaxSteps {
		return nil, errors.New("Пилот ADK достиг лимита шагов; автоматическое продолжение отключено.")
	}
	if req == nil || req.Config == nil {
		return nil, errors.New("adkchat: missing model request config")
	}
	outputCap := history.OutputTokenMax
	if r.in.ModelLimits.Output > 0 {
		outputCap = min(outputCap, r.in.ModelLimits.Output)
	}
	inputCap := r.in.ModelLimits.Input
	if r.in.ModelLimits.Context > 0 {
		available := r.in.ModelLimits.Context - outputCap
		if available <= 0 {
			return nil, errors.New("Пилот ADK: контекст модели недостаточен для лимита ответа.")
		}
		if inputCap == 0 || available < inputCap {
			inputCap = available
		}
	}
	opts := &stream.CallOptions{Temperature: r.in.Temperature, MaxOutputTokens: &outputCap, AbortSignal: ctx, ToolChoice: "auto"}
	if req.Config.SystemInstruction != nil {
		var instructions strings.Builder
		for _, p := range req.Config.SystemInstruction.Parts {
			if p == nil || p.Text == "" || p.Thought {
				return nil, errors.New("adkchat: unsupported system instruction")
			}
			instructions.WriteString(p.Text)
			instructions.WriteByte('\n')
		}
		opts.Messages = append(opts.Messages, message.NewSystemMessage(instructions.String()))
	}
	for _, c := range req.Contents {
		msg, err := fromContent(c)
		if err != nil {
			return nil, err
		}
		opts.Messages = append(opts.Messages, msg)
	}
	names := map[string]bool{}
	for _, group := range req.Config.Tools {
		if group == nil || len(group.FunctionDeclarations) == 0 {
			return nil, errors.New("adkchat: unsupported ADK tool group")
		}
		for _, decl := range group.FunctionDeclarations {
			if decl == nil || !r.hasTool(decl.Name) || names[decl.Name] {
				return nil, errors.New("Пилот ADK отклонил неподдерживаемый инструмент.")
			}
			names[decl.Name] = true
			raw, err := json.Marshal(decl.ParametersJsonSchema)
			if err != nil {
				return nil, err
			}
			opts.Tools = append(opts.Tools, tool.Tool{Name: decl.Name, Description: decl.Description, InputSchema: raw})
		}
	}
	// Conservative preflight: serialized UTF-8 bytes are treated as tokens. This
	// bounds un-compacted history without guessing a provider-specific tokenizer.
	raw, err := json.Marshal(opts)
	if err != nil {
		return nil, err
	}
	if len(raw) > inputCap {
		return nil, errors.New("История пилота ADK достигла безопасного лимита контекста; создайте новый диалог.")
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	opts.AbortSignal = callCtx
	prepared := r.in.Model
	extractReasoning := inlineMiniMaxReasoning(prepared)
	if extractReasoning {
		prepared = middleware.WrapModel(prepared, &miniMaxReasoning{ExtractReasoningMiddleware: middleware.ExtractReasoningMiddleware{TagName: "think"}})
	}
	events, err := prepared.Stream(callCtx, opts)
	if err != nil {
		return nil, err
	}
	if events == nil {
		return nil, errors.New("adkchat: model returned nil stream")
	}
	if extractReasoning {
		// The pinned extraction middleware uses blocking channel sends. Join
		// its output after cancelling the producer, including on early errors,
		// so cancellation cannot strand it behind its sixteen-event buffer.
		defer func() {
			cancel()
			for range events {
			}
		}()
	}
	r.steps++
	var text, thought strings.Builder
	var calls []stream.ToolCallEvent
	var usage stream.Usage
	var finish stream.FinishReason
	finished := false
	// provider.Stream emits one start-step / finish-step pair per raw call.
	// The terminal FinishEvent repeats that step's usage; only it is charged.
	stepStarted, stepFinished := false, false
	var stepSummary stream.FinishStepEvent
	size := 0
	for {
		var event stream.Event
		var ok bool
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case event, ok = <-events:
		}
		if !ok {
			break
		}
		if err := lifecycleEventKind(event); err != nil {
			return nil, err
		}
		// Preserve a provider error even when it follows a step/terminal summary.
		if failure, ok := event.Data.(stream.ErrorEvent); ok {
			if failure.Error == nil {
				return nil, errors.New("adkchat: unknown provider error")
			}
			return nil, failure.Error
		}
		if finished {
			return nil, errors.New("adkchat: model emitted events after finish")
		}
		if stepFinished {
			if _, ok := event.Data.(stream.FinishEvent); !ok {
				return nil, errors.New("Поток модели ADK содержит данные после завершения шага.")
			}
		}
		switch v := event.Data.(type) {
		case stream.StartStepEvent:
			if stepStarted || size != 0 || len(calls) != 0 {
				return nil, errors.New("Поток модели ADK содержит повторное или запоздалое начало шага.")
			}
			stepStarted = true
		case stream.FinishStepEvent:
			if !stepStarted || stepFinished {
				return nil, errors.New("Поток модели ADK содержит завершение без открытого шага.")
			}
			stepFinished, stepSummary = true, v
		// Summary metadata (usageRaw, logprobs, serviceTier) is observational,
		// unlike unsupported per-content signatures. Verify it at terminal finish.

		case stream.TextDeltaEvent:
			if len(v.ProviderMetadata) != 0 {
				return nil, unsupportedMetadata()
			}
			text.WriteString(v.Text)
			size += len(v.Text)
		case stream.ReasoningDeltaEvent:
			if len(v.ProviderMetadata) != 0 {
				return nil, unsupportedMetadata()
			}
			thought.WriteString(v.Text)
			size += len(v.Text)
		case stream.ToolCallEvent:
			if len(v.ProviderMetadata) != 0 {
				return nil, unsupportedMetadata()
			}
			if len(calls) >= 16 {
				return nil, errors.New("Пилот ADK допускает не более 16 вызовов инструментов в одном ответе модели.")
			}
			if v.ProviderExecuted || !names[v.ToolName] || v.ToolCallID == "" || r.seen[v.ToolCallID] {
				return nil, errors.New("Пилот ADK отклонил неизвестный, запрещённый или повторный вызов инструмента.")
			}
			args, err := decodeArgs(v.Input)
			if err != nil || args == nil {
				return nil, errors.New("Пилот ADK получил некорректный JSON инструмента.")
			}
			r.seen[v.ToolCallID] = true
			calls = append(calls, v)
			size += len(v.Input) + len(v.ToolName) + len(v.ToolCallID)
		case stream.FinishEvent:
			if stepStarted && !stepFinished {
				return nil, errors.New("Поток модели ADK прервался без завершения открытого шага.")
			}
			if stepFinished && (v.FinishReason != stepSummary.FinishReason || !reflect.DeepEqual(v.Usage, stepSummary.Usage) || !reflect.DeepEqual(v.ProviderMetadata, stepSummary.ProviderMetadata)) {
				return nil, errors.New("Итог шага ADK не совпадает с завершением потока: причина, usage или metadata.")
			}
			finished = true
			finish = v.FinishReason
			usage = v.Usage
			r.usage.Add(usage)
		case stream.TextStartEvent:
			if len(v.ProviderMetadata) != 0 {
				return nil, unsupportedMetadata()
			}
		case stream.TextEndEvent:
			if len(v.ProviderMetadata) != 0 {
				return nil, unsupportedMetadata()
			}
		case stream.ReasoningStartEvent:
			if len(v.ProviderMetadata) != 0 {
				return nil, unsupportedMetadata()
			}
		case stream.ReasoningEndEvent:
			if len(v.ProviderMetadata) != 0 {
				return nil, unsupportedMetadata()
			}
		case stream.ToolInputStartEvent:
			if v.ProviderExecuted {
				return nil, errors.New("Пилот ADK не поддерживает provider-executed инструменты.")
			}
		case stream.StartEvent, stream.ToolInputDeltaEvent, stream.ToolInputEndEvent:
			// Presentation boundaries; final text/call events above are authoritative.
		default:
			return nil, fmt.Errorf("Пилот ADK не поддерживает событие модели %s.", event.Type)
		}
		if size > outputCap {
			return nil, errors.New("Ответ пилота ADK достиг безопасного лимита размера.")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !finished {
		return nil, errors.New("Поток модели ADK прервался без завершения; повтор не выполнялся.")
	}
	if finish != stream.FinishReasonStop && finish != stream.FinishReasonToolCalls {
		return nil, errors.New("Модель ADK не завершила ответ: фильтр, лимит или ошибка провайдера.")
	}
	if (finish == stream.FinishReasonToolCalls) != (len(calls) > 0) {
		return nil, errors.New("adkchat: finish reason does not match tool calls")
	}
	if usage.OutputTotal() > outputCap || usage.InputTotal() > inputCap {
		return nil, errors.New("Пилот ADK: провайдер превысил лимит токенов.")
	}
	content := &genai.Content{Role: "model"}
	if thought.Len() > 0 {
		content.Parts = append(content.Parts, &genai.Part{Text: r.redact(thought.String()), Thought: true})
	}
	if text.Len() > 0 {
		content.Parts = append(content.Parts, &genai.Part{Text: r.redact(text.String())})
	}
	for _, call := range calls {
		args, err := decodeArgs(call.Input)
		if err != nil {
			return nil, err
		}
		content.Parts = append(content.Parts, &genai.Part{FunctionCall: &genai.FunctionCall{ID: call.ToolCallID, Name: call.ToolName, Args: args}})
	}
	if len(content.Parts) == 0 || text.Len() == 0 && len(calls) == 0 {
		return nil, errors.New("Пилот ADK не получил текстового ответа или вызова инструмента.")
	}
	return &model.LLMResponse{Content: content, TurnComplete: true, FinishReason: genai.FinishReasonStop, UsageMetadata: &genai.GenerateContentResponseUsageMetadata{PromptTokenCount: int32(usage.InputTotal()), CandidatesTokenCount: int32(usage.OutputTotal()), TotalTokenCount: int32(usage.InputTotal() + usage.OutputTotal())}}, nil
}

// Preserve integers and decimal spellings in native broker inputs rather than
// coercing JSON numbers through float64 during the ADK map conversion.
func decodeArgs(raw []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var args map[string]any
	if err := decoder.Decode(&args); err != nil {
		return nil, err
	}
	if args == nil {
		return nil, errors.New("adkchat: arguments must be an object")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("adkchat: trailing JSON arguments")
	}
	return args, nil
}

func unsupportedMetadata() error {
	return errors.New("Пилот ADK не поддерживает подписи и provider-specific данные частей ответа модели.")
}

// Keep the typed lifecycle payload and its transport discriminator consistent.
// Empty Type remains accepted for direct typed Model implementations.
func lifecycleEventKind(event stream.Event) error {
	var expected stream.EventType
	switch event.Data.(type) {
	case stream.StartStepEvent:
		expected = stream.EventStartStep
	case stream.FinishStepEvent:
		expected = stream.EventFinishStep
	case stream.FinishEvent:
		expected = stream.EventFinish
	}
	if expected != "" && event.Type != "" && event.Type != expected {
		return errors.New("Некорректный тип lifecycle-события модели ADK.")
	}
	if expected == "" && (event.Type == stream.EventStartStep || event.Type == stream.EventFinishStep || event.Type == stream.EventFinish) {
		return errors.New("Отсутствует typed payload lifecycle-события модели ADK.")
	}
	return nil
}
