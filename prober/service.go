package prober

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"brod/engine"
)

// Проверка сервисов («Service Check»): какие сервисы открываются через текущий выход и какого типа адрес выхода.
// Всё — эвристики по HTTP-ответам без входа в аккаунты: сервисы меняют страницы и политику без предупреждения, поэтому
// результат — подсказка, а не гарантия. Любой неожиданный ответ даёт «не удалось проверить», а не «недоступно».

// Статусы сервиса.
type ServiceStatus string

const (
	SvcAvailable   ServiceStatus = "available"   // открывается
	SvcLimited     ServiceStatus = "limited"     // открывается частично или с оговоркой (испытание, только часть каталога)
	SvcUnavailable ServiceStatus = "unavailable" // сервис отказывает этому выходу или региону
	SvcUnknown     ServiceStatus = "unknown"     // сеть оборвалась или ответ не распознан
)

// Идентификаторы сервисов.
const (
	SvcChatGPT        = "chatgpt"
	SvcGemini         = "gemini"
	SvcNetflix        = "netflix"
	SvcYouTubePremium = "youtube-premium"
)

// Типы адреса выхода.
const (
	IPDatacenter  = "datacenter"
	IPResidential = "residential"
	IPMobile      = "mobile"
	IPBusiness    = "business"
	IPUnknown     = "unknown"
)

// ServiceResult — итог проверки одного сервиса.
type ServiceResult struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Status    ServiceStatus `json:"status"`
	Detail    string        `json:"detail,omitempty"` // почему такой статус (по-русски, для показа)
	Region    string        `json:"region,omitempty"` // регион, который назвал сам сервис (если назвал)
	LatencyMs int64         `json:"latency_ms,omitempty"`
}

// IPKindInfo — тип адреса выхода.
type IPKindInfo struct {
	Kind   string   `json:"kind"`             // datacenter | residential | mobile | business | unknown
	Flags  []string `json:"flags,omitempty"`  // vpn, proxy, tor — если источник так пометил адрес
	Source string   `json:"source,omitempty"` // откуда сведения
	Detail string   `json:"detail,omitempty"`
}

// ServiceReport — итог проверки сервисов через выход.
type ServiceReport struct {
	IP       string          `json:"ip,omitempty"`
	Country  string          `json:"country,omitempty"`
	IPType   IPKindInfo      `json:"ip_type"`
	Services []ServiceResult `json:"services"`
	At       time.Time       `json:"at"`
	Note     string          `json:"note"` // оговорка про эвристики
}

// ServiceNote — оговорка, которая идёт с каждым результатом.
const ServiceNote = "Эвристика по ответам сайтов без входа в аккаунт: сервисы меняют страницы и правила, результат — подсказка, не гарантия. " +
	"Тип адреса определяет внешний справочник по самому адресу выхода (запрос идёт через выход, передаётся только этот адрес)."

// ServiceURLs — адреса проверок (подменяются в тестах).
type ServiceURLs struct {
	Trace          string
	IPInfo         string // шаблон с %s — адрес выхода (ipapi.is)
	IPInfoFallback string // шаблон с %s — запасной справочник (ip-api), если основной не отдал тип адреса; пусто — без запасного
	IPQuery        string // шаблон с %s — ipquery.io: флаги is_mobile/is_datacenter/is_vpn/is_proxy/is_tor (https, без ключа); пусто — не опрашивать
	IPWho          string // шаблон с %s — ipwho.is: только названия провайдера (тип по названию); пусто — не опрашивать
	IPGuide        string // шаблон с %s — ip.guide: только название автономной системы (тип по названию); пусто — не опрашивать
	OpenAIAPI      string
	ChatGPTSite    string
	GeminiApp      string
	NetflixFull    string // страница тайтла из обычного каталога
	NetflixOrig    string // страница тайтла-оригинала Netflix
	YouTubePremium string
	YouTube        YouTubeURLs
}

// DefaultServiceURLs — боевые адреса. Номера тайтлов Netflix (81280792 — «Ninjago», лицензионный; 80018499 — оригинал Netflix) выбраны
// по общей практике таких проверок и не подтверждены в этой сборке вживую.
var DefaultServiceURLs = ServiceURLs{
	Trace:          "https://www.cloudflare.com/cdn-cgi/trace",
	IPInfo:         "https://api.ipapi.is/?q=%s",
	IPInfoFallback: "http://ip-api.com/json/%s?fields=status,mobile,proxy,hosting",
	IPQuery:        "https://api.ipquery.io/%s",
	IPWho:          "https://ipwho.is/%s",
	IPGuide:        "https://ip.guide/%s",
	OpenAIAPI:      "https://api.openai.com/v1/models",
	ChatGPTSite:    "https://chatgpt.com/",
	GeminiApp:      "https://gemini.google.com/app",
	NetflixFull:    "https://www.netflix.com/title/81280792",
	NetflixOrig:    "https://www.netflix.com/title/80018499",
	YouTubePremium: "https://www.youtube.com/premium",
	YouTube:        DefaultYouTubeURLs,
}

// ServiceCheck проверяет сервисы через выход p (по три запроса одновременно, каждый сервис не дольше 25 с).
func ServiceCheck(ctx context.Context, p *engine.Probe) ServiceReport {
	return serviceVia(ctx, p.HTTPClient(15*time.Second, 0), DefaultServiceURLs, time.Now)
}

const (
	svcPerCheck = 25 * time.Second
	svcParallel = 3
	svcBodyMax  = 512 << 10
	svcUA       = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36"
)

func serviceVia(ctx context.Context, c *http.Client, u ServiceURLs, now func() time.Time) ServiceReport {
	// редиректы ведём сами: на 302 держатся признаки блокировки
	nc := *c
	nc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	rep := ServiceReport{Note: ServiceNote, At: now(), Services: make([]ServiceResult, 4), IPType: IPKindInfo{Kind: IPUnknown}}

	type job func(context.Context)
	jobs := []job{
		func(cx context.Context) {
			rep.Services[0] = timed(cx, SvcChatGPT, "ChatGPT", func(cx context.Context) ServiceResult { return checkChatGPT(cx, &nc, u) })
		},
		func(cx context.Context) {
			rep.Services[1] = timed(cx, SvcGemini, "Gemini", func(cx context.Context) ServiceResult { return checkGemini(cx, &nc, u) })
		},
		func(cx context.Context) {
			rep.Services[2] = timed(cx, SvcNetflix, "Netflix", func(cx context.Context) ServiceResult { return checkNetflix(cx, &nc, u) })
		},
		func(cx context.Context) {
			rep.Services[3] = timed(cx, SvcYouTubePremium, "YouTube Premium", func(cx context.Context) ServiceResult { return checkYouTubePremium(cx, &nc, u) })
		},
		func(cx context.Context) { rep.IP, rep.Country, rep.IPType = checkIPType(cx, &nc, u) },
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, svcParallel)
	for _, j := range jobs {
		wg.Add(1)
		go func(j job) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			cx, cancel := context.WithTimeout(ctx, svcPerCheck)
			defer cancel()
			j(cx)
		}(j)
	}
	wg.Wait()
	for i, n := range [...][2]string{{SvcChatGPT, "ChatGPT"}, {SvcGemini, "Gemini"}, {SvcNetflix, "Netflix"}, {SvcYouTubePremium, "YouTube Premium"}} {
		if rep.Services[i].ID == "" { // не дошла очередь до отмены
			rep.Services[i] = ServiceResult{ID: n[0], Name: n[1], Status: SvcUnknown, Detail: "проверка отменена"}
		}
	}
	return rep
}

func timed(ctx context.Context, id, name string, f func(context.Context) ServiceResult) ServiceResult {
	start := time.Now()
	r := f(ctx)
	r.ID, r.Name = id, name
	r.LatencyMs = time.Since(start).Milliseconds()
	return r
}

func unknown(why string, err error) ServiceResult {
	if err != nil {
		why += ": " + short(err)
	}
	return ServiceResult{Status: SvcUnknown, Detail: why}
}

// fetch — один GET с заголовками браузера и без согласия на куки; тело читается до svcBodyMax.
func fetch(ctx context.Context, c *http.Client, link string, cookie bool) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", svcUA)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	if cookie {
		req.Header.Set("Cookie", "SOCS=CAI; CONSENT=YES+1")
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, svcBodyMax))
	return resp, b, nil
}

// fetchFollow идёт по редиректам не дальше max переходов: на тот же хост или на хосты, которые разрешает ok.
func fetchFollow(ctx context.Context, c *http.Client, link string, cookie bool, max int, ok func(*url.URL) bool) (*http.Response, []byte, string, error) {
	for i := 0; ; i++ {
		resp, b, err := fetch(ctx, c, link, cookie)
		if err != nil {
			return nil, nil, link, err
		}
		loc := resp.Header.Get("Location")
		if resp.StatusCode < 300 || resp.StatusCode >= 400 || loc == "" || i >= max {
			return resp, b, link, nil
		}
		base, _ := url.Parse(link)
		next, err := base.Parse(loc)
		if err != nil || (next.Host != base.Host && !ok(next)) {
			return resp, b, link, nil
		}
		link = next.String()
	}
}

func challenged(r *http.Response, body []byte) bool {
	if r.Header.Get("cf-mitigated") != "" {
		return true
	}
	if r.StatusCode == http.StatusForbidden || r.StatusCode == http.StatusTooManyRequests || r.StatusCode == http.StatusServiceUnavailable {
		s := strings.ToLower(string(body[:min(len(body), 8<<10)]))
		return strings.Contains(s, "just a moment") || strings.Contains(s, "challenge-platform") || strings.Contains(s, "attention required")
	}
	return false
}

// ChatGPT: API OpenAI без ключа отвечает 401, если регион допущен, и 403 с кодом unsupported_country_region_territory, если нет.
// Сайт chatgpt.com за Cloudflare: испытание или 403/429 — адрес на подозрении (доступ ограничен).
func checkChatGPT(ctx context.Context, c *http.Client, u ServiceURLs) ServiceResult {
	var (
		wg              sync.WaitGroup
		api, site       *http.Response
		apiB, siteB     []byte
		apiErr, siteErr error
	)
	wg.Add(2)
	go func() { defer wg.Done(); api, apiB, apiErr = fetch(ctx, c, u.OpenAIAPI, false) }()
	go func() { defer wg.Done(); site, siteB, siteErr = fetch(ctx, c, u.ChatGPTSite, false) }()
	wg.Wait()

	if apiErr == nil && api.StatusCode == http.StatusForbidden && strings.Contains(string(apiB), "unsupported_country_region_territory") {
		return ServiceResult{Status: SvcUnavailable, Detail: "OpenAI не поддерживает страну или регион этого выхода"}
	}
	apiOK := apiErr == nil && api.StatusCode == http.StatusUnauthorized
	siteBad := siteErr == nil && (challenged(site, siteB) || site.StatusCode == http.StatusForbidden || site.StatusCode == http.StatusTooManyRequests)
	switch {
	case apiErr != nil && siteErr != nil:
		return unknown("нет ответа от OpenAI", siteErr)
	case apiOK && siteErr == nil && !siteBad && site.StatusCode < 500:
		return ServiceResult{Status: SvcAvailable, Detail: "регион допущен, сайт открывается без испытания"}
	case siteBad:
		return ServiceResult{Status: SvcLimited, Detail: fmt.Sprintf("сайт просит испытание или отказывает (HTTP %d): адрес выхода на подозрении", site.StatusCode)}
	case apiErr == nil && api.StatusCode == http.StatusForbidden:
		return ServiceResult{Status: SvcLimited, Detail: "API OpenAI ответил 403 без признака региона (вероятно, блокировка адреса)"}
	}
	return unknown("ответ не распознан", nil)
}

var geminiNoRe = regexp.MustCompile(`(?i)(isn.t|is not|not) (yet )?(available|supported) in your (country|region)`)

// Gemini: страница приложения. Вход в аккаунт (редирект на accounts.google.com) — признак того, что регион пускает.
func checkGemini(ctx context.Context, c *http.Client, u ServiceURLs) ServiceResult {
	resp, body, _, err := fetchFollow(ctx, c, u.GeminiApp, true, 4, func(n *url.URL) bool { return strings.HasSuffix(n.Hostname(), "google.com") })
	if err != nil {
		return unknown("страница не открылась", err)
	}
	loc := resp.Header.Get("Location")
	switch {
	case strings.Contains(loc, "/sorry/"):
		return ServiceResult{Status: SvcLimited, Detail: "Google просит капчу для этого адреса"}
	case geminiNoRe.Match(body):
		return ServiceResult{Status: SvcUnavailable, Detail: "страница сообщает, что Gemini недоступен в этой стране"}
	case resp.StatusCode == http.StatusUnavailableForLegalReasons:
		return ServiceResult{Status: SvcUnavailable, Detail: "HTTP 451"}
	case resp.StatusCode == http.StatusTooManyRequests:
		return ServiceResult{Status: SvcLimited, Detail: "HTTP 429: Google ограничивает этот адрес"}
	case resp.StatusCode == http.StatusOK, strings.Contains(loc, "accounts.google.com"):
		return ServiceResult{Status: SvcAvailable, Detail: "страница открывается (для работы нужен вход в аккаунт Google)"}
	}
	return unknown(fmt.Sprintf("HTTP %d", resp.StatusCode), nil)
}

var netflixRegionRe = regexp.MustCompile(`^/([a-z]{2})(?:-[a-z]{2})?/title/`)

type nfTitle int

const (
	nfErr nfTitle = iota
	nfOpen
	nfMissing
	nfBlocked
)

func netflixTitle(ctx context.Context, c *http.Client, link string) (nfTitle, string) {
	resp, _, final, err := fetchFollow(ctx, c, link, false, 3, func(n *url.URL) bool { return strings.HasSuffix(n.Hostname(), "netflix.com") })
	if err != nil {
		return nfErr, ""
	}
	region := ""
	if f, err := url.Parse(final); err == nil {
		if m := netflixRegionRe.FindStringSubmatch(f.Path); m != nil {
			region = strings.ToUpper(m[1])
		}
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		return nfOpen, region
	case resp.StatusCode == http.StatusNotFound:
		return nfMissing, region
	case resp.StatusCode == http.StatusForbidden:
		return nfBlocked, region
	}
	return nfErr, region
}

// Netflix: страницы двух тайтлов без входа в аккаунт. Открылся лицензионный — каталог полный; только оригинал — каталог урезан
// (так выглядят адреса, у которых Netflix видит прокси и оставляет только свои проекты); оба 404 — регион, судя по всему, без каталога.
func checkNetflix(ctx context.Context, c *http.Client, u ServiceURLs) ServiceResult {
	var full, orig nfTitle
	var r1, r2 string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); full, r1 = netflixTitle(ctx, c, u.NetflixFull) }()
	go func() { defer wg.Done(); orig, r2 = netflixTitle(ctx, c, u.NetflixOrig) }()
	wg.Wait()
	region := r1
	if region == "" {
		region = r2
	}
	var res ServiceResult
	switch {
	case full == nfOpen:
		res = ServiceResult{Status: SvcAvailable, Detail: "полный каталог (лицензионный тайтл открывается)"}
	case orig == nfOpen:
		res = ServiceResult{Status: SvcLimited, Detail: "открываются только оригиналы Netflix: лицензионный тайтл недоступен"}
	case full == nfBlocked || orig == nfBlocked:
		res = ServiceResult{Status: SvcUnavailable, Detail: "Netflix отвечает 403: адрес выхода заблокирован"}
	case full == nfMissing && orig == nfMissing:
		res = ServiceResult{Status: SvcUnavailable, Detail: "ни один тайтл не найден: каталог для региона выхода не открывается"}
	default:
		return unknown("страницы Netflix не открылись", nil)
	}
	res.Region = region
	return res
}

var (
	ytPremiumNoRe = regexp.MustCompile(`(?i)premium is not available in your country`)
	ytGLRe        = regexp.MustCompile(`"GL":"([A-Z]{2})"`)
)

// YouTube Premium: страница /premium с английским интерфейсом; в нерабочих странах она пишет «not available in your country».
// Регион берётся из самой страницы (поле GL). Дополнительно — существующая проба YouTube (воспроизведение): если страница
// Premium открылась, а воспроизведение блокируют или просят проверку на бота, статус «ограничен».
func checkYouTubePremium(ctx context.Context, c *http.Client, u ServiceURLs) ServiceResult {
	resp, body, _, err := fetchFollow(ctx, c, u.YouTubePremium, true, 3, func(n *url.URL) bool {
		h := n.Hostname()
		return strings.HasSuffix(h, "youtube.com") || strings.HasSuffix(h, "google.com")
	})
	if err != nil {
		return unknown("страница Premium не открылась", err)
	}
	region := ""
	if m := ytGLRe.FindSubmatch(body); m != nil {
		region = string(m[1])
	}
	switch {
	case ytPremiumNoRe.Match(body):
		return ServiceResult{Status: SvcUnavailable, Region: region, Detail: "YouTube пишет, что Premium недоступен в стране выхода"}
	case resp.StatusCode != http.StatusOK:
		return unknown(fmt.Sprintf("HTTP %d", resp.StatusCode), nil)
	}
	res := ServiceResult{Status: SvcAvailable, Region: region, Detail: "страница Premium открывается, отказа по региону нет"}
	if yt := youtubeVia(ctx, c, u.YouTube); !yt.OK && (yt.Class == ClassBotCheck || yt.Class == ClassBlocked) {
		res.Status = SvcLimited
		res.Detail = "Premium по региону доступен, но воспроизведение YouTube ограничено (" + yt.Detail + ")"
	}
	return res
}

// checkIPType: адрес и страна выхода по cdn-cgi/trace (как у exit-info), тип — справочник ipapi.is по этому адресу.
func checkIPType(ctx context.Context, c *http.Client, u ServiceURLs) (ip, country string, info IPKindInfo) {
	info = IPKindInfo{Kind: IPUnknown}
	resp, body, err := fetch(ctx, c, u.Trace, false)
	if err != nil {
		info.Detail = "адрес выхода не определился: " + short(err)
		return
	}
	_ = resp
	for _, ln := range strings.Split(string(body), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(ln), "=")
		switch {
		case !ok:
		case k == "ip":
			ip = v
		case k == "loc":
			country = strings.ToUpper(v)
		}
	}
	if ip == "" {
		info.Detail = "адрес выхода не определился"
		return
	}
	var primaryResidential *IPKindInfo
	resp, body, err = fetch(ctx, c, fmt.Sprintf(u.IPInfo, url.QueryEscape(ip)), false)
	switch {
	case err != nil:
		info.Detail = "справочник не ответил: " + short(err)
	case resp.StatusCode != http.StatusOK:
		info.Detail = fmt.Sprintf("справочник ответил HTTP %d", resp.StatusCode)
	default:
		if k, ok := ParseIPInfo(body); ok {
			switch k.Kind {
			case IPDatacenter, IPMobile, IPBusiness:
				return ip, country, k // положительный признак: достаточно одного справочника
			case IPResidential:
				primaryResidential = &k // «isp» у одного справочника ещё не «домашний»: считается голосом, второй берётся у запасных
			default:
				if len(k.Flags) > 0 {
					info.Flags = k.Flags
				}
			}
			if primaryResidential == nil {
				info.Detail = "справочник ipapi.is не назвал тип адреса"
			}
			break
		}
		// с 2026 года ipapi.is без ключа отдаёт только названия провайдера и сети (company и asn строками), без типа и признаков
		info.Detail = "справочник ipapi.is без ключа не отдаёт тип адреса"
	}
	// запасные справочники по очереди (приёмка Windows №12: с сети владельца без чужого VPN ip-api не отвечал, и тип адреса оставался «не определён»):
	// структурные источники первыми (ipquery.io, ip-api), затем тип по названию провайдера (ipwho.is, ip.guide)
	type src struct {
		name, tmpl string
		parse      func([]byte) (IPKindInfo, bool)
	}
	var tried, silent []string
	var residential []IPKindInfo // справочники, сказавшие «не дата-центр и не мобильная сеть»
	if primaryResidential != nil {
		residential = append(residential, *primaryResidential)
	}
	for _, f := range []src{
		{"ipquery.io", u.IPQuery, ParseIPQuery},
		{"ip-api.com", u.IPInfoFallback, ParseIPAPIKind},
		{"ipwho.is", u.IPWho, ParseIPWho},
		{"ip.guide", u.IPGuide, ParseIPGuide},
	} {
		if f.tmpl == "" {
			continue
		}
		tried = append(tried, f.name)
		r2, b2, err2 := fetch(ctx, c, fmt.Sprintf(f.tmpl, url.QueryEscape(ip)), false)
		if err2 != nil || r2.StatusCode != http.StatusOK {
			silent = append(silent, f.name)
			continue
		}
		k, ok := f.parse(b2)
		if !ok {
			continue
		}
		switch k.Kind {
		case IPDatacenter, IPMobile, IPBusiness:
			// положительный признак (дата-центр, мобильная сеть) надёжен: достаточно одного справочника
			return ip, country, k
		case IPResidential:
			// «не дата-центр» у одного справочника — это отсутствие признака, а не доказательство (приёмка Windows №14: ipquery.io сказал «домашний» про VPS,
			// а ip-api, до которого очередь не дошла, говорил «хостинг»): «домашний» только при согласии двух справочников
			residential = append(residential, k)
			if len(residential) >= 2 {
				names := []string{residential[0].Source, residential[1].Source}
				k.Source = strings.Join(names, " + ")
				return ip, country, k
			}
		default:
			if len(k.Flags) > 0 && info.Kind == IPUnknown {
				info.Flags = k.Flags
			}
		}
	}
	if len(tried) == 0 && primaryResidential != nil {
		return ip, country, *primaryResidential // запасных справочников нет вовсе: единственный ответ лучше, чем ничего
	}
	if len(residential) == 1 {
		info.Flags = residential[0].Flags
		info.Detail += fmt.Sprintf("; справочник %s не считает адрес дата-центром, но второго подтверждения нет, поэтому тип не назван", residential[0].Source)
	}
	if len(tried) > 0 {
		info.Detail += "; запасные справочники (" + strings.Join(tried, ", ") + ") не определили тип"
		if len(silent) > 0 {
			info.Detail += ", не ответили: " + strings.Join(silent, ", ")
		}
	}
	return ip, country, info
}

// ParseIPAPIKind разбирает ответ ip-api.com (поля mobile, proxy, hosting): запасной источник типа адреса.
func ParseIPAPIKind(b []byte) (IPKindInfo, bool) {
	var j struct {
		Status  string `json:"status"`
		Mobile  *bool  `json:"mobile"`
		Proxy   bool   `json:"proxy"`
		Hosting *bool  `json:"hosting"`
	}
	if json.Unmarshal(b, &j) != nil || j.Status != "success" || (j.Mobile == nil && j.Hosting == nil) {
		return IPKindInfo{}, false
	}
	out := IPKindInfo{Kind: IPUnknown, Source: "ip-api.com"}
	switch {
	case j.Mobile != nil && *j.Mobile:
		out.Kind = IPMobile
	case j.Hosting != nil && *j.Hosting:
		out.Kind = IPDatacenter
	case j.Hosting != nil && j.Mobile != nil:
		out.Kind = IPResidential
		out.Detail = "не дата-центр и не мобильная сеть; отличить домашнего абонента от офисного провайдера по этому справочнику нельзя"
	}
	if j.Proxy {
		out.Flags = append(out.Flags, "proxy")
	}
	return out, true
}

// ParseIPInfo разбирает ответ ipapi.is: приоритет мобильный → дата-центр → тип провайдера из company/asn.
func ParseIPInfo(b []byte) (IPKindInfo, bool) {
	var j struct {
		IsMobile     *bool `json:"is_mobile"`
		IsDatacenter *bool `json:"is_datacenter"`
		IsVPN        bool  `json:"is_vpn"`
		IsProxy      bool  `json:"is_proxy"`
		IsTor        bool  `json:"is_tor"`
		// company и asn — объекты в полном ответе и обычные строки в урезанном (без ключа): тип берём только из объекта
		Company json.RawMessage `json:"company"`
		ASN     json.RawMessage `json:"asn"`
	}
	if json.Unmarshal(b, &j) != nil {
		return IPKindInfo{}, false
	}
	objType := func(raw json.RawMessage) string {
		var o struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &o) != nil {
			return ""
		}
		return strings.ToLower(o.Type)
	}
	typ := objType(j.Company)
	if typ == "" {
		typ = objType(j.ASN)
	}
	if j.IsMobile == nil && j.IsDatacenter == nil && typ == "" {
		return IPKindInfo{}, false
	}
	out := IPKindInfo{Kind: IPUnknown, Source: "ipapi.is"}
	switch {
	case j.IsMobile != nil && *j.IsMobile:
		out.Kind = IPMobile
	case (j.IsDatacenter != nil && *j.IsDatacenter) || typ == "hosting":
		out.Kind = IPDatacenter
	case typ == "isp":
		out.Kind = IPResidential
	case typ == "business" || typ == "education" || typ == "government" || typ == "banking":
		out.Kind = IPBusiness
	}
	if j.IsVPN {
		out.Flags = append(out.Flags, "vpn")
	}
	if j.IsProxy {
		out.Flags = append(out.Flags, "proxy")
	}
	if j.IsTor {
		out.Flags = append(out.Flags, "tor")
	}
	if out.Kind == IPResidential {
		out.Detail = "тип провайдера «isp»: домашний или мелкий провайдер, но отличить домашнего абонента от хостинга под видом провайдера нельзя"
	}
	return out, true
}

// ParseIPQuery разбирает ответ api.ipquery.io (блок risk: is_mobile, is_datacenter, is_vpn, is_proxy, is_tor): структурный запасной источник.
func ParseIPQuery(b []byte) (IPKindInfo, bool) {
	var j struct {
		Risk *struct {
			Mobile     *bool `json:"is_mobile"`
			Datacenter *bool `json:"is_datacenter"`
			VPN        bool  `json:"is_vpn"`
			Tor        bool  `json:"is_tor"`
			Proxy      bool  `json:"is_proxy"`
		} `json:"risk"`
	}
	if json.Unmarshal(b, &j) != nil || j.Risk == nil || (j.Risk.Mobile == nil && j.Risk.Datacenter == nil) {
		return IPKindInfo{}, false
	}
	out := IPKindInfo{Kind: IPUnknown, Source: "ipquery.io"}
	switch {
	case j.Risk.Mobile != nil && *j.Risk.Mobile:
		out.Kind = IPMobile
	case j.Risk.Datacenter != nil && *j.Risk.Datacenter:
		out.Kind = IPDatacenter
	case j.Risk.Mobile != nil && j.Risk.Datacenter != nil:
		out.Kind = IPResidential
		out.Detail = "не дата-центр и не мобильная сеть; отличить домашнего абонента от офисного провайдера по этому справочнику нельзя"
	}
	if j.Risk.VPN {
		out.Flags = append(out.Flags, "vpn")
	}
	if j.Risk.Proxy {
		out.Flags = append(out.Flags, "proxy")
	}
	if j.Risk.Tor {
		out.Flags = append(out.Flags, "tor")
	}
	return out, true
}

// hostingWords и mobileWords — признаки в названии провайдера или сети; хостинги называются узнаваемо, а «домашний» провайдер по названию от офисного не
// отличается, поэтому по названию определяются только дата-центр и мобильная сеть, остальное остаётся неопределённым.
var (
	hostingWords = []string{"amazon", "aws", "google cloud", "google llc", "microsoft", "azure", "digitalocean", "hetzner", "ovh", "linode", "akamai", "vultr", "contabo", "oracle", "alibaba", "tencent", "cloudflare", "leaseweb", "choopa", "m247", "scaleway", "hosting", "datacenter", "data center", "vps", "selectel", "timeweb", "reg.ru", "aeza", "stark industries", "gcore", "g-core", "quadranet", "psychz", "zenlayer", "ucloud", "rackspace", "ionos", "kamatera", "upcloud"}
	mobileWords  = []string{"mobile", "wireless", "cellular", "lte", "gsm", "megafon", "beeline", "tele2", "t-mobile", "verizon wireless"}
)

// containsWord ищет слово в названии: короткие признаки («lte», «aws», «ovh», «vps», «gsm») только как отдельное слово, иначе «lte» находилось бы внутри
// «Alternate» и «Maltese», а «aws» внутри «Laws»; длинные ищутся подстрокой («hosting», «datacenter»).
func containsWord(name, w string) bool {
	if len(w) > 4 {
		return strings.Contains(name, w)
	}
	for i := 0; ; {
		j := strings.Index(name[i:], w)
		if j < 0 {
			return false
		}
		j += i
		before := j == 0 || !isLetterByte(name[j-1])
		after := j+len(w) >= len(name) || !isLetterByte(name[j+len(w)])
		if before && after {
			return true
		}
		i = j + 1
	}
}

func isLetterByte(b byte) bool { return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b >= 0x80 }

// ParseOrgKind определяет тип адреса по названию провайдера или сети (организация, isp, имя AS): запасной путь, когда справочник отдаёт только имена.
func ParseOrgKind(source string, names ...string) (IPKindInfo, bool) {
	name := strings.ToLower(strings.Join(names, " "))
	if strings.TrimSpace(name) == "" {
		return IPKindInfo{}, false
	}
	has := func(words []string) bool {
		for _, w := range words {
			if containsWord(name, w) {
				return true
			}
		}
		return false
	}
	out := IPKindInfo{Kind: IPUnknown, Source: source}
	switch {
	case has(mobileWords):
		out.Kind = IPMobile
		out.Detail = "тип определён по названию провайдера, а не по признаку справочника"
	case has(hostingWords):
		out.Kind = IPDatacenter
		out.Detail = "тип определён по названию провайдера, а не по признаку справочника"
	default:
		return IPKindInfo{}, false
	}
	return out, true
}

// ParseIPWho разбирает ответ ipwho.is: тип по названиям connection.org и connection.isp.
func ParseIPWho(b []byte) (IPKindInfo, bool) {
	var j struct {
		Success    bool `json:"success"`
		Connection struct {
			Org string `json:"org"`
			ISP string `json:"isp"`
		} `json:"connection"`
	}
	if json.Unmarshal(b, &j) != nil || !j.Success {
		return IPKindInfo{}, false
	}
	return ParseOrgKind("ipwho.is", j.Connection.Org, j.Connection.ISP)
}

// ParseIPGuide разбирает ответ ip.guide: тип по названию и организации автономной системы.
func ParseIPGuide(b []byte) (IPKindInfo, bool) {
	var j struct {
		Network struct {
			AS struct {
				Name string `json:"name"`
				Org  string `json:"organization"`
			} `json:"autonomous_system"`
		} `json:"network"`
	}
	if json.Unmarshal(b, &j) != nil {
		return IPKindInfo{}, false
	}
	return ParseOrgKind("ip.guide", j.Network.AS.Name, j.Network.AS.Org)
}
