package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/sandbox"
)

// WebFetch through the recording proxy dials the proxy's loopback address. The
// sandbox dialer must not apply the task scope to that hop (it would deny
// 127.0.0.1 as loopback), while the target URL is still checked by the tool
// wrapper and the proxy still owns the target connection.
func TestSandboxedWebFetchDialsConfiguredProxy(t *testing.T) {
	requireSandboxForTest(t)
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("PROXY_HOP_OK " + r.URL.String())) //nolint:errcheck
	}))
	t.Cleanup(proxy.Close)

	on := true
	task, err := d.CreateTaskWithOptions("proxy hop probe", "prove WebFetch can reach its recording proxy while the sandbox policy still checks the target", db.TaskCreateOptions{TargetGate: &on})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	taskID := fmt.Sprint(task.ID)
	scope := gatedScope(t, d, taskID)

	ctx := intercept.WithTargetScope(t.Context(), scope)
	ctx = WithSandboxRunInfo(ctx, SandboxRunInfo{
		TaskID:       taskID,
		ScopeDomains: []string{"scoped.example"},
		ScopeCIDRs:   []string{"203.0.113.5/32"},
	})
	ctx = sandbox.WithResolver(ctx, offlineResolver(map[string]string{"scoped.example": "203.0.113.5"}))

	body, isErr := callWebFetch(t, ctx, proxy.URL, "http://scoped.example/ok")
	if isErr || !strings.Contains(body, "PROXY_HOP_OK") || !strings.Contains(body, "scoped.example/ok") {
		t.Fatalf("WebFetch through the configured proxy: isError=%v body=%q, want the proxy response", isErr, body)
	}
}

// The proxy hop bypass must not become a target bypass: a URL outside the task
// scope is still refused before any request reaches the proxy.
func TestSandboxedWebFetchProxyStillChecksTarget(t *testing.T) {
	requireSandboxForTest(t)
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })

	hit := false
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		_, _ = w.Write([]byte("SHOULD_NOT_BE_REACHED")) //nolint:errcheck
	}))
	t.Cleanup(proxy.Close)

	on := true
	task, err := d.CreateTaskWithOptions("proxy target probe", "prove the proxy hop does not bypass the target scope", db.TaskCreateOptions{TargetGate: &on})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	taskID := fmt.Sprint(task.ID)
	scope := gatedScope(t, d, taskID)

	ctx := intercept.WithTargetScope(t.Context(), scope)
	ctx = WithSandboxRunInfo(ctx, SandboxRunInfo{
		TaskID:       taskID,
		ScopeDomains: []string{"scoped.example"},
		ScopeCIDRs:   []string{"203.0.113.5/32"},
	})
	ctx = sandbox.WithResolver(ctx, offlineResolver(map[string]string{
		"scoped.example": "203.0.113.5",
		"evil.example":   "203.0.113.66",
	}))

	body, isErr := callWebFetch(t, ctx, proxy.URL, "http://evil.example/secret")
	if !isErr || !strings.Contains(body, "sandbox WebFetch blocked") {
		t.Fatalf("out-of-scope target through the proxy: isError=%v body=%q, want sandbox WebFetch blocked", isErr, body)
	}
	if hit {
		t.Fatalf("the proxy received a request for an out-of-scope target")
	}
}
