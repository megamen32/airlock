package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/airlockrun/agentsdk/chatruntime"
	"github.com/airlockrun/agentsdk/wire"
	"github.com/airlockrun/airlock/service/capabilities"
	"github.com/airlockrun/sol"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

const routeApp = "11111111-1111-4111-8111-11111111111a"
const otherRouteApp = "11111111-1111-4111-8111-11111111111b"

func TestRuntimeRoutesStrictConfig(t *testing.T) {
	for _, tc := range []struct{ legacy, routes string }{
		{"invalid", ""}, {uuid.Nil.String(), ""}, {strings.ToUpper(routeApp), ""},
		{strings.ReplaceAll(routeApp, "-", ""), ""}, {" " + routeApp, ""},
		{"", " "}, {"", "null"}, {"", "[]"}, {"", `"adk"`}, {"", "42"},
		{"", "{"}, {"", `{} {}`}, {"", `{} garbage`},
		{"", `{"invalid":"adk"}`}, {"", fmt.Sprintf(`{%q:"adk"}`, uuid.Nil.String())},
		{"", fmt.Sprintf(`{%q:"adk"}`, strings.ToUpper(routeApp))},
		{"", fmt.Sprintf(`{%q:"adk"}`, strings.ReplaceAll(routeApp, "-", ""))},
		{"", fmt.Sprintf(`{%q:"unknown"}`, routeApp)},
		{"", fmt.Sprintf(`{%q:"ADK"}`, routeApp)},
		{"", fmt.Sprintf(`{%q:null}`, routeApp)},
		{"", fmt.Sprintf(`{%q:[]}`, routeApp)},
		{"", fmt.Sprintf(`{%q:{"engine":"adk"}}`, routeApp)},
		{"", fmt.Sprintf(`{%q:"adk",%q:"sol"}`, routeApp, routeApp)},
		{"", fmt.Sprintf(`{%q:"adk","11111111-1111-4111-8111-11111111111\u0061":"adk"}`, routeApp)},
		{routeApp, fmt.Sprintf(`{%q:"sol"}`, routeApp)},
	} {
		t.Run(tc.legacy+"/"+tc.routes, func(t *testing.T) {
			if _, err := newRuntimeRouter(tc.legacy, tc.routes, registeredRuntimes()); err == nil {
				t.Fatal("invalid configuration accepted (must never fall back)")
			}
		})
	}
}

func TestRuntimeRoutesDefaultsLegacyAndMappings(t *testing.T) {
	for _, tc := range []struct {
		name, legacy, routes, app, want string
	}{
		{"default", "", "", routeApp, "sol"},
		{"empty mapping", "", "{}", routeApp, "sol"},
		{"legacy", routeApp, "", routeApp, "adk"},
		{"legacy unrelated app", routeApp, "", otherRouteApp, "sol"},
		{"mapping", "", fmt.Sprintf(`{%q:"adk",%q:"sol"}`, routeApp, otherRouteApp), routeApp, "adk"},
		{"explicit stock", "", fmt.Sprintf(`{%q:"sol"}`, routeApp), routeApp, "sol"},
		{"same legacy route", routeApp, fmt.Sprintf(`{%q:"adk"}`, routeApp), routeApp, "adk"},
		{"both opt-ins", routeApp, fmt.Sprintf(`{%q:"adk"}`, otherRouteApp), otherRouteApp, "adk"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router, err := newRuntimeRouter(tc.legacy, tc.routes, registeredRuntimes())
			if err != nil {
				t.Fatal(err)
			}
			selected, err := router.preflight(capabilities.Scope{AgentID: uuid.MustParse(tc.app)}, wire.PromptInput{}, zap.NewNop())
			if err != nil || selected.name != tc.want {
				t.Fatalf("selected %s, err=%v", selected.name, err)
			}
		})
	}
}

func TestRuntimeSnapshotAndThirdAdapter(t *testing.T) {
	failure := errors.New("third engine failed")
	preflights, runs := 0, 0
	adapters := append(registeredRuntimes(), runtimeAdapter{
		name: "third", engine: "third", version: "test",
		ValidatePrompt: func(wire.PromptInput) error { preflights++; return nil },
		Run:            func(context.Context, chatruntime.Input) (*sol.RunResult, error) { runs++; return nil, failure },
	})
	router, err := newRuntimeRouter("", fmt.Sprintf(`{%q:"third"}`, routeApp), adapters)
	if err != nil {
		t.Fatal(err)
	}
	// Mutating caller-owned registration storage cannot change the snapshot.
	adapters[len(adapters)-1] = stockRuntime()
	selected, err := router.preflight(capabilities.Scope{AgentID: uuid.MustParse(routeApp)}, wire.PromptInput{}, zap.NewNop())
	if err != nil || selected.name != "third" || preflights != 1 {
		t.Fatalf("third engine preflight: %s, %v", selected.name, err)
	}
	if result, err := selected.Run(t.Context(), chatruntime.Input{}); result != nil || !errors.Is(err, failure) || runs != 1 {
		t.Fatalf("failure changed or fell back: result=%v err=%v runs=%d", result, err, runs)
	}
}

func TestRuntimeEnvironmentIsStartupOnly(t *testing.T) {
	t.Setenv(legacyRuntimeEnv, routeApp)
	t.Setenv(runtimeRoutesEnv, "")
	router := mustRuntimeRouter()
	t.Setenv(legacyRuntimeEnv, otherRouteApp)
	t.Setenv(runtimeRoutesEnv, `{"invalid":"unknown"}`)
	for app, want := range map[string]string{routeApp: "adk", otherRouteApp: "sol"} {
		selected, err := router.preflight(capabilities.Scope{AgentID: uuid.MustParse(app)}, wire.PromptInput{}, zap.NewNop())
		if err != nil || selected.name != want {
			t.Fatalf("environment changed running router: %s %v", selected.name, err)
		}
	}
	defer func() {
		if recover() == nil {
			t.Fatal("bad startup configuration must panic")
		}
	}()
	mustRuntimeRouter()
}

func TestRuntimeAdapterValidation(t *testing.T) {
	for _, adapters := range [][]runtimeAdapter{
		nil,
		{stockRuntime(), stockRuntime()},
		{stockRuntime(), {name: "broken"}},
	} {
		if _, err := newRuntimeRouter("", "", adapters); err == nil {
			t.Fatal("invalid registry accepted")
		}
	}
}

func TestThirdRuntimePreflightAndPanicBoundary(t *testing.T) {
	failure := errors.New("rejected before preparation")
	for _, panics := range []bool{false, true} {
		adapter := runtimeAdapter{name: "third", engine: "third", Run: stockRuntime().Run, ValidatePrompt: func(wire.PromptInput) error {
			if panics {
				panic("private panic payload")
			}
			return failure
		}}
		router, err := newRuntimeRouter("", fmt.Sprintf(`{%q:"third"}`, routeApp), append(registeredRuntimes(), adapter))
		if err != nil {
			t.Fatal(err)
		}
		// Nil dependencies prove both catalog and PrepareChat remain unreachable.
		svc := &Service{runtimes: router, logger: zap.NewNop()}
		_, err = svc.run(t.Context(), capabilities.Scope{AgentID: uuid.MustParse(routeApp)}, wire.PromptInput{}, nil)
		if panics {
			if err == nil || err.Error() != "chat runtime panicked" {
				t.Fatalf("panic boundary lost: %v", err)
			}
		} else if !errors.Is(err, failure) {
			t.Fatalf("preflight rejection lost: %v", err)
		}
	}
}
