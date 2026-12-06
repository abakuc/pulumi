package operationkey

import (
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// Independently calculated with Node Buffer.writeBigUInt64BE and crypto SHA-256.
// Literal vectors bind the public encoding rather than duplicating derive here.
func TestEncodingVectors(t *testing.T) {
	first, err := Create("stack-1", "org-1", "urn:pulumi:dev::app::abakuc:core:Project::payments")
	if err != nil || first != "pulumi-v1-be231c3e3feb98beeb3fa6a97e28d35d791c7b73842d035504dd256db3513297" {
		t.Fatal("create encoding changed", err)
	}
	next, err := Next(first, "deleted-id")
	if err != nil || next != "pulumi-v1-5054e756fc1378a1264a897443431c257d469148e874bbab181635af0f23d0e7" {
		t.Fatal("successor encoding changed", err)
	}
	unicode, err := Create("é", "組織", "urn:💳")
	if err != nil || unicode != "pulumi-v1-79d67a11c5af61349279eaa25cd9c1db51a90a8a9146baf4a4d20a129ac82eb0" {
		t.Fatal("UTF-8 byte length encoding changed", err)
	}
}

func TestIdentityBoundaries(t *testing.T) {
	inputs := [][3]string{
		{"ab", "c", "urn"}, {"a", "bc", "urn"},
		{"a:b", "c", "urn"}, {"a", "b:c", "urn"},
		{"a\x00b", "c", "urn"}, {"a", "b\x00c", "urn"},
		{"é", "org", "urn"}, {"e\u0301", "org", "urn"},
		{"stack", "org", "urn"}, {"stack ", "org", "urn"},
		{"stack", "org2", "urn"}, {"stack", "org", "urn2"},
	}
	seen := map[string]bool{}
	for _, in := range inputs {
		key, err := Create(in[0], in[1], in[2])
		if err != nil || seen[key] || len(key) != 74 {
			t.Fatal("identity boundary collapsed", err)
		}
		seen[key] = true
	}
	first, _ := Create("stack", "org", "urn")
	a, _ := Next(first, "id-a")
	b, _ := Next(first, "id-b")
	c, _ := Next(a, "id-a")
	if a == b || a == c || a == first {
		t.Fatal("incarnation boundary collapsed")
	}
}

func TestInvalidInputsAreNotEchoed(t *testing.T) {
	for _, invalid := range []string{"", "private-value-\xff"} {
		for i := range 3 {
			fields := [3]string{"namespace", "organisation", "urn"}
			fields[i] = invalid
			key, err := Create(fields[0], fields[1], fields[2])
			if key != "" || err == nil || strings.Contains(err.Error(), "private-value") {
				t.Fatal("invalid identity not safely rejected")
			}
		}
	}
	valid, _ := Create("stack", "org", "urn")
	for _, previous := range []string{"", valid + "0", valid[:73], strings.ToUpper(valid), "private-value", prefix + strings.Repeat("g", 64), "pulumi-v2-" + strings.Repeat("0", 64)} {
		key, err := Next(previous, "id")
		if key != "" || err == nil || strings.Contains(err.Error(), "private-value") {
			t.Fatal("invalid predecessor not safely rejected")
		}
	}
	for _, id := range []string{"", "private-value-\xff"} {
		key, err := Next(valid, id)
		if key != "" || err == nil || strings.Contains(err.Error(), "private-value") {
			t.Fatal("invalid tombstone identity not safely rejected")
		}
	}
}

func TestConcurrentDeterminism(t *testing.T) {
	expected, _ := Create("stack", "org", "urn")
	next, _ := Next(expected, "id")
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() {
			for range 100 {
				key, err := Create("stack", "org", "urn")
				successor, nextErr := Next(key, "id")
				if err != nil || nextErr != nil || key != expected || successor != next {
					t.Error("concurrent operation changed identity")
				}
			}
		})
	}
	wg.Wait()
}

func FuzzIdentityFraming(f *testing.F) {
	f.Add("namespace", "organisation", "urn")
	f.Add("é", "組織", "💳")
	f.Add("a\x00", "b:c", "urn")
	f.Fuzz(func(t *testing.T, ns, org, urn string) {
		if ns == "" || org == "" || urn == "" || !utf8.ValidString(ns) || !utf8.ValidString(org) || !utf8.ValidString(urn) {
			t.Skip()
		}
		a, err := Create(ns, org, urn)
		b, again := Create(ns, org, urn)
		if err != nil || again != nil || a != b {
			t.Fatal("identity is not deterministic")
		}
		left, _ := Create(ns+"x", org, urn)
		right, _ := Create(ns, "x"+org, urn)
		if left == right {
			t.Fatal("field boundary collapsed")
		}
	})
}
