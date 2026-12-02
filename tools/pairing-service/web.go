package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const webCookie = "pairing_service_session"

// setWebCookie keeps a browser sign-in for the status page. Lax (not Strict)
// so the cookie arrives on the redirect back from the OIDC provider; actions
// are POSTs that also check the Origin.
func (s *server) setWebCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     webCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionLifetime.Seconds()),
		HttpOnly: true,
		Secure:   strings.HasPrefix(s.cfg.PublicURL, "https://"),
		SameSite: http.SameSiteLaxMode,
	})
}

// webSession is the status page's signed-in browser, or nil.
func (s *server) webSession(r *http.Request) *session {
	cookie, err := r.Cookie(webCookie)
	if err != nil || cookie.Value == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[cookie.Value]
	if sess == nil || time.Now().After(sess.expires) {
		return nil
	}
	return sess
}

// sameOrigin accepts only requests the status page itself sent: their
// Origin (or, when a browser sends none or "null", their Referer) is this
// service, under its public URL or the address the page was opened on.
func (s *server) sameOrigin(r *http.Request) bool {
	allowed := func(raw string) bool {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return false
		}
		if public, err := url.Parse(s.cfg.PublicURL); err == nil && u.Scheme == public.Scheme && u.Host == public.Host {
			return true
		}
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		return u.Scheme == scheme && strings.EqualFold(u.Host, r.Host)
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "null" {
		return allowed(origin)
	}
	return allowed(r.Header.Get("Referer"))
}

func (s *server) withWeb(next apiHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.sameOrigin(r) {
			page(w, r, http.StatusForbidden, "error", "Nicht erlaubt", "Not allowed",
				"Diese Aktion geht nur von der Statusseite aus.", "This action only works from the status page.")
			return
		}
		sess := s.webSession(r)
		if sess == nil {
			http.Redirect(w, r, "/login?web=1", http.StatusSeeOther)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		next(w, r, sess)
	}
}

func (s *server) handleWebLogout(w http.ResponseWriter, r *http.Request, _ *session) {
	if cookie, err := r.Cookie(webCookie); err == nil {
		s.mu.Lock()
		delete(s.sessions, cookie.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: webCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// handleWebStopAll ends every running stream on the host.
func (s *server) handleWebStopAll(w http.ResponseWriter, r *http.Request, sess *session) {
	clients, err := s.vibepollo.Clients()
	if err != nil {
		s.event(eventError, "Streams beenden fehlgeschlagen", "Stopping streams failed", err.Error())
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	stopped := 0
	var problems []string
	for _, c := range clients {
		if connected, _ := c["connected"].(bool); connected {
			if err := s.vibepollo.Disconnect(clientUUID(c)); err != nil {
				problems = append(problems, err.Error())
				continue
			}
			stopped++
		}
	}
	s.event(eventOK, fmt.Sprintf("%d Stream(s) beendet von %s", stopped, sess.identity.Name),
		fmt.Sprintf("%d stream(s) stopped by %s", stopped, sess.identity.Name), strings.Join(problems, "; "))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *server) handleWebFixSettings(w http.ResponseWriter, r *http.Request, sess *session) {
	restart, changed, err := s.fixHostSettings()
	switch {
	case err != nil:
		s.event(eventError, "Host-Einstellungen nicht gesetzt", "Host settings not set", err.Error())
	case len(changed) == 0:
		s.event(eventInfo, "Host-Einstellungen passten schon", "Host settings were right already", "")
	default:
		de, en := "", ""
		if restart {
			de, en = " – Vibepollo neu starten, damit sie gelten", " – restart Vibepollo for them to apply"
		}
		s.event(eventOK, "Host-Einstellungen gesetzt von "+sess.identity.Name+de,
			"Host settings set by "+sess.identity.Name+en, strings.Join(changed, ", "))
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *server) handleWebUpdate(w http.ResponseWriter, r *http.Request, sess *session) {
	release := s.availableUpdate()
	if release == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err := s.installUpdate(release); err != nil {
		s.event(eventError, "Update fehlgeschlagen", "Update failed", err.Error())
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.event(eventOK, "Update auf "+release.Version+" installiert von "+sess.identity.Name+" – Neustart",
		"Updated to "+release.Version+" by "+sess.identity.Name+" – restarting", "")
	page(w, r, http.StatusOK, "ok", "Update wird installiert", "Installing the update",
		"Der Dienst startet gleich mit Version "+release.Version+" neu. Diese Seite in ein paar Sekunden neu laden.",
		"The service restarts with version "+release.Version+" in a moment. Reload this page in a few seconds.")
	go func() {
		time.Sleep(500 * time.Millisecond)
		s.restartAfterUpdate()
	}()
}

type runningStream struct {
	Name   string `json:"name"`
	Device string `json:"device"`
	Active bool   `json:"active"`
}

// running lists the host's streams right now, with the Moonlight
// installation each belongs to.
func (s *server) running(clients []map[string]any) []runningStream {
	owner := map[string]string{}
	activeUUID := map[string]bool{}
	if s.state != nil {
		installations, active := s.state.List()
		for _, inst := range installations {
			for _, u := range inst.UUIDs {
				owner[u] = inst.Label
				activeUUID[u] = inst.ID == active
			}
		}
	}
	list := []runningStream{}
	for _, c := range clients {
		if connected, _ := c["connected"].(bool); connected {
			list = append(list, runningStream{Name: clientName(c), Device: owner[clientUUID(c)], Active: activeUUID[clientUUID(c)]})
		}
	}
	return list
}

// handleStatusJSON feeds the status page's live view.
func (s *server) handleStatusJSON(w http.ResponseWriter, r *http.Request) {
	clients, err := s.vibepollo.Clients()
	answer := map[string]any{"vibepollo": err == nil, "version": version}
	if release := s.availableUpdate(); release != nil {
		answer["update"] = release.Version
	}
	if err == nil {
		answer["running"] = s.running(clients)
	}
	writeJSON(w, http.StatusOK, answer)
}
