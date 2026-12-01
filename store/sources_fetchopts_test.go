package store

import (
	"database/sql"
	"testing"
	"time"
)

// Свой User-Agent и HWID источника: по умолчанию пусто/выключено, задаются отдельно и не сбрасываются повторной записью источника
// (UpsertSource вызывается при старте для встроенных источников и при повторном добавлении).
func TestSourceFetchOpts(t *testing.T) {
	s, _ := open(t)
	now := time.Unix(1000, 0)
	if err := s.UpsertSource(SourceRec{ID: "a", URL: "https://x/1", Enabled: true, UserAdded: true}, now); err != nil {
		t.Fatal(err)
	}
	recs, _ := s.Sources()
	if len(recs) != 1 || recs[0].UserAgent != "" || recs[0].HWID {
		t.Fatalf("по умолчанию: %+v", recs)
	}
	if err := s.SetSourceFetchOpts("a", "Happ/1.0", true); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertSource(SourceRec{ID: "a", URL: "https://x/2", Enabled: true}, now); err != nil {
		t.Fatal(err)
	}
	recs, _ = s.Sources()
	if recs[0].UserAgent != "Happ/1.0" || !recs[0].HWID || recs[0].URL != "https://x/2" {
		t.Fatalf("после повторной записи: %+v", recs[0])
	}
	if err := s.SetSourceFetchOpts("нет", "", false); err != ErrNotFound {
		t.Errorf("несуществующий источник: %v", err)
	}
}

// База до появления полей: источник остаётся с пустым User-Agent и выключенным HWID.
func TestSourceFetchOptsMigrationKeepsOldRows(t *testing.T) {
	path := oldDB(t, len(migrations)-1)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sources(id,url,mirror,priority,enabled,user_added,added_at) VALUES('old','https://x/o','',5,1,1,1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	recs, err := s.Sources()
	if err != nil || len(recs) != 1 || recs[0].ID != "old" || recs[0].UserAgent != "" || recs[0].HWID {
		t.Fatalf("%+v %v", recs, err)
	}
}

// NodeSources: источники, где узел присутствует сейчас, в порядке появления; пропавшие из источника не считаются.
func TestNodeSources(t *testing.T) {
	s, _ := open(t)
	now := time.Unix(1000, 0)
	for _, id := range []string{"a", "b"} {
		if err := s.UpsertSource(SourceRec{ID: id, URL: "https://x/" + id, Enabled: true}, now); err != nil {
			t.Fatal(err)
		}
	}
	n := NodeRec{ID: "n1", Class: "socks/tcp/none", Proto: "socks", Server: "h.example", Port: 1080, Opts: []byte(`{"type":"socks"}`)}
	if err := s.UpsertNodes("b", 1, []NodeRec{n}, now); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertNodes("a", 1, []NodeRec{n}, now); err != nil {
		t.Fatal(err)
	}
	got, err := s.NodeSources("n1")
	if err != nil || len(got) != 2 || got[0] != "b" || got[1] != "a" {
		t.Fatalf("порядок: %v %v", got, err)
	}
	if got, _ := s.NodeSources("нет"); len(got) != 0 {
		t.Fatalf("неизвестный узел: %v", got)
	}
}
