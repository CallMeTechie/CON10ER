package server

import (
	"testing"

	"github.com/callmetechie/con10er/internal/api"
)

// TestAssistantSettingsPerTenant: emergency stop, what the assistant may do,
// execution rules and maintenance windows belong to each tenant; its
// administrators change their own, the connection stays the operator's.
func TestAssistantSettingsPerTenant(t *testing.T) {
	f := newTenantFixture(t)
	// The emergency stop of tenant A does not stop tenant B.
	var st api.AssistantStatus
	if code := f.adminA.do("PUT", "/assistant/enabled", api.SetAssistantEnabledJSONBody{Enabled: false}, &st); code != 200 || st.Enabled {
		t.Fatalf("stop A: %d %+v", code, st)
	}
	f.adminB.do("GET", "/assistant/status", nil, &st)
	if !st.Enabled {
		t.Fatalf("B stopped by A")
	}
	f.adminA.do("GET", "/assistant/status", nil, &st)
	if st.Enabled {
		t.Fatalf("A not stopped")
	}
	// Levels and access per tenant.
	var s api.AssistantSettings
	if code := f.adminA.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{Access: ptr(api.AssistantAccessRead), ExpiryMinutes: ptr(45)}, &s); code != 200 ||
		s.Access != api.AssistantAccessRead || s.ExpiryMinutes != 45 {
		t.Fatalf("A settings: %d %+v", code, s)
	}
	f.adminB.do("GET", "/assistant/settings", nil, &s)
	if s.Access != api.AssistantAccessPropose || s.ExpiryMinutes != 30 {
		t.Fatalf("B settings changed by A: %+v", s)
	}
	// The connection is the operator's.
	if code := f.adminA.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ProviderUrl: ptr("https://example.org")}, nil); code != 403 {
		t.Fatalf("tenant admin changes the provider: %d", code)
	}
	if code := f.adminA.do("POST", "/assistant/models", api.AssistantModelsRequest{}, nil); code != 403 {
		t.Fatalf("tenant admin lists models: %d", code)
	}
	if code := f.admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{Model: ptr("modell-x")}, &s); code != 200 || s.Model != "modell-x" {
		t.Fatalf("operator sets the model: %+v", s)
	}
	f.adminA.do("GET", "/assistant/settings", nil, &s)
	if s.Model != "modell-x" || s.Access != api.AssistantAccessRead {
		t.Fatalf("A after the operator's change: %+v", s)
	}
	// Execution rules.
	var r api.AssistantRules
	if code := f.adminA.do("PUT", "/assistant/rules", api.AssistantRulesUpdate{DailyLimit: ptr(7)}, &r); code != 200 || r.DailyLimit != 7 {
		t.Fatalf("A rules: %d %+v", code, r)
	}
	f.adminB.do("GET", "/assistant/rules", nil, &r)
	if r.DailyLimit == 7 {
		t.Fatalf("B rules changed by A")
	}
	// Maintenance windows: own list, the same name in another tenant.
	req := api.MaintenanceWindowRequest{Name: "Nacht", Start: "23:00", End: "01:00",
		Weekdays: []api.MaintenanceWindowRequestWeekdays{"mon"}}
	var w api.MaintenanceWindow
	if code := f.adminA.do("POST", "/assistant/windows", req, &w); code != 201 {
		t.Fatalf("A window: %d", code)
	}
	if code := f.adminB.do("POST", "/assistant/windows", req, nil); code != 201 {
		t.Fatalf("B window with the same name: %d", code)
	}
	var list []api.MaintenanceWindow
	f.adminB.do("GET", "/assistant/windows", nil, &list)
	if len(list) != 1 || list[0].Id == w.Id {
		t.Fatalf("B windows: %+v", list)
	}
	if code := f.adminB.do("DELETE", "/assistant/windows/"+w.Id, nil, nil); code != 404 {
		t.Fatalf("B deletes A's window: %d", code)
	}
}
