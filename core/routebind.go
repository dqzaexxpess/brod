package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"

	"brod/store"
)

// Привязка профиля маршрутизации к источнику подписки и предложения профилей от самих подписок.
//
// Привязка: «узлы этого источника идут с профилем X». Когда пользователь подключается узлом источника с привязкой, включается профиль X
// (правила route.rules подменяются, VPN перезапускается один раз — делает вызывающий). Профиль, бывший активным до этого, запоминается
// (profilesDoc.AutoFrom); при подключении узла без привязки (или WARP) возвращается он. Смена узла внутри одного источника ничего не
// переключает: активный профиль уже тот. Ручной выбор профиля забывает «возврат».
//
// Предложение: подписка может прислать профиль в заголовке ответа (routing). Он только проверяется и кладётся в список предложений;
// ни профиль, ни привязка не создаются, пока владелец не примет предложение (AcceptRouteOffer).

// SetRouteOffers — ключ настройки со списком предложений (JSON). Не входит в белый список SetSetting и в резервную копию.
const SetRouteOffers = "route.offers"

// maxOffers — предел списка предложений (по одному на источник, источников обычно единицы).
const maxOffers = 50

// dropProfileRefs убирает ссылки на удалённый профиль.
func (d *profilesDoc) dropProfileRefs(id string) {
	for src, pid := range d.Bindings {
		if pid == id {
			delete(d.Bindings, src)
		}
	}
	if d.AutoFrom == id {
		d.AutoFrom = ""
	}
}

// SourceRouteProfiles возвращает привязки: источник → id профиля, и профиль, включённый автоматически «до возврата» (пусто, если не включён).
func (c *Core) SourceRouteProfiles() (bindings map[string]string, autoFrom string, err error) {
	profMu.Lock()
	defer profMu.Unlock()
	d, err := c.loadProfiles()
	if err != nil {
		return nil, "", err
	}
	out := map[string]string{}
	for k, v := range d.Bindings {
		out[k] = v
	}
	return out, d.AutoFrom, nil
}

// SetSourceRouteProfile привязывает профиль к источнику (profileID пусто — снять привязку). Активный профиль не меняется: привязка действует
// при следующем подключении узлом источника.
func (c *Core) SetSourceRouteProfile(source, profileID, initiator string) error {
	recs, err := c.st.Sources()
	if err != nil {
		return err
	}
	found := false
	for _, r := range recs {
		if r.ID == source {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("%w: источник %q не найден", store.ErrNotFound, source)
	}
	profMu.Lock()
	defer profMu.Unlock()
	d, err := c.loadProfiles()
	if err != nil {
		return err
	}
	what := "профиль снят"
	if profileID == "" {
		if _, had := d.Bindings[source]; !had {
			return nil
		}
		nb := map[string]string{}
		for k, v := range d.Bindings {
			if k != source {
				nb[k] = v
			}
		}
		d.Bindings = nb
	} else {
		i := d.find(profileID)
		if i < 0 {
			return fmt.Errorf("%w: профиль %q не найден", store.ErrNotFound, profileID)
		}
		if d.Bindings[source] == profileID {
			return nil
		}
		nb := map[string]string{}
		for k, v := range d.Bindings {
			nb[k] = v
		}
		nb[source] = profileID
		d.Bindings = nb
		what = "профиль «" + d.List[i].Name + "»"
	}
	if err := c.saveProfiles(d); err != nil {
		return err
	}
	c.bus.Publish(store.Event{Kind: EvSource, Initiator: initiator, Detail: source + ": " + what + " для узлов источника"})
	return nil
}

// ApplyNodeProfile вызывается после успешного Connect: включает привязанный профиль источника узла либо возвращает прежний (см. описание выше).
// changed — правила route.rules заменены, вызывающему нужно перезапустить VPN. Без привязок и без «возврата» ничего не читает из базы узлов.
func (c *Core) ApplyNodeProfile(nodeID, initiator string) (changed bool, err error) {
	profMu.Lock()
	defer profMu.Unlock()
	d, err := c.loadProfiles()
	if err != nil {
		return false, err
	}
	if len(d.Bindings) == 0 && d.AutoFrom == "" {
		return false, nil
	}
	srcs, err := c.st.NodeSources(nodeID)
	if err != nil {
		return false, err
	}
	target := ""
	for _, s := range srcs {
		if id, ok := d.Bindings[s]; ok && d.find(id) >= 0 {
			target = id
			break
		}
	}
	if target != "" {
		if target == d.Active {
			return false, nil
		}
		from := d.AutoFrom
		if from == "" {
			from = d.Active
		}
		if from == target {
			from = ""
		}
		if err := c.switchLocked(d, target, from, initiator); err != nil {
			return false, err
		}
		return true, nil
	}
	if d.AutoFrom == "" {
		return false, nil
	}
	back := d.AutoFrom
	if d.find(back) < 0 || back == d.Active {
		d.AutoFrom = ""
		return false, c.saveProfiles(d)
	}
	if err := c.switchLocked(d, back, "", initiator); err != nil {
		return false, err
	}
	return true, nil
}

// ---- резервная копия ----

// backupBindings: источник → название профиля (id профилей при восстановлении выдаются заново, поэтому в копии — названия).
func (c *Core) backupBindings() (map[string]string, error) {
	profMu.Lock()
	defer profMu.Unlock()
	d, err := c.loadProfiles()
	if err != nil {
		return nil, err
	}
	var out map[string]string
	for src, id := range d.Bindings {
		if i := d.find(id); i >= 0 {
			if out == nil {
				out = map[string]string{}
			}
			out[src] = d.List[i].Name
		}
	}
	return out, nil
}

// restoreBindings ставит привязки по названиям профилей; несуществующие источники и профили пропускаются с пояснением.
func (c *Core) restoreBindings(in map[string]string) (skipped []string, err error) {
	recs, err := c.st.Sources()
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, r := range recs {
		have[r.ID] = true
	}
	profMu.Lock()
	defer profMu.Unlock()
	d, err := c.loadProfiles()
	if err != nil {
		return nil, err
	}
	nb := map[string]string{}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, src := range keys {
		name := in[src]
		id := ""
		for _, p := range d.List {
			if strings.EqualFold(p.Name, name) {
				id = p.ID
			}
		}
		switch {
		case !have[src]:
			skipped = append(skipped, "привязка профиля: источника «"+src+"» нет")
		case id == "":
			skipped = append(skipped, "привязка профиля: профиля «"+name+"» нет")
		default:
			nb[src] = id
		}
	}
	d.Bindings = nb
	return skipped, c.saveProfiles(d)
}

// ---- предложения профилей от подписок ----

type routeOffer struct {
	Source  string      `json:"source"`
	Name    string      `json:"name"`
	Rules   []RouteRule `json:"rules"`
	Notes   []string    `json:"notes,omitempty"` // что из чужого формата не перенесено
	Hash    string      `json:"hash"`
	Offered time.Time   `json:"offered"`
}

type offersDoc struct {
	Offers []routeOffer      `json:"offers,omitempty"`
	Seen   map[string]string `json:"seen,omitempty"` // источник → хэш последнего разобранного заголовка (принят, отклонён, ожидает или не разобрался)
}

// RouteOffer — предложение профиля для показа.
type RouteOffer struct {
	Source  string      `json:"source"`
	Name    string      `json:"name"`
	Rules   []RouteRule `json:"rules"`
	Notes   []string    `json:"notes,omitempty"`
	Offered time.Time   `json:"offered"`
}

func (c *Core) loadOffers() offersDoc {
	var d offersDoc
	if v, ok, _ := c.st.Setting(SetRouteOffers); ok && v != "" {
		_ = json.Unmarshal([]byte(v), &d)
	}
	return d
}

func (c *Core) saveOffers(d offersDoc) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return c.st.SetSetting(SetRouteOffers, string(b))
}

// rangeWarning: правило с действием direct/block, которое совпадает со всем трафиком; чужой источник не должен проводить такое предложение.
func rangeWarning(r RouteRule) string {
	if r.Action == ActionProxy {
		return ""
	}
	for _, e := range r.Match.DomainRegex {
		if matchesAllRegex(e) {
			return "регулярное выражение совпадает со всем трафиком"
		}
	}
	for _, e := range r.Match.IPCIDR {
		if p, err := netip.ParsePrefix(e); err == nil && tooBroadPrefix(p) {
			return "подсеть " + e + " слишком широкая"
		}
	}
	return ""
}

// offerRouting разбирает профиль из заголовка подписки и кладёт его в предложения. Ничего не включает. Повторный тот же заголовок
// (по хэшу) молча пропускается: принятое и отклонённое не возвращается, пока источник не пришлёт другой профиль.
func (c *Core) offerRouting(source, text string) {
	sum := sha256.Sum256([]byte(text))
	hash := hex.EncodeToString(sum[:8])
	profMu.Lock()
	defer profMu.Unlock()
	od := c.loadOffers()
	if od.Seen[source] == hash {
		return
	}
	if od.Seen == nil {
		od.Seen = map[string]string{}
	}
	od.Seen[source] = hash
	fail := func(why string) {
		_ = c.saveOffers(od)
		c.bus.Publish(store.Event{Kind: EvSource, Initiator: "auto", Detail: source + ": профиль маршрутизации из подписки не принят: " + why})
	}
	doc, notes, err := parseProfileText(text)
	if err != nil {
		fail(err.Error())
		return
	}
	for i, r := range doc.Rules {
		if w := rangeWarning(r); w != "" {
			fail(fmt.Sprintf("правило %d: %s", i+1, w))
			return
		}
	}
	name := strings.TrimSpace(doc.Name)
	if name == "" {
		name = source
	}
	kept := od.Offers[:0:0]
	for _, o := range od.Offers {
		if o.Source != source {
			kept = append(kept, o)
		}
	}
	if len(kept) >= maxOffers {
		fail("слишком много предложений")
		return
	}
	od.Offers = append(kept, routeOffer{Source: source, Name: truncate(name, maxProfileName), Rules: doc.Rules, Notes: notes, Hash: hash, Offered: c.cfg.Now()})
	if err := c.saveOffers(od); err != nil {
		return
	}
	c.bus.Publish(store.Event{Kind: EvSource, Initiator: "auto", Detail: fmt.Sprintf("%s: подписка предлагает профиль маршрутизации «%s» (%d правил); ждёт подтверждения", source, name, len(doc.Rules))})
}

// RouteOffers возвращает ожидающие предложения.
func (c *Core) RouteOffers() []RouteOffer {
	profMu.Lock()
	defer profMu.Unlock()
	od := c.loadOffers()
	out := make([]RouteOffer, len(od.Offers))
	for i, o := range od.Offers {
		out[i] = RouteOffer{Source: o.Source, Name: o.Name, Rules: o.Rules, Notes: o.Notes, Offered: o.Offered}
	}
	return out
}

func (od *offersDoc) take(source string) (routeOffer, bool) {
	for i, o := range od.Offers {
		if o.Source == source {
			od.Offers = append(append([]routeOffer(nil), od.Offers[:i]...), od.Offers[i+1:]...)
			return o, true
		}
	}
	return routeOffer{}, false
}

// DismissRouteOffer отклоняет предложение; тот же профиль источник больше не предложит.
func (c *Core) DismissRouteOffer(source string) error {
	profMu.Lock()
	defer profMu.Unlock()
	od := c.loadOffers()
	if _, ok := od.take(source); !ok {
		return fmt.Errorf("%w: предложения от источника %q нет", store.ErrNotFound, source)
	}
	return c.saveOffers(od)
}

// AcceptRouteOffer создаёт профиль из предложения (не активирует) и, если bind, привязывает его к источнику. Правила проверяются заново.
func (c *Core) AcceptRouteOffer(source, name string, bind bool, initiator string) (RouteProfileInfo, error) {
	profMu.Lock()
	defer profMu.Unlock()
	od := c.loadOffers()
	o, ok := od.take(source)
	if !ok {
		return RouteProfileInfo{}, fmt.Errorf("%w: предложения от источника %q нет", store.ErrNotFound, source)
	}
	rules := cloneRules(o.Rules)
	for i := range rules {
		rules[i].ID = newRuleID()
		if err := rules[i].validate(); err != nil {
			return RouteProfileInfo{}, fmt.Errorf("%w: правило %d: %v", ErrInvalid, i+1, err)
		}
	}
	d, err := c.loadProfiles()
	if err != nil {
		return RouteProfileInfo{}, err
	}
	info, d, err := c.addImportedLocked(d, shareDoc{V: 1, Name: o.Name, Rules: rules}, name, initiator)
	if err != nil {
		return RouteProfileInfo{}, err
	}
	if bind {
		nb := map[string]string{}
		for k, v := range d.Bindings {
			nb[k] = v
		}
		nb[source] = info.ID
		d.Bindings = nb
		if err := c.saveProfiles(d); err != nil {
			return RouteProfileInfo{}, err
		}
	}
	if err := c.saveOffers(od); err != nil {
		return info, err
	}
	return info, nil
}

// dropSourceRouting убирает привязку и предложение удаляемого источника.
func (c *Core) dropSourceRouting(source string) {
	profMu.Lock()
	defer profMu.Unlock()
	if d, err := c.loadProfiles(); err == nil {
		if _, ok := d.Bindings[source]; ok {
			nb := map[string]string{}
			for k, v := range d.Bindings {
				if k != source {
					nb[k] = v
				}
			}
			d.Bindings = nb
			_ = c.saveProfiles(d)
		}
	}
	od := c.loadOffers()
	_, had := od.take(source)
	if _, seen := od.Seen[source]; had || seen {
		delete(od.Seen, source)
		_ = c.saveOffers(od)
	}
}
