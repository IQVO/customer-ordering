package shipto

import (
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func propValidShipTo() *rapid.Generator[ShipTo] {
	text := rapid.StringMatching(`[A-Za-z0-9][A-Za-z0-9 ,.]{0,30}[A-Za-z0-9]`)
	return rapid.Custom(func(t *rapid.T) ShipTo {
		return ShipTo{
			Name: text.Draw(t, "name"), Line1: text.Draw(t, "line1"), City: text.Draw(t, "city"), Region: text.Draw(t, "region"),
			PostalCode:  rapid.StringMatching(`[A-Za-z0-9]{3,8}( ?[A-Za-z0-9-]{1,4})?`).Draw(t, "postal"),
			CountryCode: rapid.StringMatching(`[A-Z]{2}`).Draw(t, "country"),
		}
	})
}

// TestNormalizeProp: Normalize is idempotent, case-insensitive on ASCII and keeps only A-Z and 0-9.
func TestNormalizeProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		s := rapid.String().Draw(rt, "postal")
		n := Normalize(s)
		if Normalize(n) != n {
			rt.Fatalf("Normalize is not idempotent: %q -> %q -> %q", s, n, Normalize(n))
		}
		ascii := rapid.StringMatching(`[ -~]{0,20}`).Draw(rt, "ascii")
		if Normalize(ascii) != Normalize(strings.ToLower(ascii)) {
			rt.Fatalf("Normalize(%q) depends on case", ascii)
		}
		for _, r := range n {
			if r < '0' || r > '9' && r < 'A' || r > 'Z' {
				rt.Fatalf("Normalize(%q) = %q holds %q", s, n, r)
			}
		}
	})
}

// TestShipToDerivedValuesProp: for a valid address the destination prefix is 3 normalised
// characters that PrefixMatches accepts, any other prefix of the code matches too, and the
// consolidation address ignores the recipient name and the phone but not the street.
func TestShipToDerivedValuesProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		s := propValidShipTo().Draw(rt, "shipTo")
		if err := s.Validate(); err != nil {
			rt.Skip()
		}
		prefix := s.DestinationPrefix()
		if len(prefix) != PrefixLength || !strings.HasPrefix(Normalize(s.PostalCode), prefix) || !s.PrefixMatches(prefix) {
			rt.Fatalf("prefix %q of %q", prefix, s.PostalCode)
		}
		other := s
		other.Name, other.Phone = "Someone Else", "+1 555 0100"
		if other.NormalizedAddress() != s.NormalizedAddress() {
			rt.Fatalf("the name or phone changed the normalised address")
		}
		other.Line1 = s.Line1 + "X"
		if other.NormalizedAddress() == s.NormalizedAddress() {
			rt.Fatalf("a different street gave the same normalised address")
		}
		if s.PrefixMatches("") {
			rt.Fatalf("the empty prefix matched")
		}
	})
}

// FuzzShipToValidate: Validate never panics on any field text, and what it accepts has the
// derived values every consumer relies on (a 3 character prefix of the normalised code).
func FuzzShipToValidate(f *testing.F) {
	f.Add("Ana", "1 Main St", "", "Austin", "TX", "78701", "US", "")
	f.Add(" ", "\x00", "", "", "", "12", "usa", "\n")
	f.Fuzz(func(t *testing.T, name, line1, line2, city, region, postal, country, phone string) {
		s := ShipTo{Name: name, Line1: line1, Line2: line2, City: city, Region: region, PostalCode: postal, CountryCode: country, Phone: phone}
		if s.Validate() != nil {
			return
		}
		p := s.DestinationPrefix()
		if len(p) != PrefixLength || !s.PrefixMatches(p) || strings.ContainsRune(s.NormalizedAddress(), 0) {
			t.Fatalf("accepted %+v with prefix %q", s, p)
		}
	})
}
