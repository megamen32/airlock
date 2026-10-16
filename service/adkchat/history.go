package adkchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/airlockrun/goai/message"
	"github.com/airlockrun/goai/stream"
	history "github.com/airlockrun/sol/session"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

// Only this wrapper writes durable history; the embedded ADK memory service is
// reconstructed afresh for each authorized run. Append failure stops the runner
// before a tool is invoked or its output is emitted to the browser.
type persistentSession struct {
	adksession.Service
	rt *runtime
}

func (s *persistentSession) AppendEvent(ctx context.Context, session adksession.Session, e *adksession.Event) error {
	if e.Partial || e.Content == nil {
		return errors.New("Пилот ADK не поддерживает частичные или служебные события истории.")
	}
	m, err := fromContent(e.Content)
	if err != nil {
		return err
	}
	stored := history.FromGoAIMessage(m)
	stored.ID = e.ID
	if e.UsageMetadata != nil {
		stored.Tokens.Input = int(e.UsageMetadata.PromptTokenCount)
		stored.Tokens.Output = int(e.UsageMetadata.CandidatesTokenCount)
	}
	if err := s.rt.in.SessionStore.Append(ctx, []history.Message{stored}); err != nil {
		return err
	}
	if err := s.Service.AppendEvent(ctx, session, e); err != nil {
		return err
	}
	s.rt.added = append(s.rt.added, m)
	// Full-response redaction already happened before this durable append.
	for _, part := range m.Content.Parts {
		switch p := part.(type) {
		case message.TextPart:
			if m.Role == message.RoleAssistant {
				s.rt.text += p.Text
				s.rt.in.Sink.OnTextDelta(stream.TextDeltaEvent{Text: p.Text})
			}
		case message.ToolCallPart:
			s.rt.in.Sink.OnToolCall(stream.ToolCallEvent{ToolCallID: p.ID, ToolName: p.Name, Input: p.Input})
		case message.ToolResultPart:
			event, ok := s.rt.emitted[p.ToolCallID]
			if !ok {
				event = stream.ToolResultEvent{ToolCallID: p.ToolCallID, ToolName: p.ToolName, Output: p.Output}
			}
			s.rt.in.Sink.OnToolResult(event)
		}
	}
	return nil
}

func (r *runtime) loadHistory(stored []history.Message) ([]*genai.Content, error) {
	var contents []*genai.Content
	pending := map[string]string{}
	for _, m := range stored {
		if m.Summary || m.Compacted || len(m.ProviderOptions) != 0 {
			return nil, errors.New("Пилот ADK принимает только новую текстовую историю без сжатия и provider-specific данных.")
		}
		for _, p := range m.Parts {
			if p.Compacted || len(p.ProviderOptions) != 0 || (p.Type != "text" && p.Type != "reasoning" && p.Type != "tool") {
				return nil, errors.New("Пилот ADK не поддерживает этот тип сохранённого содержимого.")
			}
			if p.Type == "tool" && p.Tool == nil {
				return nil, errors.New("adkchat: missing stored tool")
			}
			if p.Tool != nil && (p.Tool.ProviderExecuted || len(p.Tool.OutputProviderOptions) != 0) {
				return nil, errors.New("Пилот ADK не поддерживает provider-executed инструменты.")
			}
		}
		for _, msg := range history.MessageToGoAI(m) {
			c, err := toContent(msg)
			if err != nil {
				return nil, err
			}
			for _, p := range c.Parts {
				if fc := p.FunctionCall; fc != nil {
					if !r.hasTool(fc.Name) || fc.ID == "" || r.seen[fc.ID] {
						return nil, errors.New("Пилот ADK отклонил несовместимую историю инструментов.")
					}
					r.seen[fc.ID] = true
					pending[fc.ID] = fc.Name
				}
				if fr := p.FunctionResponse; fr != nil {
					if pending[fr.ID] != fr.Name || fr.ID == "" {
						return nil, errors.New("adkchat: unmatched stored tool result")
					}
					delete(pending, fr.ID)
				}
			}
			contents = append(contents, c)
		}
	}
	if len(pending) > 0 {
		return nil, errors.New("В истории ADK есть незавершённый вызов с неизвестным результатом. Повтор запрещён; создайте новый диалог.")
	}
	return contents, nil
}
func (r *runtime) hasTool(name string) bool {
	for _, d := range r.in.Capabilities {
		if allowed(d) && d.Path.CanonicalOperation() == name {
			return true
		}
	}
	return false
}

func toContent(m message.Message) (*genai.Content, error) {
	c := &genai.Content{Role: "user"}
	switch m.Role {
	case message.RoleAssistant:
		c.Role = "model"
	case message.RoleUser, message.RoleTool:
	default:
		return nil, errors.New("Пилот ADK не поддерживает системные сообщения в истории.")
	}
	if m.Content.Text != "" {
		c.Parts = append(c.Parts, &genai.Part{Text: m.Content.Text})
	}
	for _, part := range m.Content.Parts {
		switch p := part.(type) {
		case message.TextPart:
			c.Parts = append(c.Parts, &genai.Part{Text: p.Text})
		case message.ReasoningPart:
			if m.Role != message.RoleAssistant {
				return nil, errors.New("adkchat: unexpected reasoning role")
			}
			c.Parts = append(c.Parts, &genai.Part{Text: p.Text, Thought: true})
		case message.ToolCallPart:
			if m.Role != message.RoleAssistant || p.ProviderExecuted {
				return nil, errors.New("adkchat: invalid tool call role")
			}
			args, err := decodeArgs(p.Input)
			if err != nil || args == nil {
				return nil, errors.New("adkchat: tool arguments must be a JSON object")
			}
			c.Parts = append(c.Parts, &genai.Part{FunctionCall: &genai.FunctionCall{ID: p.ID, Name: p.Name, Args: args}})
		case message.ToolResultPart:
			if m.Role != message.RoleTool || p.ProviderExecuted {
				return nil, errors.New("adkchat: invalid tool result role")
			}
			var response map[string]any
			switch out := p.Output.(type) {
			case message.TextOutput:
				response = map[string]any{"output": out.Value}
			case message.ErrorTextOutput:
				response = map[string]any{"error": out.Value}
			default:
				return nil, errors.New("Пилот ADK не поддерживает этот формат результата инструмента.")
			}
			c.Parts = append(c.Parts, &genai.Part{FunctionResponse: &genai.FunctionResponse{ID: p.ToolCallID, Name: p.ToolName, Response: response}})
		default:
			return nil, fmt.Errorf("Пилот ADK не поддерживает содержимое %T.", part)
		}
	}
	if len(c.Parts) == 0 {
		return nil, errors.New("adkchat: empty stored content")
	}
	return c, nil
}

func fromContent(c *genai.Content) (message.Message, error) {
	if c == nil {
		return message.Message{}, errors.New("adkchat: nil content")
	}
	m := message.Message{Role: message.RoleUser}
	switch c.Role {
	case "model":
		m.Role = message.RoleAssistant
	case "user":
	default:
		return m, errors.New("adkchat: unsupported ADK role")
	}
	for _, p := range c.Parts {
		if p == nil {
			return m, errors.New("adkchat: nil part")
		}
		// Compare the whole part with the supported projection so new ADK features
		// cannot disappear silently during persistence or model translation.
		supported := &genai.Part{Text: p.Text, Thought: p.Thought, FunctionCall: p.FunctionCall, FunctionResponse: p.FunctionResponse}
		raw, err := json.Marshal(p)
		if err != nil {
			return m, err
		}
		projection, err := json.Marshal(supported)
		if err != nil {
			return m, err
		}
		if string(raw) != string(projection) {
			return m, errors.New("Пилот ADK не поддерживает вложения, подписи и мультимодальное содержимое.")
		}
		switch {
		case p.FunctionCall != nil:
			if c.Role != "model" || p.Text != "" || p.Thought || p.FunctionResponse != nil || len(p.FunctionCall.PartialArgs) > 0 || p.FunctionCall.WillContinue != nil {
				return m, errors.New("adkchat: invalid function call")
			}
			raw, err := json.Marshal(p.FunctionCall.Args)
			if err != nil {
				return m, err
			}
			m.Content.Parts = append(m.Content.Parts, message.ToolCallPart{ID: p.FunctionCall.ID, Name: p.FunctionCall.Name, Input: raw})
		case p.FunctionResponse != nil:
			if c.Role != "user" || p.Text != "" || p.Thought || len(p.FunctionResponse.Parts) > 0 || p.FunctionResponse.WillContinue != nil || p.FunctionResponse.Scheduling != "" {
				return m, errors.New("adkchat: invalid function response")
			}
			m.Role = message.RoleTool
			var out message.ToolResultOutput
			if text, ok := p.FunctionResponse.Response["output"].(string); ok && len(p.FunctionResponse.Response) == 1 {
				out = message.TextOutput{Value: text}
			} else if text, ok := p.FunctionResponse.Response["error"].(string); ok && len(p.FunctionResponse.Response) == 1 {
				out = message.ErrorTextOutput{Value: text}
			} else {
				return m, errors.New("adkchat: unsupported function response envelope")
			}
			m.Content.Parts = append(m.Content.Parts, message.ToolResultPart{ToolCallID: p.FunctionResponse.ID, ToolName: p.FunctionResponse.Name, Output: out})
		case p.Thought:
			if c.Role != "model" {
				return m, errors.New("adkchat: unexpected thought")
			}
			m.Content.Parts = append(m.Content.Parts, message.ReasoningPart{Text: p.Text})
		default:
			m.Content.Parts = append(m.Content.Parts, message.TextPart{Text: p.Text})
		}
	}
	return m, nil
}
