package chat

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/google/uuid"
)

const (
	legacyRuntimeEnv = "AIRLOCK_ADK_PILOT_AGENT_ID"
	runtimeRoutesEnv = "AIRLOCK_CHAT_RUNTIME_ROUTES"
)

func mustRuntimeRouter() runtimeRouter {
	router, err := newRuntimeRouter(os.Getenv(legacyRuntimeEnv), os.Getenv(runtimeRoutesEnv), registeredRuntimes())
	if err != nil {
		panic(err)
	}
	return router
}

func canonicalAppID(value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil || id.String() != value {
		return uuid.Nil, fmt.Errorf("требуется ненулевой UUID приложения в канонической форме")
	}
	return id, nil
}

func newRuntimeRouter(legacy, routes string, adapters []runtimeAdapter) (runtimeRouter, error) {
	registry := make(map[string]runtimeAdapter, len(adapters))
	for _, adapter := range adapters {
		if adapter.name == "" || adapter.Run == nil || adapter.ValidatePrompt == nil {
			return runtimeRouter{}, fmt.Errorf("chat: incomplete runtime adapter")
		}
		if _, exists := registry[adapter.name]; exists {
			return runtimeRouter{}, fmt.Errorf("chat: duplicate runtime adapter")
		}
		registry[adapter.name] = adapter
	}
	stock, ok := registry["sol"]
	if !ok {
		return runtimeRouter{}, fmt.Errorf("chat: stock runtime is required")
	}
	router := runtimeRouter{stock: stock, routes: make(map[uuid.UUID]runtimeAdapter)}
	if routes != "" {
		if err := router.parseRoutes(routes, registry); err != nil {
			return runtimeRouter{}, fmt.Errorf("%s: %w", runtimeRoutesEnv, err)
		}
	}
	if legacy != "" {
		id, err := canonicalAppID(legacy)
		if err != nil {
			return runtimeRouter{}, fmt.Errorf("%s: %w", legacyRuntimeEnv, err)
		}
		adapter, ok := registry["adk"]
		if !ok {
			return runtimeRouter{}, fmt.Errorf("%s: runtime adk is not registered", legacyRuntimeEnv)
		}
		if existing, ok := router.routes[id]; ok && existing.name != adapter.name {
			return runtimeRouter{}, fmt.Errorf("%s conflicts with %s", runtimeRoutesEnv, legacyRuntimeEnv)
		}
		router.routes[id] = adapter
	}
	return router, nil
}

// Token decoding is deliberate: unmarshalling a map silently accepts duplicate
// JSON keys, which would make a deployment typo choose a different engine.
func (r runtimeRouter) parseRoutes(value string, registry map[string]runtimeAdapter) error {
	decoder := json.NewDecoder(strings.NewReader(value))
	start, err := decoder.Token()
	if err != nil {
		return err
	}
	if start != json.Delim('{') {
		return fmt.Errorf("expected JSON object")
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		value, ok := key.(string)
		if !ok {
			return fmt.Errorf("expected app UUID key")
		}
		id, err := canonicalAppID(value)
		if err != nil {
			return err
		}
		if _, exists := r.routes[id]; exists {
			return fmt.Errorf("duplicate application route")
		}
		var name string
		if err := decoder.Decode(&name); err != nil {
			return err
		}
		adapter, ok := registry[name]
		if !ok {
			return fmt.Errorf("unknown runtime")
		}
		r.routes[id] = adapter
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return fmt.Errorf("unexpected trailing input")
	}
	return nil
}
