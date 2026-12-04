package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"

	"chabagan/internal/core/domain"
	"chabagan/internal/platform/config"
)

// Auth issues and verifies short-lived HS256 tokens for the seeded demo users
// (statement Section 5: demo accounts with a role switcher, no production identity).
// Roles come from server config, never from the client. Permissions are decided in
// the domain (domain.Authorize).
type Auth struct {
	secret []byte
	ttl    time.Duration
	users  []config.DemoUser
	now    func() time.Time
}

// NewAuth builds the authenticator.
func NewAuth(secret string, ttl time.Duration, users []config.DemoUser) *Auth {
	return &Auth{secret: []byte(secret), ttl: ttl, users: users, now: time.Now}
}

type claims struct {
	jwt.RegisteredClaims
	Role domain.Role `json:"role"`
	Name string      `json:"name"`
}

const issuer = "cha-bagan-ops-ai"

// Issue signs a token for a demo user.
func (a *Auth) Issue(userID string) (string, time.Time, config.DemoUser, error) {
	u, ok := a.user(userID)
	if !ok {
		return "", time.Time{}, u, domain.ErrNotFound("user", userID)
	}
	exp := a.now().Add(a.ttl)
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: u.ID, Issuer: issuer, IssuedAt: jwt.NewNumericDate(a.now()), ExpiresAt: jwt.NewNumericDate(exp)},
		Role:             u.Role, Name: u.Name,
	})
	s, err := tok.SignedString(a.secret)
	return s, exp, u, err
}

// verify returns the actor for a token. The role is re-read from config so a
// changed role takes effect immediately.
func (a *Auth) verify(raw string) (domain.Actor, error) {
	var c claims
	_, err := jwt.ParseWithClaims(raw, &c, func(*jwt.Token) (any, error) { return a.secret, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(issuer), jwt.WithExpirationRequired(), jwt.WithTimeFunc(a.now))
	if err != nil {
		return domain.Actor{}, err
	}
	u, ok := a.user(c.Subject)
	if !ok {
		return domain.Actor{}, jwt.ErrTokenInvalidSubject
	}
	return domain.Actor{ID: u.ID, Name: u.Name, Role: u.Role}, nil
}

func (a *Auth) user(id string) (config.DemoUser, bool) {
	for _, u := range a.users {
		if u.ID == id {
			return u, true
		}
	}
	return config.DemoUser{}, false
}

// withHolders adds "held_by" (user names per required role) to a FORBIDDEN context,
// so the error states the permission required and who holds it.
func (a *Auth) withHolders(ctx map[string]any) map[string]any {
	roles, _ := ctx["required_roles"].([]string)
	if len(roles) == 0 {
		return ctx
	}
	out := make(map[string]any, len(ctx)+1)
	for k, v := range ctx {
		out[k] = v
	}
	holders := []string{}
	for _, u := range a.users {
		if slices.Contains(roles, string(u.Role)) {
			holders = append(holders, u.Name+" ("+u.ID+")")
		}
	}
	out["held_by"] = holders
	return out
}

type actorKey struct{}

var anonymous = domain.Actor{ID: "anonymous", Name: "Anonymous viewer", Role: domain.RoleViewer}

func actorFrom(ctx context.Context) domain.Actor {
	if a, ok := ctx.Value(actorKey{}).(domain.Actor); ok {
		return a
	}
	return anonymous
}

// identify attaches the caller's actor. A missing token means a read-only viewer.
// An invalid or expired token is a 401, never silently downgraded.
func (s *server) identify(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if h == "" {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, anonymous)))
			return
		}
		raw, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			s.fail(w, r, &domain.Error{Code: domain.CodeUnauthenticated, Message: "Authorization header must be 'Bearer <token>'",
				Detail: "sign in with POST /api/auth/login"})
			return
		}
		actor, err := s.Auth.verify(strings.TrimSpace(raw))
		if err != nil {
			s.fail(w, r, &domain.Error{Code: domain.CodeUnauthenticated, Message: "token is invalid or expired",
				Detail: "sign in again with POST /api/auth/login"})
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, actor)))
	})
}

// requireUser refuses anonymous callers on mutating routes.
func (s *server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if actorFrom(r.Context()).Role == domain.RoleViewer {
			s.fail(w, r, &domain.Error{Code: domain.CodeUnauthenticated, Message: "this action needs a signed-in user",
				Detail: "sign in with POST /api/auth/login using a demo user from GET /api/auth/users"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) mountAuth(api chi.Router) {
	api.Get("/auth/users", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": s.Auth.users})
	})
	api.Get("/auth/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, actorFrom(r.Context()))
	})
	api.With(s.rateLimit).Post("/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			UserID string `json:"user_id"`
		}
		if err := decode(r, &req); err != nil {
			s.fail(w, r, err)
			return
		}
		if strings.TrimSpace(req.UserID) == "" {
			s.fail(w, r, domain.ErrValidation("user_id", "is required (see GET /api/auth/users)"))
			return
		}
		tok, exp, u, err := s.Auth.Issue(req.UserID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"token": tok, "token_type": "Bearer", "expires_at": exp.UTC(), "user": u})
	})
}
