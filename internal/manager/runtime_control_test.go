package manager

import "testing"

func TestRuntimeControl(t *testing.T) {
	for _, p := range []runtimeParams{{"id", "base", "nav\nreload"}, {"id", "status", "x"}, {"id", "term", "60001"}, {"id", "reload", ""}} {
		if p.line() != "" {
			t.Fatal(p)
		}
	}
	if runtimeCLI([]string{"term", "id", "-60001"}, true) != 2 {
		t.Fatal("expected usage error")
	}
	c := &controller{calls: make(chan engineCall)}
	m := manager{externalConfigs: map[string]externalConfiguration{"id": {Path: "layout"}}, states: map[string]*configState{"layout": {process: &processState{control: c}}}}
	target := m.runtimeTarget([]byte(`{"configuration_id":"id","action":"term","value":"-15"}`))
	go func() {
		call := <-c.calls
		call.response <- engineReply{OK: call.line == "term -15", Status: runtimeStatus{TermOffset: -15}}
	}()
	r := target.result.(runtimeTarget).execute(t.Context())
	if r.err != nil || r.result.(runtimeStatus).TermOffset != -15 {
		t.Fatal(r)
	}
}
