package aggregator

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func fetchOneSrc(t *testing.T, s Source) Result {
	t.Helper()
	var res Result
	for r := range Fetch(context.Background(), []Source{s}, 5*time.Second, t.TempDir()) {
		res = r
	}
	return res
}

// Свой User-Agent и заголовки источника уходят на его адрес; без них запрос такой же, как раньше (стандартный User-Agent Go).
func TestFetchSendsSourceUserAgentAndHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Write([]byte("vless://u@h:443?security=none#a\n"))
	}))
	defer srv.Close()
	r := fetchOneSrc(t, Source{Name: "a", URL: srv.URL, UserAgent: "Happ/1.0", Headers: map[string]string{"X-Hwid": "abc", "X-Device-Os": "Linux"}})
	if r.Err != nil || len(r.Links) != 1 {
		t.Fatalf("%v %v", r.Err, r.Links)
	}
	if got.Get("User-Agent") != "Happ/1.0" || got.Get("X-Hwid") != "abc" || got.Get("X-Device-Os") != "Linux" {
		t.Errorf("заголовки: %v", got)
	}
	got = nil
	fetchOneSrc(t, Source{Name: "b", URL: srv.URL})
	if got.Get("X-Hwid") != "" || got.Get("User-Agent") == "" || got.Get("User-Agent") == "Happ/1.0" {
		t.Errorf("без настроек: %v", got)
	}
}

// Переадресация на другой хост не должна унести идентификатор устройства; на том же хосте заголовок сохраняется.
func TestFetchDropsHeadersOnCrossHostRedirect(t *testing.T) {
	var other http.Header
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other = r.Header.Clone()
		w.Write([]byte("vless://u@h:443?security=none#a\n"))
	}))
	defer dst.Close()
	var same http.Header
	mux := http.NewServeMux()
	mux.HandleFunc("/hop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/final", http.StatusFound) })
	mux.HandleFunc("/final", func(w http.ResponseWriter, r *http.Request) {
		same = r.Header.Clone()
		w.Write([]byte("vless://u@h:443?security=none#a\n"))
	})
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dst.URL, http.StatusFound) })
	src := httptest.NewServer(mux)
	defer src.Close()
	h := map[string]string{"X-Hwid": "abc"}
	if r := fetchOneSrc(t, Source{Name: "a", URL: src.URL + "/hop", UserAgent: "UA1", Headers: h}); r.Err != nil {
		t.Fatal(r.Err)
	}
	if same.Get("X-Hwid") != "abc" {
		t.Errorf("тот же хост: заголовок потерян: %v", same)
	}
	if r := fetchOneSrc(t, Source{Name: "b", URL: src.URL + "/away", UserAgent: "UA1", Headers: h}); r.Err != nil {
		t.Fatal(r.Err)
	}
	if other.Get("X-Hwid") != "" {
		t.Errorf("чужой хост получил HWID: %v", other)
	}
	if other.Get("User-Agent") != "UA1" {
		t.Errorf("User-Agent должен сохраняться: %v", other.Get("User-Agent"))
	}
}
