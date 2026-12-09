package db

import (
	"fmt"
	"testing"
	"time"
)

// A company scope that names an FQDN (not its registrable root) attributes the
// assets whose exact host is that FQDN: subdomains, services and endpoints.
// This is the HMS/www/igi case, where the operator enters www.example.com or
// igi-uat.test.example.com and the asset's root_domain is example.com.
func TestCompanyScopeFQDNAttribution(t *testing.T) {
	d, as, cs := testSetup(t)
	defer d.Close()

	stamp := time.Now().UnixNano()
	root := fmt.Sprintf("fqdn-%d.test", stamp)
	host := "hms-uat." + root
	otherHost := "igi." + root

	parent, _, err := cs.UpsertCompany(fmt.Sprintf("FQDN Parent %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	child, _, err := cs.UpsertCompany(fmt.Sprintf("FQDN Child %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := cs.UpsertCompany(fmt.Sprintf("FQDN Other %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.Exec(`DELETE FROM assets WHERE root_domain = $1 OR domain = $1 OR domain = $2 OR domain = $3`, root, host, otherHost)
		cleanupCompany(d, parent)
		cleanupCompany(d, child)
		cleanupCompany(d, other)
	})

	for company, scope := range map[int64]string{parent: root, child: host, other: otherHost} {
		if added, _, invalid, errs := cs.AddScope(company, []string{scope}, "test", true); added != 1 || invalid != 0 {
			t.Fatalf("add scope %s to %d: added=%d invalid=%d errs=%v", scope, company, added, invalid, errs)
		}
	}

	companyOf := func(id int64, label string) *int64 {
		t.Helper()
		var got *int64
		if err := d.QueryRow(`SELECT company_id FROM assets WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		return got
	}
	want := func(id int64, company int64, label string) {
		t.Helper()
		if got := companyOf(id, label); got == nil || *got != company {
			t.Fatalf("%s: company = %v, want %d", label, got, company)
		}
	}

	// Insert-time attribution: the exact host matches the child scope, not the
	// parent's registrable root.
	subID, err := as.UpsertSubdomain(UpsertSubdomainReq{Domain: host})
	if err != nil {
		t.Fatal(err)
	}
	want(subID, child, "subdomain at insert time")

	svcID, err := as.UpsertHTTPService(UpsertHTTPServiceReq{URL: "https://" + host + "/login"})
	if err != nil {
		t.Fatal(err)
	}
	want(svcID, child, "http service at insert time")

	epID, err := as.UpsertEndpoint(UpsertEndpointReq{URL: "https://" + host + "/api/v1/login", Method: "POST"})
	if err != nil {
		t.Fatal(err)
	}
	want(epID, child, "endpoint at insert time")

	// A sibling FQDN is owned by its own scope, never by the child scope.
	otherSubID, err := as.UpsertSubdomain(UpsertSubdomainReq{Domain: otherHost})
	if err != nil {
		t.Fatal(err)
	}
	want(otherSubID, other, "sibling subdomain")

	// The parent root asset still matches the parent's root scope.
	rootID, err := as.UpsertRootDomain(UpsertRootDomainReq{Domain: root})
	if err != nil {
		t.Fatal(err)
	}
	want(rootID, parent, "root domain asset")

	// Recompute rebuilds the same ownership from scratch.
	for _, id := range []int64{subID, svcID, epID, otherSubID, rootID} {
		if _, err := d.Exec(`UPDATE assets SET company_id = NULL, company_source = 'scope' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := cs.RecomputeAttribution(); err != nil {
		t.Fatal(err)
	}
	want(subID, child, "subdomain after recompute")
	want(svcID, child, "http service after recompute")
	want(epID, child, "endpoint after recompute")
	want(otherSubID, other, "sibling subdomain after recompute")
	want(rootID, parent, "root domain asset after recompute")
}

// A scope for one FQDN must not attribute a sibling host: matching is exact
// equality on the asset's host or root domain, not a suffix.
func TestCompanyScopeFQDNIsNotASuffixMatch(t *testing.T) {
	d, as, cs := testSetup(t)
	defer d.Close()

	stamp := time.Now().UnixNano()
	root := fmt.Sprintf("exact-%d.test", stamp)
	scopeHost := "www." + root
	otherHost := "igi." + root

	company, _, err := cs.UpsertCompany(fmt.Sprintf("FQDN Exact %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.Exec(`DELETE FROM assets WHERE domain = $1 OR domain = $2 OR root_domain = $3`, scopeHost, otherHost, root)
		cleanupCompany(d, company)
	})
	if added, _, _, errs := cs.AddScope(company, []string{scopeHost}, "test", true); added != 1 {
		t.Fatalf("add scope: added=%d errs=%v", added, errs)
	}

	otherID, err := as.UpsertSubdomain(UpsertSubdomainReq{Domain: otherHost})
	if err != nil {
		t.Fatal(err)
	}
	var got *int64
	if err := d.QueryRow(`SELECT company_id FROM assets WHERE id = $1`, otherID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("sibling %s attributed to %d by a %s scope", otherHost, *got, scopeHost)
	}
}

// ResolveCompanyForAsset mirrors the recompute rule at insert time; the
// root-domain-only form stays a compatibility wrapper.
func TestResolveCompanyForAssetFQDN(t *testing.T) {
	d, _, cs := testSetup(t)
	defer d.Close()

	stamp := time.Now().UnixNano()
	root := fmt.Sprintf("resolve-fqdn-%d.test", stamp)
	host := "api." + root
	company, _, err := cs.UpsertCompany(fmt.Sprintf("Resolve FQDN %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupCompany(d, company) })
	if added, _, _, errs := cs.AddScope(company, []string{host}, "test", true); added != 1 {
		t.Fatalf("add scope: added=%d errs=%v", added, errs)
	}

	got, err := cs.ResolveCompanyForAsset(host, root, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || *got != company {
		t.Fatalf("ResolveCompanyForAsset = %v, want %d", got, company)
	}
	// The two-argument wrapper takes the host as the root and still matches.
	got, err = cs.ResolveCompanyWithICP(host, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || *got != company {
		t.Fatalf("ResolveCompanyWithICP = %v, want %d", got, company)
	}
	// A different registrable root does not match.
	got, err = cs.ResolveCompanyWithICP(root, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("ResolveCompanyWithICP(%s) = %v, want nil", root, *got)
	}
}
