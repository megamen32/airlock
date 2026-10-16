package chat

import (
	"context"

	"github.com/airlockrun/agentsdk/chatruntime"
	"github.com/airlockrun/agentsdk/wire"
	"github.com/airlockrun/airlock/service/capabilities"
	"github.com/airlockrun/sol"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// runtimeAdapter consumes host-prepared input. Each engine still owns its model,
// tool, history and event adaptation; registration is not universal compatibility.
type runtimeAdapter struct {
	name, engine, version string
	ValidatePrompt        func(wire.PromptInput) error
	Run                   func(context.Context, chatruntime.Input) (*sol.RunResult, error)
}

// runtimeRouter is a private startup snapshot, never mutated during invocation.
// Its zero value preserves stock chat for internal callers. Change routes only
// with fresh conversations: this does not migrate history or serialize writers.
type runtimeRouter struct {
	stock  runtimeAdapter
	routes map[uuid.UUID]runtimeAdapter
}

// preflight selects once, from the admitted scope only, before catalogue/history
// preparation. The returned adapter remains bound through Run, even across waits.
func (r runtimeRouter) preflight(scope capabilities.Scope, input wire.PromptInput, logger *zap.Logger) (runtimeAdapter, error) {
	selected := r.stock
	if selected.Run == nil {
		selected = stockRuntime()
	}
	if routed, ok := r.routes[scope.AgentID]; ok {
		selected = routed
	}
	if selected.name != "sol" {
		logger.Info("selected native chat runtime", zap.String("engine", selected.engine), zap.String("version", selected.version), zap.String("agent_id", scope.AgentID.String()), zap.String("run_id", scope.RunID.String()))
	}
	return selected, selected.ValidatePrompt(input)
}
