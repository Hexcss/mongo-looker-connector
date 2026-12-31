package registry

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
)

type testDNS struct {
	txt  []string
	addr string
}

func (d *testDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	if name != "_mlc.reports.company.com." {
		return nil, errors.New("unexpected DNS name")
	}
	return d.txt, nil
}
func (d *testDNS) LookupNetIP(_ context.Context, _, _ string) ([]netip.Addr, error) {
	if d.addr == "" {
		return nil, &net.DNSError{IsNotFound: true}
	}
	return []netip.Addr{netip.MustParseAddr(d.addr)}, nil
}

func TestRejectAmbiguousOrPrivateOrigins(t *testing.T) {
	for _, s := range []string{"http://test.org", "https://user:test@host.org", "https://host.org/abc", "https://host.org?key=x", "https://host.org#x", "https://host.org:443", "https://host.org\\@private.com", "https://host..org", "https://127.1", "https://10.0.0.1", "https://169.254.169.254", "https://[::1]", "https://host.internal", "https://foo.local", "https://a.localhost", "https://localhost", "https://host.org.", "https://foo.invalid", "https://bad_.com", "https://foo.test", "https://bücher.com", "https://xn--bad.com"} {
		if _, err := Origin(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	if got, err := Origin("https://Reports.COMPANY.com/"); err != nil || got != "https://reports.company.com" {
		t.Fatal(got, err)
	}
}
func TestRegistrationLifecycle(t *testing.T) {
	ctx := t.Context()
	s, err := Local(t.TempDir() + "/data")
	if err != nil {
		t.Fatal(err)
	}
	dns := &testDNS{addr: "8.8.8.8"}
	r := Registry{Store: s, DNS: dns}
	entry, err := New("https://reports.company.com/")
	if err != nil {
		t.Fatal(err)
	}
	second, _ := New(entry.Origin)
	if second.ID == entry.ID || entry.TXT() == second.TXT() {
		t.Fatal("reused challenge")
	}
	if err = r.Submit(ctx, entry); !errors.Is(err, ErrProof) {
		t.Fatal("missing proof accepted", err)
	}
	if list, err := r.List(ctx); err != nil || len(list) != 0 {
		t.Fatal("unverified write", list, err)
	}
	dns.txt = []string{entry.TXT()}
	if err = r.Submit(ctx, second); !errors.Is(err, ErrProof) {
		t.Fatal("other claim accepted")
	}
	dns.addr = "10.0.0.1"
	if err = r.Submit(ctx, entry); !errors.Is(err, ErrProof) {
		t.Fatal("private address accepted")
	}
	dns.addr = "8.8.8.8"
	for range 2 {
		if err = r.Submit(ctx, entry); err != nil {
			t.Fatal(err)
		}
	}
	if list, err := r.Approved(ctx); err != nil || len(list) != 0 {
		t.Fatal("pending in package")
	}
	dns.txt = nil
	if err = r.Decide(ctx, entry.ID, entry.Origin, true); !errors.Is(err, ErrProof) {
		t.Fatal("stale confirmation")
	}
	dns.txt = []string{entry.TXT()}
	if err = r.Decide(ctx, entry.ID, "https://other.company.com", true); err == nil {
		t.Fatal("origin mismatch")
	}
	if err = r.Decide(ctx, entry.ID, entry.Origin, true); err != nil {
		t.Fatal(err)
	}
	if list, err := r.Approved(ctx); err != nil || len(list) != 1 || list[0] != entry {
		t.Fatal("missing approval", err)
	}
	dns.txt = nil
	if _, err = r.Approved(ctx); !errors.Is(err, ErrProof) {
		t.Fatal("stale proof packaged")
	}
	if err = r.Decide(ctx, entry.ID, entry.Origin, false); err != nil {
		t.Fatal(err)
	}
	dns.txt = []string{entry.TXT()}
	if err = r.Decide(ctx, entry.ID, entry.Origin, true); err == nil {
		t.Fatal("revocation overwritten")
	}
	if list, err := r.Approved(ctx); err != nil || len(list) != 0 {
		t.Fatal("revoked in package")
	}
	if _, err = r.Status(ctx, "../approvals"); err == nil {
		t.Fatal("path traversal")
	}
}
