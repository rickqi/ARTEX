package intercept

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// Regression tests for #133/#137: a CORS test carries the foreign origin in an
// Origin or Referer request header. The value names the page a request claims
// to come from, not the host the client dials; before the fix the gate read it
// as a target, opened an approval for an unresolvable name (evil.invalid,
// cross.test-cignacmb.com), and the approval could never pin an address
// (ErrTargetPinEmpty), so the command stayed pending.

func declaredCommand(cmd string) []byte {
	b, _ := json.Marshal(command(cmd))
	return b
}

// The declared targets of a call never include an Origin/Referer header value,
// while the real request URL and a host literally named origin are kept.
func TestDeclaredTargetsIgnoreOriginRefererHeaderValues(t *testing.T) {
	for _, c := range []struct {
		name string
		cmd  string
		want []string
	}{
		{"Origin, single quotes", `curl -sk -H 'Origin: https://evil.invalid' https://igi-uat.example.com/igi-edge-web/api/v1/thirdParty/XiErDun/login`,
			[]string{"https://igi-uat.example.com/igi-edge-web/api/v1/thirdParty/XiErDun/login"}},
		{"Origin, double quotes", `curl -H "Origin: https://evil.invalid" https://t.example/`, []string{"https://t.example/"}},
		{"Origin, no space", `curl -H 'origin:https://evil.invalid' https://t.example/`, []string{"https://t.example/"}},
		{"Origin, null", `curl -H 'Origin: null' https://t.example/`, []string{"https://t.example/"}},
		{"Origin, long header flag", `curl --header 'Origin: https://evil.invalid' https://t.example/`, []string{"https://t.example/"}},
		{"Origin, --header=", `curl --header=Origin:https://evil.invalid https://t.example/`, []string{"https://t.example/"}},
		{"Referer", `curl -H "Referer: https://cross.test.example/x" https://t.example/`, []string{"https://t.example/"}},
		{"curl -e", `curl -e https://evil.invalid https://t.example/`, []string{"https://t.example/"}},
		{"curl -e quoted", `curl -e 'https://evil.invalid' https://t.example/`, []string{"https://t.example/"}},
		{"curl --referer=", `curl --referer=https://evil.invalid https://t.example/`, []string{"https://t.example/"}},
		{"host literally named origin", `curl http://origin:8080/x`, []string{"http://origin:8080/x"}},
		{"host literally named referer", `curl http://referer:9090/x`, []string{"http://referer:9090/x"}},
	} {
		input := declaredCommand(c.cmd)
		if got := extractDeclared("Bash", input).urls; !slices.Equal(got, c.want) {
			t.Errorf("%s: urls = %q, want %q", c.name, got, c.want)
		}
		for _, tg := range ExtractTargets("Bash", input) {
			if strings.Contains(tg.Host, "evil.invalid") || strings.Contains(tg.Host, "cross.test.example") {
				t.Errorf("%s: header value read as a target: %+v", c.name, tg)
			}
		}
	}
}

// The whole call passes when the real target is pinned, whatever the origin
// header names; the header name is not even looked up.
func TestOriginRefererHeaderValueOpensNoApproval(t *testing.T) {
	for _, c := range []struct{ name, cmd string }{
		{"Origin", `curl -sk -H 'Origin: https://evil.invalid' https://igi-uat.example.com/igi-edge-web/api/v1/thirdParty/XiErDun/login`},
		{"Referer", `curl -sk -H "Referer: https://cross.test.example/x" https://igi-uat.example.com/igi-edge-web/api/v1/thirdParty/XiErDun/login`},
		{"Origin resolves but is not dialled", `curl -H 'Origin: https://cross.test.example' https://igi-uat.example.com/`},
		{"curl -e", `curl -e https://evil.invalid https://igi-uat.example.com/`},
	} {
		g := newGate(t)
		// The header name answers, but that must not make it a target either.
		g.res.set("cross.test.example", "198.51.100.9")
		g.res.set("evil.invalid", "198.51.100.8")
		g.res.set("igi-uat.example.com", "203.0.113.7")
		g.pin("igi-uat.example.com", 443, "203.0.113.7")
		g.passes(c.name, g.check("Bash", bashCall(c.cmd)))
		for _, host := range []string{"evil.invalid", "cross.test.example"} {
			if n := g.res.lookups(host); n != 0 {
				t.Errorf("%s: %s was resolved %d times, want 0", c.name, host, n)
			}
		}
	}
}

// Redaction only removes the header value: the real target is still gated and
// still opens exactly one request when it has no pin.
func TestRealTargetStillGatedWithOriginHeader(t *testing.T) {
	g := newGate(t)
	g.res.set("igi-uat.example.com", "203.0.113.7")
	req := g.requests("unpinned real target", g.check("Bash", bashCall(
		`curl -sk -H 'Origin: https://evil.invalid' https://igi-uat.example.com/x`)))
	if req.Host != "igi-uat.example.com" || req.Port != 443 || req.Reason != "no_pin" {
		t.Fatalf("request = %+v, want the real target by name", req)
	}
	if g.res.lookups("evil.invalid") != 0 {
		t.Fatalf("the origin header name was resolved")
	}
}

// A block rule on the real target still applies when the call carries an
// Origin header: redaction does not skip the address checks.
func TestBlockRulesStillApplyWithOriginHeader(t *testing.T) {
	g := newGate(t)
	g.res.set("app.example.com", "10.0.0.5")
	g.pin("app.example.com", 443, "10.0.0.5")
	g.store.rules = []db.AssetInterceptRule{{Enabled: true, Kind: "exact_ip", Pattern: "10.0.0.5"}}
	g.blocked("blocked address behind an Origin header", TargetRuleBlocked, g.check("Bash", bashCall(
		`curl -H 'Origin: https://evil.invalid' https://app.example.com/`)))
}

// A host literally named origin is a dialled target, not a header value.
func TestHostNamedOriginStillGated(t *testing.T) {
	g := newGate(t)
	req := g.requests("host named origin", g.check("Bash", bashCall(`curl http://origin:8080/x`)))
	if req.Host != "origin" || req.Port != 8080 {
		t.Fatalf("request = %+v, want origin:8080", req)
	}
}

// A URL outside a header is still a target even when an Origin header is
// present: only the header value is redacted.
func TestURLOutsideHeaderStillGated(t *testing.T) {
	g := newGate(t)
	v := g.check("Bash", bashCall(
		`curl -H 'Origin: https://evil.invalid' https://one.example.com https://two.example.com`))
	if v.res.Code != "" || len(v.reqs) != 2 {
		t.Fatalf("requests=%+v result=%+v, want the two real targets", v.reqs, v.res)
	}
	hosts := []string{v.reqs[0].Host, v.reqs[1].Host}
	slices.Sort(hosts)
	if !slices.Equal(hosts, []string{"one.example.com", "two.example.com"}) {
		t.Fatalf("hosts = %v, want the two real targets", hosts)
	}
}
