package ipcountry

import (
	"net/netip"
	"os"
	"testing"
)

func TestCountryDatabaseLookup(t *testing.T) {
	// The handler fixture uses synthetic country records on documentation ranges.
	db, err := Open("../../handler/testdata/registration-country.mmdb")
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct{ address, want string }{
		{"192.0.2.1", "CN"},
		{"198.51.100.1", "JP"},
		{"2001:db8::1", "CN"},
		{"203.0.113.1", ""},
	} {
		if got := db.Lookup(netip.MustParseAddr(tt.address)); got != tt.want {
			t.Errorf("lookup %s = %q, want %q", tt.address, got, tt.want)
		}
	}

	_, err = Open("../../handler/testdata/registration-country.mmdb.absent")
	if !os.IsNotExist(err) {
		t.Fatalf("missing database error = %v", err)
	}
	if _, err := Open("database.go"); err == nil {
		t.Fatal("expected an invalid database error for a non-MMDB file")
	}
}
