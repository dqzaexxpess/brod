package prober

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// svcWorld описывает ответы «внешнего мира» для проверки сервисов.
type svcWorld struct {
	openaiCode, siteCode  int
	openaiBody, siteHdr   string
	geminiCode            int
	geminiLoc, geminiBody string
	nfFull, nfOrig        int
	nfRedirectRegion      string
	premiumCode           int
	premiumBody           string
	ytWatchStatus         string
	ipinfo                string
	ipinfoCode            int
}

func (w svcWorld) urls(t *testing.T) ServiceURLs {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/trace", func(rw http.ResponseWriter, r *http.Request) { rw.Write([]byte("ip=203.0.113.9\nloc=de\ncolo=FRA\n")) })
	mux.HandleFunc("/openai", func(rw http.ResponseWriter, r *http.Request) {
		rw.WriteHeader(w.openaiCode)
		rw.Write([]byte(w.openaiBody))
	})
	mux.HandleFunc("/site", func(rw http.ResponseWriter, r *http.Request) {
		if w.siteHdr != "" {
			rw.Header().Set("cf-mitigated", w.siteHdr)
		}
		rw.WriteHeader(w.siteCode)
	})
	mux.HandleFunc("/gemini", func(rw http.ResponseWriter, r *http.Request) {
		if w.geminiLoc != "" {
			rw.Header().Set("Location", w.geminiLoc)
		}
		rw.WriteHeader(w.geminiCode)
		rw.Write([]byte(w.geminiBody))
	})
	mux.HandleFunc("/nf/full", func(rw http.ResponseWriter, r *http.Request) {
		if w.nfRedirectRegion != "" {
			http.Redirect(rw, r, "/"+w.nfRedirectRegion+"/title/1", http.StatusMovedPermanently)
			return
		}
		rw.WriteHeader(w.nfFull)
	})
	mux.HandleFunc("/nf/orig", func(rw http.ResponseWriter, r *http.Request) { rw.WriteHeader(w.nfOrig) })
	mux.HandleFunc("/de/title/1", func(rw http.ResponseWriter, r *http.Request) { rw.WriteHeader(w.nfFull) })
	mux.HandleFunc("/premium", func(rw http.ResponseWriter, r *http.Request) {
		rw.WriteHeader(w.premiumCode)
		rw.Write([]byte(w.premiumBody))
	})
	mux.HandleFunc("/yt/gv", func(rw http.ResponseWriter, r *http.Request) { rw.WriteHeader(204) })
	mux.HandleFunc("/yt/watch", func(rw http.ResponseWriter, r *http.Request) {
		rw.Write([]byte(`{"playabilityStatus":{"status":"` + w.ytWatchStatus + `"}}`))
	})
	mux.HandleFunc("/ipinfo", func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "203.0.113.9" {
			rw.WriteHeader(400)
			return
		}
		if w.ipinfoCode != 0 {
			rw.WriteHeader(w.ipinfoCode)
		}
		rw.Write([]byte(w.ipinfo))
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return ServiceURLs{
		Trace: s.URL + "/trace", IPInfo: s.URL + "/ipinfo?q=%s", OpenAIAPI: s.URL + "/openai", ChatGPTSite: s.URL + "/site",
		GeminiApp: s.URL + "/gemini", NetflixFull: s.URL + "/nf/full", NetflixOrig: s.URL + "/nf/orig", YouTubePremium: s.URL + "/premium",
		YouTube: YouTubeURLs{Redirector: s.URL + "/yt/gv", Watch: s.URL + "/yt/watch"},
	}
}

func goodWorld() svcWorld {
	return svcWorld{openaiCode: 401, siteCode: 200, geminiCode: 200, nfFull: 200, nfOrig: 200, premiumCode: 200, premiumBody: `x "GL":"DE" y`,
		ytWatchStatus: "OK", ipinfo: `{"is_mobile":false,"is_datacenter":false,"company":{"type":"isp"},"asn":{"type":"isp"}}`}
}

func run(t *testing.T, w svcWorld) ServiceReport {
	t.Helper()
	return serviceVia(context.Background(), &http.Client{Timeout: 5 * time.Second}, w.urls(t), time.Now)
}

func byID(t *testing.T, r ServiceReport, id string) ServiceResult {
	t.Helper()
	for _, s := range r.Services {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("нет сервиса %s", id)
	return ServiceResult{}
}

func TestServiceAllAvailable(t *testing.T) {
	r := run(t, goodWorld())
	if len(r.Services) != 4 || r.IP != "203.0.113.9" || r.Country != "DE" || r.Note == "" {
		t.Fatalf("итог: %+v", r)
	}
	for _, s := range r.Services {
		if s.Status != SvcAvailable {
			t.Errorf("%s: %+v", s.ID, s)
		}
	}
	if byID(t, r, SvcYouTubePremium).Region != "DE" {
		t.Errorf("регион Premium: %+v", byID(t, r, SvcYouTubePremium))
	}
	if r.IPType.Kind != IPResidential {
		t.Errorf("тип адреса: %+v", r.IPType)
	}
}

func TestServiceChatGPT(t *testing.T) {
	w := goodWorld()
	w.openaiCode, w.openaiBody = 403, `{"error":{"code":"unsupported_country_region_territory"}}`
	if s := byID(t, run(t, w), SvcChatGPT); s.Status != SvcUnavailable {
		t.Errorf("регион: %+v", s)
	}
	w = goodWorld()
	w.siteCode, w.siteHdr = 403, "challenge"
	if s := byID(t, run(t, w), SvcChatGPT); s.Status != SvcLimited {
		t.Errorf("испытание: %+v", s)
	}
}

func TestServiceGemini(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*svcWorld)
		want ServiceStatus
	}{
		{"страна", func(w *svcWorld) { w.geminiBody = "Gemini isn't available in your country yet" }, SvcUnavailable},
		{"капча", func(w *svcWorld) { w.geminiCode, w.geminiLoc = 302, "https://www.google.com/sorry/index" }, SvcLimited},
		{"вход", func(w *svcWorld) { w.geminiCode, w.geminiLoc = 302, "https://accounts.google.com/signin" }, SvcAvailable},
		{"странный код", func(w *svcWorld) { w.geminiCode = 500 }, SvcUnknown},
	}
	for _, c := range cases {
		w := goodWorld()
		c.mod(&w)
		if s := byID(t, run(t, w), SvcGemini); s.Status != c.want {
			t.Errorf("%s: %+v", c.name, s)
		}
	}
}

func TestServiceNetflix(t *testing.T) {
	cases := []struct {
		name       string
		full, orig int
		redirect   string
		want       ServiceStatus
		detailHas  string
		region     string
	}{
		{"полный", 200, 200, "", SvcAvailable, "полный", ""},
		{"полный с регионом", 200, 200, "de", SvcAvailable, "полный", "DE"},
		{"оригиналы", 404, 200, "", SvcLimited, "оригиналы", ""},
		{"нет каталога", 404, 404, "", SvcUnavailable, "каталог", ""},
		{"блок", 403, 403, "", SvcUnavailable, "403", ""},
		{"сбой", 500, 500, "", SvcUnknown, "", ""},
	}
	for _, c := range cases {
		w := goodWorld()
		w.nfFull, w.nfOrig, w.nfRedirectRegion = c.full, c.orig, c.redirect
		s := byID(t, run(t, w), SvcNetflix)
		if s.Status != c.want || !strings.Contains(s.Detail, c.detailHas) || s.Region != c.region {
			t.Errorf("%s: %+v", c.name, s)
		}
	}
}

func TestServiceYouTubePremium(t *testing.T) {
	w := goodWorld()
	w.premiumBody = "Premium is not available in your country"
	if s := byID(t, run(t, w), SvcYouTubePremium); s.Status != SvcUnavailable {
		t.Errorf("нет Premium: %+v", s)
	}
	w = goodWorld()
	w.ytWatchStatus = "LOGIN_REQUIRED"
	if s := byID(t, run(t, w), SvcYouTubePremium); s.Status != SvcLimited {
		t.Errorf("проверка на бота: %+v", s)
	}
	w = goodWorld()
	w.premiumCode = 500
	if s := byID(t, run(t, w), SvcYouTubePremium); s.Status != SvcUnknown {
		t.Errorf("сбой страницы: %+v", s)
	}
}

func TestServiceIPType(t *testing.T) {
	cases := []struct {
		json  string
		kind  string
		flags int
	}{
		{`{"is_mobile":true,"is_datacenter":false,"company":{"type":"isp"}}`, IPMobile, 0},
		{`{"is_mobile":false,"is_datacenter":true,"is_vpn":true,"is_proxy":true,"company":{"type":"hosting"}}`, IPDatacenter, 2},
		{`{"is_mobile":false,"is_datacenter":false,"company":{"type":"business"}}`, IPBusiness, 0},
		{`{"is_mobile":false,"is_datacenter":false,"company":{},"asn":{"type":"hosting"}}`, IPDatacenter, 0},
	}
	for _, c := range cases {
		w := goodWorld()
		w.ipinfo = c.json
		r := run(t, w)
		if r.IPType.Kind != c.kind || len(r.IPType.Flags) != c.flags || r.IPType.Source == "" {
			t.Errorf("%s: %+v", c.json, r.IPType)
		}
	}
	w := goodWorld()
	w.ipinfo, w.ipinfoCode = "x", 429
	if r := run(t, w); r.IPType.Kind != IPUnknown || r.IPType.Detail == "" || r.IP == "" {
		t.Errorf("лимит справочника: %+v", r)
	}
	w = goodWorld()
	w.ipinfo = "не json"
	if r := run(t, w); r.IPType.Kind != IPUnknown {
		t.Errorf("мусор: %+v", r.IPType)
	}
}

func TestServiceNoNetwork(t *testing.T) {
	dead := "http://127.0.0.1:1/x"
	u := ServiceURLs{Trace: dead, IPInfo: dead + "%s", OpenAIAPI: dead, ChatGPTSite: dead, GeminiApp: dead, NetflixFull: dead, NetflixOrig: dead, YouTubePremium: dead}
	r := serviceVia(context.Background(), &http.Client{Timeout: 500 * time.Millisecond}, u, time.Now)
	for _, s := range r.Services {
		if s.Status != SvcUnknown || s.Detail == "" {
			t.Errorf("без сети — «не удалось проверить»: %+v", s)
		}
		if strings.Contains(s.Detail, "127.0.0.1") {
			t.Errorf("адрес в тексте ошибки: %q", s.Detail)
		}
	}
	if r.IPType.Kind != IPUnknown {
		t.Errorf("%+v", r.IPType)
	}
}

func TestServiceCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := goodWorld()
	r := serviceVia(ctx, &http.Client{Timeout: time.Second}, w.urls(t), time.Now)
	for _, s := range r.Services {
		if s.Status != SvcUnknown || s.ID == "" || s.Name == "" {
			t.Errorf("отмена: %+v", s)
		}
	}
}

// Реальный ответ api.ipapi.is без ключа (2026): company и asn — строки, типа и признаков нет. Раньше json.Unmarshal падал на строке вместо
// объекта, и отчёт писал «ответ справочника не распознан».
const ipapiFreeTier = `{"ip":"203.0.113.9","hostname":"h.example","is_bogon":false,"company":"Example Hosting AB","asn":"AS64500 Example Hosting AB","city":"Stockholm","region":"Stockholm","country":"Sweden","lat":59.3,"lon":18.0,"timezone":"Europe/Stockholm","docs":"https://ipapi.is/free-tier.html?ref=api"}`

func TestParseIPInfoFreeTier(t *testing.T) {
	if _, ok := ParseIPInfo([]byte(ipapiFreeTier)); ok {
		t.Fatal("урезанный ответ без типа не должен считаться распознанным")
	}
	// полный ответ с объектами по-прежнему разбирается
	k, ok := ParseIPInfo([]byte(`{"is_mobile":false,"is_datacenter":true,"company":{"type":"hosting"},"asn":{"type":"hosting"}}`))
	if !ok || k.Kind != IPDatacenter {
		t.Fatalf("%+v %v", k, ok)
	}
	// флаги есть, company строкой: хватает is_datacenter
	if k, ok = ParseIPInfo([]byte(`{"is_mobile":false,"is_datacenter":false,"company":"X","asn":"AS1 X"}`)); !ok || k.Kind != IPUnknown {
		t.Fatalf("%+v %v", k, ok)
	}
}

func TestServiceIPTypeFallback(t *testing.T) {
	cases := []struct {
		fallback string
		kind     string
		flags    int
		src      string
	}{
		{`{"status":"success","mobile":false,"proxy":false,"hosting":true}`, IPDatacenter, 0, "ip-api.com"},
		{`{"status":"success","mobile":true,"proxy":false,"hosting":false}`, IPMobile, 0, "ip-api.com"},
		// один справочник «не дата-центр» не доказательство: тип не называется, флаг proxy сохраняется
		{`{"status":"success","mobile":false,"proxy":true,"hosting":false}`, IPUnknown, 1, ""},
		{`{"status":"fail"}`, IPUnknown, 0, ""},
	}
	for _, c := range cases {
		w := goodWorld()
		w.ipinfo = ipapiFreeTier
		u := w.urls(t)
		fb := c.fallback
		mux := http.NewServeMux()
		mux.HandleFunc("/fb", func(rw http.ResponseWriter, r *http.Request) { rw.Write([]byte(fb)) })
		s := httptest.NewServer(mux)
		defer s.Close()
		u.IPInfoFallback = s.URL + "/fb?q=%s"
		r := serviceVia(context.Background(), &http.Client{Timeout: 5 * time.Second}, u, time.Now)
		if r.IPType.Kind != c.kind || len(r.IPType.Flags) != c.flags || r.IPType.Source != c.src {
			t.Errorf("%s: %+v", c.fallback, r.IPType)
		}
		if c.kind == IPUnknown && !strings.Contains(r.IPType.Detail, "без ключа") {
			t.Errorf("пояснение: %+v", r.IPType)
		}
	}
	// запасного нет: понятная причина вместо «не распознан»
	w := goodWorld()
	w.ipinfo = ipapiFreeTier
	r := run(t, w)
	if r.IPType.Kind != IPUnknown || strings.Contains(r.IPType.Detail, "не распознан") || !strings.Contains(r.IPType.Detail, "без ключа") {
		t.Errorf("%+v", r.IPType)
	}
}

// Реальные ответы справочников (2026) для адреса AWS: ipquery.io отдаёт флаги, ipwho.is и ip.guide только названия.
const (
	ipqueryAWS = `{"ip":"52.95.110.1","isp":{"asn":"AS16509","org":"Amazon.com, Inc.","isp":"Amazon Web Services"},"risk":{"is_mobile":false,"is_vpn":false,"is_tor":false,"is_proxy":false,"is_datacenter":true,"risk_score":0}}`
	ipwhoAWS   = `{"ip":"52.95.110.1","success":true,"type":"IPv4","connection":{"asn":16509,"org":"Amazon Technologies Inc.","isp":"Amazon.com, Inc.","domain":"amazon.com"}}`
	ipguideAWS = `{"ip":"52.95.110.1","network":{"autonomous_system":{"asn":16509,"name":"AMAZON-02 - Amazon.com, Inc.","organization":"Amazon.com, Inc.","country":"US"}}}`
)

func TestParseExtraIPTypeSources(t *testing.T) {
	if k, ok := ParseIPQuery([]byte(ipqueryAWS)); !ok || k.Kind != IPDatacenter || k.Source != "ipquery.io" {
		t.Errorf("ipquery: %+v %v", k, ok)
	}
	if k, ok := ParseIPQuery([]byte(`{"risk":{"is_mobile":true,"is_datacenter":false,"is_vpn":true,"is_proxy":false,"is_tor":false}}`)); !ok || k.Kind != IPMobile || len(k.Flags) != 1 || k.Flags[0] != "vpn" {
		t.Errorf("ipquery mobile: %+v %v", k, ok)
	}
	if k, ok := ParseIPQuery([]byte(`{"risk":{"is_mobile":false,"is_datacenter":false}}`)); !ok || k.Kind != IPResidential {
		t.Errorf("ipquery жилой: %+v %v", k, ok)
	}
	if _, ok := ParseIPQuery([]byte(`{"ip":"1.2.3.4"}`)); ok {
		t.Error("без блока risk ответ не распознан")
	}
	if k, ok := ParseIPWho([]byte(ipwhoAWS)); !ok || k.Kind != IPDatacenter || k.Source != "ipwho.is" {
		t.Errorf("ipwho: %+v %v", k, ok)
	}
	if k, ok := ParseIPGuide([]byte(ipguideAWS)); !ok || k.Kind != IPDatacenter || k.Source != "ip.guide" {
		t.Errorf("ip.guide: %+v %v", k, ok)
	}
	// обычный провайдер по названию типа не даёт: честно «не определено», а не выдуманный «жилой»
	if _, ok := ParseOrgKind("x", "Rostelecom", "PJSC Rostelecom"); ok {
		t.Error("название обычного провайдера не определяет тип")
	}
	if k, ok := ParseOrgKind("x", "Beeline Mobile Network"); !ok || k.Kind != IPMobile {
		t.Errorf("мобильный по названию: %+v %v", k, ok)
	}
	if _, ok := ParseIPWho([]byte(`{"success":false}`)); ok {
		t.Error("success=false не распознаётся")
	}
}

func TestServiceIPTypeFallbackChain(t *testing.T) {
	w := goodWorld()
	w.ipinfo = ipapiFreeTier
	u := w.urls(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/dead", func(rw http.ResponseWriter, r *http.Request) { http.Error(rw, "nope", http.StatusBadGateway) })
	mux.HandleFunc("/who", func(rw http.ResponseWriter, r *http.Request) { rw.Write([]byte(ipwhoAWS)) })
	s := httptest.NewServer(mux)
	defer s.Close()
	// первые три справочника не отвечают, ipwho.is даёт название: тип определяется по нему
	u.IPQuery = s.URL + "/dead?q=%s"
	u.IPInfoFallback = s.URL + "/dead?q=%s"
	u.IPWho = s.URL + "/who?q=%s"
	r := serviceVia(context.Background(), &http.Client{Timeout: 5 * time.Second}, u, time.Now)
	if r.IPType.Kind != IPDatacenter || r.IPType.Source != "ipwho.is" {
		t.Errorf("цепочка запасных: %+v", r.IPType)
	}
	// никто не определил тип: пояснение перечисляет, кто не ответил
	u.IPWho = s.URL + "/dead?q=%s"
	r = serviceVia(context.Background(), &http.Client{Timeout: 5 * time.Second}, u, time.Now)
	if r.IPType.Kind != IPUnknown || !strings.Contains(r.IPType.Detail, "ipquery.io") || !strings.Contains(r.IPType.Detail, "не ответили") {
		t.Errorf("пояснение: %+v", r.IPType)
	}
}

// Приёмка Windows №14: ipquery.io сказал «не дата-центр» про VPS, и ip-api («хостинг»), до которого очередь не дошла, не спросили: «домашний» вместо
// «дата-центр». Теперь положительный признак любого справочника побеждает, «домашний» только при согласии двух.
func TestServiceIPTypeResidentialNeedsTwo(t *testing.T) {
	run := func(query, ipapi, who string) IPKindInfo {
		w := goodWorld()
		w.ipinfo = ipapiFreeTier
		u := w.urls(t)
		mux := http.NewServeMux()
		mux.HandleFunc("/q", func(rw http.ResponseWriter, r *http.Request) { rw.Write([]byte(query)) })
		mux.HandleFunc("/a", func(rw http.ResponseWriter, r *http.Request) { rw.Write([]byte(ipapi)) })
		mux.HandleFunc("/w", func(rw http.ResponseWriter, r *http.Request) { rw.Write([]byte(who)) })
		s := httptest.NewServer(mux)
		defer s.Close()
		u.IPQuery, u.IPInfoFallback, u.IPWho = s.URL+"/q?q=%s", s.URL+"/a?q=%s", s.URL+"/w?q=%s"
		return serviceVia(context.Background(), &http.Client{Timeout: 5 * time.Second}, u, time.Now).IPType
	}
	notDC := `{"risk":{"is_mobile":false,"is_datacenter":false}}`
	apiNotDC := `{"status":"success","mobile":false,"proxy":false,"hosting":false}`
	apiHosting := `{"status":"success","mobile":false,"proxy":false,"hosting":true}`
	if k := run(notDC, apiHosting, `{"success":false}`); k.Kind != IPDatacenter || k.Source != "ip-api.com" {
		t.Errorf("ipquery «не ДЦ», ip-api «хостинг»: %+v", k)
	}
	if k := run(notDC, apiNotDC, `{"success":false}`); k.Kind != IPResidential || !strings.Contains(k.Source, "ipquery.io") || !strings.Contains(k.Source, "ip-api.com") {
		t.Errorf("два справочника согласны: %+v", k)
	}
	if k := run(notDC, `{"status":"fail"}`, `{"success":false}`); k.Kind != IPUnknown || !strings.Contains(k.Detail, "второго подтверждения нет") {
		t.Errorf("один справочник: %+v", k)
	}
}

// Приёмка: поиск подстрокой находил «lte» внутри обычных слов, а «aws» внутри «Laws».
func TestParseOrgKindWholeWords(t *testing.T) {
	for _, name := range []string{"Alternate Networks Ltd", "Maltese Telecom", "Laws Broadband", "Fulton Cable"} {
		if k, ok := ParseOrgKind("x", name); ok {
			t.Errorf("%q определился как %s по куску слова", name, k.Kind)
		}
	}
	if k, ok := ParseOrgKind("x", "Amazon AWS"); !ok || k.Kind != IPDatacenter {
		t.Errorf("AWS как отдельное слово: %+v %v", k, ok)
	}
	if k, ok := ParseOrgKind("x", "Beeline LTE Network"); !ok || k.Kind != IPMobile {
		t.Errorf("LTE как отдельное слово: %+v %v", k, ok)
	}
	if k, ok := ParseOrgKind("x", "Hetzner Online GmbH hosting"); !ok || k.Kind != IPDatacenter {
		t.Errorf("hosting подстрокой: %+v %v", k, ok)
	}
}

// ipapi.is с type=isp у одного справочника не «домашний»: нужен второй голос из запасных; без запасных единственный ответ остаётся.
func TestServiceIspNeedsSecondVote(t *testing.T) {
	w := goodWorld()
	w.ipinfo = `{"is_mobile":false,"is_datacenter":false,"company":{"type":"isp"},"asn":{"type":"isp"}}`
	if r := run(t, w); r.IPType.Kind != IPResidential {
		t.Errorf("без запасных единственный ответ остаётся: %+v", r.IPType)
	}
	u := w.urls(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/q", func(rw http.ResponseWriter, r *http.Request) {
		rw.Write([]byte(`{"risk":{"is_mobile":false,"is_datacenter":true}}`))
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	u.IPQuery = s.URL + "/q?q=%s"
	if r := serviceVia(context.Background(), &http.Client{Timeout: 5 * time.Second}, u, time.Now); r.IPType.Kind != IPDatacenter {
		t.Errorf("isp у ipapi.is, дата-центр у ipquery: %+v", r.IPType)
	}
}
