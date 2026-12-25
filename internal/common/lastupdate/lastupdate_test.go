package lastupdate

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestTheLastUpdateIsReadBackWithoutItsV(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT)`); err != nil {
		t.Fatal(err)
	}
	if r := Read(db); r != nil {
		t.Fatalf("none was noted: %+v", r)
	}
	Write(db, "v0.1.0", "v0.2.0")
	Write(db, "v0.2.0", "0.3.0")
	r := Read(db)
	if r == nil || r.From != "0.2.0" || r.To != "0.3.0" || r.At.IsZero() {
		t.Fatalf("got %+v", r)
	}
	Write(nil, "a", "b")
	if Read(nil) != nil {
		t.Fatal("no database, no record")
	}
}
