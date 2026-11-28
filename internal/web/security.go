package web

import (
	"context"
	"crypto/subtle"
	"net/http"
	"time"
)

type contextKey string

const sessionKey contextKey = "sesion"

// requireAuth exige la cookie de sesión. Sin ella manda a /acceso; la raíz con ?codigo= intenta
// entrar con el código de acceso.
func (s *Server) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := s.sessionFrom(r)
		if sess == nil {
			if r.URL.Path == "/" && r.URL.Query().Get("codigo") != "" {
				s.enterWithCode(w, r)

				return
			}

			http.Redirect(w, r, "/acceso", http.StatusSeeOther)

			return
		}

		next(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)))
	}
}

// requireAuth exige sesión y, además, que el programa ya sepa a quién pertenece (sector y tesorero): en el primer
// arranque todo lleva a /identidad. Solo identidad, copias y salir quedan libres de esa condición.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return s.requireSession(func(w http.ResponseWriter, r *http.Request) {
		if _, registered, err := s.cfg.Store.Identity(); err == nil && !registered {
			http.Redirect(w, r, "/identidad", http.StatusSeeOther)

			return
		}

		next(w, r)
	})
}

// checkOrigin verifica que todo POST venga del origen propio del servidor local. Así se bloquea
// que otra página (o un rebind de DNS, que el chequeo de Host ya frena) haga POST desde afuera.
func (s *Server) checkOrigin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !sameOrigin(r) {
			http.Error(w, "Petición rechazada: origen o método no permitido.", http.StatusForbidden)

			return
		}

		next(w, r)
	}
}

// sameOrigin dice si el POST salió de una página de este mismo servidor. El navegador manda Origin con el
// origen propio; si el Origin falta o es «null» (algunos navegadores lo hacen según la política de referrer),
// vale la cabecera Sec-Fetch-Site, que el navegador pone y la página no puede falsear.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "http://"+r.Host {
		return true
	}

	return (origin == "" || origin == "null") && r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

// sessionFrom devuelve la sesión de la cookie, o nil si no hay, ya caducó o ya no vale.
func (s *Server) sessionFrom(r *http.Request) *session {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	sess := s.sessions[cookie.Value]
	if sess == nil {
		return nil
	}

	if time.Since(sess.created) > sessionTTL {
		delete(s.sessions, cookie.Value)

		return nil
	}

	return sess
}

// newSession crea una sesión con su token CSRF y pone la cookie en la respuesta.
func (s *Server) newSession(w http.ResponseWriter) (*session, error) {
	id, err := randomHex(32)
	if err != nil {
		return nil, err
	}

	csrf, err := randomHex(32)
	if err != nil {
		return nil, err
	}

	sess := &session{csrf: csrf, created: time.Now()}

	s.mu.Lock()
	s.sessions[id] = sess
	s.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})

	return sess, nil
}

// validCode compara el código de acceso en tiempo constante. Si no cuadra, registra el intento
// fallido y frena la fuerza bruta local.
func (s *Server) validCode(code string) bool {
	if subtle.ConstantTimeCompare([]byte(code), []byte(s.code)) == 1 {
		return true
	}

	s.throttleFailure()

	return false
}

// throttleFailure anota un intento fallido y, si se pasan de failLimit en failWindow, duerme
// failSleep antes de que el handler responda.
func (s *Server) throttleFailure() {
	s.mu.Lock()

	cutoff := time.Now().Add(-s.failWindow)
	kept := s.failures[:0]

	for _, at := range s.failures {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}

	s.failures = append(kept, time.Now())
	excess := len(s.failures) > s.failLimit

	s.mu.Unlock()

	if excess {
		time.Sleep(s.failSleep)
	}
}

// enterWithCode entra con el código que llegó en la URL: crea la sesión y redirige a la raíz
// sin el código. Si no cuadra, muestra la pantalla de acceso con el error.
func (s *Server) enterWithCode(w http.ResponseWriter, r *http.Request) {
	if s.validCode(r.URL.Query().Get("codigo")) {
		if _, err := s.newSession(w); err != nil {
			s.renderError(w, r, http.StatusInternalServerError, "No se pudo crear la sesión.")

			return
		}

		http.Redirect(w, r, "/", http.StatusSeeOther)

		return
	}

	s.renderAcceso(w, r, http.StatusUnauthorized, "El código de acceso no es correcto.")
}

// checkCSRF verifica el token del formulario contra el de la sesión, en tiempo constante.
// Hay que llamarlo después de parsear el formulario (ParseForm o ParseMultipartForm).
func (s *Server) checkCSRF(r *http.Request) bool {
	sess, _ := r.Context().Value(sessionKey).(*session)
	if sess == nil {
		return false
	}

	return subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(sess.csrf)) == 1
}

func sessionOf(r *http.Request) *session {
	sess, _ := r.Context().Value(sessionKey).(*session)

	return sess
}

// addFlash deja un aviso para la siguiente página que se muestre (tras un POST redirigido).
func (s *Server) addFlash(r *http.Request, kind, text string) {
	sess := sessionOf(r)
	if sess == nil {
		return
	}

	s.mu.Lock()
	sess.flashes = append(sess.flashes, flash{Kind: kind, Text: text})
	s.mu.Unlock()
}

// addFieldErrors deja errores asociados a cada campo para que el GET posterior al POST los
// muestre junto al control, sin perder el patrón PRG.
func (s *Server) addFieldErrors(r *http.Request, errors map[string]string) {
	sess := sessionOf(r)
	if sess == nil || len(errors) == 0 {
		return
	}

	s.mu.Lock()
	if sess.fieldErrors == nil {
		sess.fieldErrors = make(map[string]string)
	}
	for field, text := range errors {
		sess.fieldErrors[field] = text
	}
	s.mu.Unlock()
}

// takeFlashes saca los avisos pendientes de la sesión.
func (s *Server) takeFlashes(r *http.Request) []flash {
	sess := sessionOf(r)
	if sess == nil {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	pending := sess.flashes
	sess.flashes = nil

	return pending
}

// takeFieldErrors saca los errores de campo pendientes de la sesión.
func (s *Server) takeFieldErrors(r *http.Request) map[string]string {
	sess := sessionOf(r)
	if sess == nil {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	pending := sess.fieldErrors
	sess.fieldErrors = nil

	return pending
}
