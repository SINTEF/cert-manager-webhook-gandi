package main

import (
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/go-gandi/go-gandi/livedns"
	"github.com/go-gandi/go-gandi/types"
)

// fakeLiveDNS is an in-memory stand-in for the Gandi LiveDNS API. Like the
// real API, it returns TXT values wrapped in double quotes, whatever form
// they were written in.
type fakeLiveDNS struct {
	records map[string][]string // "name.zone/TYPE" -> raw values
	ttls    map[string]int
	creates int
	updates int
	deletes int
}

func newFakeLiveDNS() *fakeLiveDNS {
	return &fakeLiveDNS{records: map[string][]string{}, ttls: map[string]int{}}
}

func rrKey(zone, name, rtype string) string { return name + "." + zone + "/" + rtype }

func (f *fakeLiveDNS) GetDomainRecordByNameAndType(zone, name, rtype string) (livedns.DomainRecord, error) {
	vals, ok := f.records[rrKey(zone, name, rtype)]
	if !ok {
		return livedns.DomainRecord{}, errors.New("404 not found")
	}
	quoted := make([]string, len(vals))
	for i, v := range vals {
		quoted[i] = "\"" + unquoteTXT(v) + "\""
	}
	return livedns.DomainRecord{RrsetName: name, RrsetType: rtype, RrsetValues: quoted, RrsetTTL: f.ttls[rrKey(zone, name, rtype)]}, nil
}

func (f *fakeLiveDNS) CreateDomainRecord(zone, name, rtype string, ttl int, values []string) (types.StandardResponse, error) {
	k := rrKey(zone, name, rtype)
	if _, ok := f.records[k]; ok {
		return types.StandardResponse{}, errors.New("409 already exists")
	}
	f.creates++
	f.records[k] = append([]string{}, values...)
	f.ttls[k] = ttl
	return types.StandardResponse{}, nil
}

func (f *fakeLiveDNS) UpdateDomainRecordByNameAndType(zone, name, rtype string, ttl int, values []string) (types.StandardResponse, error) {
	k := rrKey(zone, name, rtype)
	f.updates++
	f.records[k] = append([]string{}, values...)
	f.ttls[k] = ttl
	return types.StandardResponse{}, nil
}

func (f *fakeLiveDNS) DeleteDomainRecord(zone, name, rtype string) error {
	k := rrKey(zone, name, rtype)
	if _, ok := f.records[k]; !ok {
		return errors.New("404 not found")
	}
	f.deletes++
	delete(f.records, k)
	delete(f.ttls, k)
	return nil
}

// values returns the unquoted, sorted values of the record, or nil if absent.
func (f *fakeLiveDNS) values(zone, name string) []string {
	raw, ok := f.records[rrKey(zone, name, "TXT")]
	if !ok {
		return nil
	}
	out := make([]string, len(raw))
	for i, v := range raw {
		out[i] = unquoteTXT(v)
	}
	sort.Strings(out)
	return out
}

const (
	testZone = "sintef.cloud"
	testName = "_acme-challenge"
)

func mustPresent(t *testing.T, c liveDNSClient, key string) {
	t.Helper()
	if err := presentTXT(c, testZone, testName, key); err != nil {
		t.Fatalf("presentTXT(%q): %v", key, err)
	}
}

func mustCleanUp(t *testing.T, c liveDNSClient, key string) {
	t.Helper()
	if err := cleanUpTXT(c, testZone, testName, key); err != nil {
		t.Fatalf("cleanUpTXT(%q): %v", key, err)
	}
}

func assertValues(t *testing.T, f *fakeLiveDNS, want ...string) {
	t.Helper()
	got := f.values(testZone, testName)
	sort.Strings(want)
	if len(want) == 0 {
		want = nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("TXT values = %v, want %v", got, want)
	}
}

func TestPresentCreatesRecordWithMinTTL(t *testing.T) {
	f := newFakeLiveDNS()
	mustPresent(t, f, "key-a")
	assertValues(t, f, "key-a")
	if ttl := f.ttls[rrKey(testZone, testName, "TXT")]; ttl != GandiMinTtl {
		t.Fatalf("ttl = %d, want %d", ttl, GandiMinTtl)
	}
}

func TestPresentIsIdempotent(t *testing.T) {
	f := newFakeLiveDNS()
	mustPresent(t, f, "key-a")
	mustPresent(t, f, "key-a")
	assertValues(t, f, "key-a")
	if f.creates != 1 || f.updates != 0 {
		t.Fatalf("creates=%d updates=%d, want 1 and 0", f.creates, f.updates)
	}
}

// Apex and wildcard names in one order both use _acme-challenge.<domain>.
func TestApexAndWildcardKeysCoexist(t *testing.T) {
	f := newFakeLiveDNS()
	mustPresent(t, f, "apex-key")
	mustPresent(t, f, "wildcard-key")
	assertValues(t, f, "apex-key", "wildcard-key")

	mustCleanUp(t, f, "apex-key")
	assertValues(t, f, "wildcard-key")

	mustCleanUp(t, f, "wildcard-key")
	assertValues(t, f)
	if f.deletes != 1 {
		t.Fatalf("deletes = %d, want 1", f.deletes)
	}
}

// Several clusters run their own webhook against the same Gandi zone.
func TestIndependentPresentersDoNotClobber(t *testing.T) {
	backend := newFakeLiveDNS()
	var oslo, paris liveDNSClient = backend, backend

	mustPresent(t, oslo, "oslo-key")
	mustPresent(t, paris, "paris-key")
	assertValues(t, backend, "oslo-key", "paris-key")

	mustCleanUp(t, paris, "paris-key")
	assertValues(t, backend, "oslo-key")

	// Present again from oslo is still a no-op.
	updates := backend.updates
	mustPresent(t, oslo, "oslo-key")
	if backend.updates != updates {
		t.Fatalf("re-presenting an existing key triggered an update")
	}
}

func TestCleanUpLeavesOtherValues(t *testing.T) {
	f := newFakeLiveDNS()
	mustPresent(t, f, "a")
	mustPresent(t, f, "b")
	mustPresent(t, f, "c")

	mustCleanUp(t, f, "b")
	assertValues(t, f, "a", "c")
	if f.deletes != 0 {
		t.Fatalf("record was deleted while values remained")
	}
	if ttl := f.ttls[rrKey(testZone, testName, "TXT")]; ttl != GandiMinTtl {
		t.Fatalf("ttl = %d, want %d", ttl, GandiMinTtl)
	}
}

func TestCleanUpUnknownKeyOrMissingRecordIsNoop(t *testing.T) {
	f := newFakeLiveDNS()
	mustCleanUp(t, f, "nothing-here")

	mustPresent(t, f, "a")
	updates := f.updates
	mustCleanUp(t, f, "other")
	assertValues(t, f, "a")
	if f.updates != updates || f.deletes != 0 {
		t.Fatalf("cleanup of an absent key changed the record")
	}
}

func TestQuotedAndUnquotedKeysMatch(t *testing.T) {
	f := newFakeLiveDNS()
	// The fake returns values quoted; present an unquoted key twice and a
	// quoted form once: there must be a single value.
	mustPresent(t, f, "key-a")
	mustPresent(t, f, "\"key-a\"")
	assertValues(t, f, "key-a")
	if f.updates != 0 {
		t.Fatalf("quoted duplicate triggered an update")
	}

	mustPresent(t, f, "key-b")
	mustCleanUp(t, f, "\"key-a\"")
	assertValues(t, f, "key-b")
	mustCleanUp(t, f, "key-b")
	assertValues(t, f)
}

func TestUnquoteTXT(t *testing.T) {
	cases := map[string]string{
		"abc":     "abc",
		"\"abc\"": "abc",
		"\"":      "\"",
		"\"\"":    "",
		"\"abc":   "\"abc",
	}
	for in, want := range cases {
		if got := unquoteTXT(in); got != want {
			t.Errorf("unquoteTXT(%q) = %q, want %q", in, got, want)
		}
	}
}
