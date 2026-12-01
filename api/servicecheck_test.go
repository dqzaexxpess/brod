package api_test

import (
	"context"
	"net/http/httptest"
	"testing"

	"brod/aggregator"
	"brod/api"
	"brod/core"
	"brod/engine"
	"brod/internal/testport"
	"brod/nodeopts"
	"brod/prober"
)

func TestServiceCheckEndpoint(t *testing.T) {
	nodeopts.AllowTypeForTests(t, "direct")
	c, err := core.New(core.Config{StateDir: t.TempDir(), AppPort: testport.Next(), LogLevel: "error", Manual: true, SeedSources: []aggregator.Source{},
		NetID: func() string { return "net1" },
		ServiceCheck: func(context.Context, *engine.Probe) prober.ServiceReport {
			return prober.ServiceReport{IP: "203.0.113.7", Country: "DE", IPType: prober.IPKindInfo{Kind: prober.IPDatacenter},
				Services: []prober.ServiceResult{{ID: "netflix", Name: "Netflix", Status: prober.SvcLimited, Detail: "только оригиналы"}}}
		}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	srv := httptest.NewServer(api.New(c, "test").Handler(false))
	t.Cleanup(srv.Close)
	user := client{t: t, base: srv.URL, tok: c.APIToken()}

	user.expect(404, "POST", "/v1/service-check", nil) // активного выхода нет
	tok := user.ok("POST", "/v1/tokens", map[string]string{"name": "myapp"})["token"].(string)
	(client{t: t, base: srv.URL, tok: tok}).expect(403, "POST", "/v1/service-check", nil)

	a := addDirectNode(t, c, "a")
	user.ok("POST", "/v1/nodes/"+a+"/connect", nil)
	code, body := user.do("POST", "/v1/service-check", nil)
	if code == 200 {
		r := user.ok("POST", "/v1/service-check", nil)
		svcs, _ := r["services"].([]any)
		it, _ := r["ip_type"].(map[string]any)
		if r["ip"] != "203.0.113.7" || len(svcs) != 1 || it["kind"] != "datacenter" || r["note"] == nil {
			t.Fatalf("ответ: %v", r)
		}
	} else if code != 500 {
		t.Fatalf("без работающего outbound ждём понятную ошибку: %d %s", code, body)
	}
}
