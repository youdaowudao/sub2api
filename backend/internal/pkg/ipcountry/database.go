package ipcountry

import (
	"net/netip"
	"os"

	"github.com/oschwald/maxminddb-golang/v2"
)

// Database keeps a snapshot of the country database for the lifetime of the process.
type Database struct {
	reader *maxminddb.Reader
}

func Open(path string) (*Database, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	reader, err := maxminddb.OpenBytes(data)
	if err != nil {
		return nil, err
	}
	return &Database{reader: reader}, nil
}

func (db *Database) Lookup(ip netip.Addr) string {
	var country string
	if err := db.reader.Lookup(ip).DecodePath(&country, "country", "iso_code"); err != nil {
		return ""
	}
	if len(country) != 2 || country[0] < 'A' || country[0] > 'Z' || country[1] < 'A' || country[1] > 'Z' {
		return ""
	}
	return country
}
