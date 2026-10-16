package chat

import (
	"github.com/airlockrun/agentsdk/chatruntime"
	"github.com/airlockrun/agentsdk/wire"
	"github.com/airlockrun/airlock/service/adkchat"
)

func stockRuntime() runtimeAdapter {
	return runtimeAdapter{name: "sol", engine: "sol", ValidatePrompt: func(wire.PromptInput) error { return nil }, Run: chatruntime.Run}
}

// Add an adapter and one registration here; auth/API/service flow stays neutral.
// This is a per-service immutable registry, not a mutable global or orchestrator.
func registeredRuntimes() []runtimeAdapter {
	return []runtimeAdapter{
		stockRuntime(),
		{name: "adk", engine: "google-adk", version: "v2.6.0", ValidatePrompt: adkchat.ValidatePrompt, Run: adkchat.Run},
	}
}
