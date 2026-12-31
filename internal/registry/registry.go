// Package registry records DNS-verified requests separately from publisher decisions.
package registry

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

var (
	ErrProof   = errors.New("keep the exact TXT record in public DNS and point the reporting hostname at a public address")
	ErrUnknown = errors.New("unknown registration")
	idPattern  = regexp.MustCompile("^[0-9a-f]{32}$")
	hostname   = regexp.MustCompile("^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\\.)+[a-z]{2,63}$")
)

func Origin(value string) (string, error) {
	const prefix = "https://"
	host := strings.TrimSuffix(strings.TrimPrefix(value, prefix), "/")
	if !strings.HasPrefix(value, prefix) || len(host) > 248 || strings.ContainsAny(host, "\r\n") || strings.ContainsFunc(host, func(c rune) bool { return c > 127 }) {
		return "", errors.New("use the HTTPS reporting origin only")
	}
	host = strings.ToLower(host)
	zone := host[strings.LastIndexByte(host, '.')+1:]
	if !hostname.MatchString(host) || strings.Contains(host, "xn--") || slices.Contains([]string{"local", "localhost", "internal", "invalid", "test", "example", "onion", "arpa", "lan", "home"}, zone) {
		return "", errors.New("expected a public DNS name without port, path, credentials or query")
	}
	return prefix + host, nil
}

type Entry struct {
	ID     string `json:"id"`
	Origin string `json:"origin"`
}
type Record struct {
	Entry
	State string `json:"state"`
}

func New(origin string) (Entry, error) {
	o, err := Origin(origin)
	if err != nil {
		return Entry{}, err
	}
	var id [16]byte
	rand.Read(id[:])
	return Entry{ID: hex.EncodeToString(id[:]), Origin: o}, nil
}

// Resume reconstructs the same proof without persisting an unverified claim.
func Resume(origin, id string) (Entry, error) {
	e := Entry{Origin: origin, ID: id}
	if !e.valid() {
		return Entry{}, ErrUnknown
	}
	return e, nil
}

func (e Entry) Name() string { return "_mlc." + strings.TrimPrefix(e.Origin, "https://") }
func (e Entry) TXT() string {
	// The public proof does not disclose the request reference.
	return fmt.Sprintf("mlc-reporting-v1=%x", sha256.Sum256([]byte(e.Origin+"\n"+e.ID)))
}

func (e Entry) valid() bool {
	o, err := Origin(e.Origin)
	return err == nil && o == e.Origin && idPattern.MatchString(e.ID)
}

type Resolver interface {
	LookupTXT(context.Context, string) ([]string, error)
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}
type Registry struct {
	Store Store
	DNS   Resolver
}

func (r Registry) verify(ctx context.Context, e Entry) error {
	if !e.valid() {
		return ErrUnknown
	}
	records, err := r.DNS.LookupTXT(ctx, e.Name()+".")
	if err != nil || !slices.Contains(records, e.TXT()) {
		return ErrProof
	}
	addresses, err := r.DNS.LookupNetIP(ctx, "ip", strings.TrimPrefix(e.Origin, "https://")+".")
	if err != nil || len(addresses) == 0 {
		return ErrProof
	}
	for _, addr := range addresses {
		ip := addr.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
			return ErrProof
		}
	}
	return nil
}

// Submit is the only write available to the website. It cannot grant access.
func (r Registry) Submit(ctx context.Context, e Entry) error {
	if err := r.verify(ctx, e); err != nil {
		return err
	}
	return r.Store.create(ctx, "requests", e)
}

func (r Registry) Status(ctx context.Context, id string) (Record, error) {
	if !idPattern.MatchString(id) {
		return Record{}, ErrUnknown
	}
	e, err := r.Store.get(ctx, "requests", id)
	if err != nil {
		return Record{}, err
	}
	if !e.valid() || e.ID != id {
		return Record{}, errors.New("invalid request record")
	}
	for _, state := range []string{"revoked", "approved"} {
		decision, err := r.Store.get(ctx, state, id)
		if errors.Is(err, ErrUnknown) {
			continue
		}
		if err != nil {
			return Record{}, err
		}
		if decision != e {
			return Record{}, errors.New("inconsistent decision")
		}
		return Record{e, state}, nil
	}
	return Record{e, "pending"}, nil
}

func (r Registry) Decide(ctx context.Context, id, origin string, approve bool) error {
	v, err := r.Status(ctx, id)
	if err != nil {
		return err
	}
	if origin != v.Origin {
		return errors.New("reviewed origin does not match request")
	}
	if !approve {
		return r.Store.create(ctx, "revoked", v.Entry)
	}
	if v.State == "revoked" {
		return errors.New("revoked requests cannot be reopened")
	}
	if err := r.verify(ctx, v.Entry); err != nil {
		return err
	}
	return r.Store.create(ctx, "approved", v.Entry)
}

func (r Registry) List(ctx context.Context) ([]Record, error) {
	ids, err := r.Store.list(ctx)
	if err != nil {
		return nil, err
	}
	results := []Record{}
	for _, id := range ids {
		record, err := r.Status(ctx, id)
		if err != nil {
			return nil, err
		}
		results = append(results, record)
	}
	return results, nil
}

// Recheck control at build time. Never silently narrow an existing deployment
// on a DNS or storage failure. Explicitly revoke stale entries first.
func (r Registry) Approved(ctx context.Context) ([]Entry, error) {
	list, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	seen := map[string]bool{}
	for _, v := range list {
		if v.State != "approved" {
			continue
		}
		if seen[v.Origin] {
			return nil, errors.New("revoke duplicate approval before packaging")
		}
		if err := r.verify(ctx, v.Entry); err != nil {
			return nil, fmt.Errorf("registration %s: %w", v.ID, err)
		}
		out = append(out, v.Entry)
		seen[v.Origin] = true
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(a.Origin, b.Origin) })
	return out, nil
}
