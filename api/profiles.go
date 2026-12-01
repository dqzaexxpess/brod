package api

import (
	"net/http"
	"strings"

	"brod/core"
)

// Профили маршрутизации (только владелец): список, создание, переименование, удаление, переключение, ссылка и импорт.

func (s *Server) profilesList(w http.ResponseWriter) {
	ps, err := s.core().RouteProfiles()
	if err != nil {
		fail(w, err)
		return
	}
	active := ""
	for _, p := range ps {
		if p.Active {
			active = p.ID
		}
	}
	bind, autoFrom, _ := s.core().SourceRouteProfiles()
	writeJSON(w, 200, map[string]any{"active": active, "profiles": ps, "bindings": bind, "auto_from": autoFrom})
}

func (s *Server) profilesGet(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	s.profilesList(w)
}

func (s *Server) profilesCreate(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	var in struct {
		Name string `json:"name"`
		From string `json:"from"`
	}
	if !decode(w, r, &in) {
		return
	}
	p, err := s.core().CreateRouteProfile(in.Name, in.From, caller(r))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, p)
}

func (s *Server) profilesImport(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	var in struct {
		Text string `json:"text"`
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	if t := strings.TrimSpace(in.Text); strings.HasPrefix(t, "https://") { // профиль по адресу: скачивается ядром, дальше тот же строгий разбор
		text, err := s.core().FetchProfileText(r.Context(), t)
		if err != nil {
			fail(w, err)
			return
		}
		in.Text = text
	}
	p, err := s.core().ImportRouteProfile(in.Text, in.Name, caller(r))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, p)
}

func (s *Server) profilesRename(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.core().RenameRouteProfile(r.PathValue("id"), in.Name, caller(r)); err != nil {
		fail(w, err)
		return
	}
	s.profilesList(w)
}

func (s *Server) profilesDelete(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	if err := s.core().DeleteRouteProfile(r.PathValue("id"), caller(r)); err != nil {
		fail(w, err)
		return
	}
	s.profilesList(w)
}

func (s *Server) profilesShare(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	link, err := s.core().ShareRouteProfile(r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"link": link})
}

// profilesActivate переключает профиль и применяет правила: включённый VPN перезапускается (как после PUT /v1/route-rules).
func (s *Server) profilesActivate(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	if err := s.core().ActivateRouteProfile(r.PathValue("id"), caller(r)); err != nil {
		fail(w, err)
		return
	}
	out := map[string]any{}
	if s.VPN != nil {
		st, err := s.VPN.Reload()
		out["vpn"] = st
		if err != nil {
			out["reload_error"] = err.Error()
		}
	}
	rs, err := s.core().RouteRules()
	if err != nil {
		fail(w, err)
		return
	}
	if rs == nil {
		rs = []core.RouteRule{}
	}
	ps, _ := s.core().RouteProfiles()
	out["rules"], out["profiles"] = rs, ps
	writeJSON(w, 200, out)
}

// applyNodeProfile после успешного подключения узла включает привязанный к его источнику профиль маршрутизации (или возвращает прежний)
// и перезапускает VPN, только если правила действительно сменились. Результат кладётся в out: route_profile при смене, route_profile_error
// и reload_error при сбое (само подключение при этом удалось).
func (s *Server) applyNodeProfile(out map[string]any, nodeID, initiator string) {
	changed, err := s.core().ApplyNodeProfile(nodeID, initiator)
	if err != nil {
		out["route_profile_error"] = err.Error()
		return
	}
	if !changed {
		return
	}
	out["route_profile"] = true
	if s.VPN != nil {
		if _, err := s.VPN.Reload(); err != nil {
			out["reload_error"] = err.Error()
		}
	}
}

// sourceRouteProfile привязывает профиль маршрутизации к источнику подписки (пустое имя профиля снимает привязку).
func (s *Server) sourceRouteProfile(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	var in struct {
		Profile string `json:"profile"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.core().SetSourceRouteProfile(r.PathValue("name"), in.Profile, caller(r)); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// offersList: профили маршрутизации, которые прислали подписки и которые ждут решения владельца.
func (s *Server) offersList(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	writeJSON(w, 200, map[string]any{"offers": s.core().RouteOffers()})
}

// offerAccept создаёт профиль из предложения (не включая его), по желанию привязывая к источнику.
func (s *Server) offerAccept(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	var in struct {
		Name string `json:"name"`
		Bind bool   `json:"bind"`
	}
	if !decode(w, r, &in) {
		return
	}
	p, err := s.core().AcceptRouteOffer(r.PathValue("source"), in.Name, in.Bind, caller(r))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, p)
}

func (s *Server) offerDismiss(w http.ResponseWriter, r *http.Request) {
	if !onlyUser(w, r) {
		return
	}
	if err := s.core().DismissRouteOffer(r.PathValue("source")); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
