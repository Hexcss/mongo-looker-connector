package gateway

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/admission"
	"github.com/Hexcss/mongo-looker-connector/internal/control"
)

type accountContextKey struct{}

func currentAccount(r *http.Request) control.Account {
	a, _ := r.Context().Value(accountContextKey{}).(control.Account)
	return a
}

func (s *Server) accountInfo(w http.ResponseWriter, r *http.Request) {
	reply(w, 200, currentAccount(r))
}

// Named sessions may use only explicit method/path pairs. Reporting requests
// still require their own scoped token, even for team owners.
func consoleAccess(a control.Account, r *http.Request) bool {
	path := r.URL.Path
	if a.Disabled || !control.ValidRole(a.Role) {
		return false
	}
	if a.Operator && a.Role == control.RoleOwner {
		return true
	}
	if r.URL.EscapedPath() != path {
		return false
	}
	if r.Method == "GET" && (path == "/api/v1/admin/me" || path == "/admin/" || path == "/admin/console.css" || path == "/admin/console.js" || path == "/admin/mark.svg" || path == "/admin/inter.woff2") {
		return true
	}
	if r.Method == "POST" && (path == "/api/v1/admin/end-session" || path == "/api/v1/admin/password") {
		return true
	}
	if a.MustChangePassword {
		return false
	}
	if path == "/api/v1/admin/bootstrap-owner" {
		return a.Operator
	}
	if a.Role == control.RoleOwner {
		return true
	}
	if r.Method == "GET" && path == "/api/v1/admin/datasets" {
		return true
	}
	if r.Method == "GET" && strings.HasPrefix(path, "/api/v1/admin/workspace/looker/") && connectionID.MatchString(strings.TrimPrefix(path, "/api/v1/admin/workspace/looker/")) {
		return true
	}
	if a.Role != control.RoleEditor {
		return false
	}
	if path == "/api/v1/admin/workspace/drafts" && r.Method == http.MethodGet {
		return true
	}
	if strings.HasPrefix(path, "/api/v1/admin/workspace/drafts/") && draftID.MatchString(strings.TrimPrefix(path, "/api/v1/admin/workspace/drafts/")) {
		return r.Method == http.MethodGet || r.Method == http.MethodDelete
	}
	switch r.Method {
	case "GET":
		return path == "/api/v1/admin/connections"
	case "POST":
		return path == "/api/v1/admin/impact" || path == "/api/v1/admin/datasets/validate" ||
			path == "/api/v1/admin/preview" || path == "/api/v1/admin/datasets" || path == "/api/v1/admin/workspace/preview" || path == "/api/v1/admin/workspace/explain" || path == "/api/v1/admin/workspace/open"
	case "PUT":
		return strings.HasPrefix(path, "/api/v1/admin/datasets/") && connectionID.MatchString(strings.TrimPrefix(path, "/api/v1/admin/datasets/"))
	}
	return false
}

func administrativeRequest(w http.ResponseWriter, r *http.Request, a control.Account) (*http.Request, bool) {
	if !consoleAccess(a, r) {
		fail(w, 403, "forbidden", "Your account cannot perform this action.")
		return nil, false
	}
	return r.WithContext(context.WithValue(r.Context(), accountContextKey{}, a)), true
}

// The hosted ingress limits each client before forwarding. The gateway
// independently bounds each normalized account and concurrent password checks.
func (s *Server) enableTeam(store control.TeamStore) {
	s.admin.team = store
	var accounts admission.Budget
	active := make(chan struct{}, 4)
	dummy, _, _ := control.NewAccount("unused@example.invalid", control.RoleViewer, false)
	s.mux.HandleFunc("POST /api/v1/hosted/login", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var body struct{ Email, Password string }
		if !adminBody(w, r, &body) {
			return
		}
		id, err := control.AccountID(body.Email)
		finish := accounts.Begin(id, 10*time.Second, 8, 2)
		if finish == nil {
			loginBusy(w)
			return
		}
		rejected := false
		select {
		case active <- struct{}{}:
			defer func() { <-active; finish(rejected) }()
		default:
			finish(false)
			loginBusy(w)
			return
		}
		var a control.Account
		if err == nil {
			a, err = store.Account(r.Context(), id)
		}
		if err != nil && !errors.Is(err, control.ErrNotFound) && !errors.Is(err, control.ErrInvalid) {
			controlError(w, err)
			return
		}
		candidate := a
		if err != nil || a.Disabled {
			candidate = dummy
		}
		if !candidate.PasswordMatches(body.Password) || err != nil || a.Disabled {
			rejected = true
			fail(w, 401, "unauthorized", "The email or password is incorrect.")
			return
		}
		raw, end, err := store.MintAccountSession(r.Context(), a)
		if err != nil {
			controlError(w, err)
			return
		}
		reply(w, 200, map[string]any{"session": raw, "expiresAt": end})
	})
	s.mux.HandleFunc("GET /api/v1/admin/users", func(w http.ResponseWriter, r *http.Request) {
		list, err := store.Accounts(r.Context())
		if err != nil {
			controlError(w, err)
			return
		}
		if list == nil {
			list = []control.Account{}
		}
		slices.SortFunc(list, func(a, b control.Account) int { return strings.Compare(a.Email, b.Email) })
		reply(w, 200, map[string]any{"users": list})
	})
	s.mux.HandleFunc("POST /api/v1/admin/bootstrap-owner", s.audited("user.bootstrap", s.createAccount))
	s.mux.HandleFunc("POST /api/v1/admin/users", s.audited("user.create", s.createAccount))
	s.mux.HandleFunc("PUT /api/v1/admin/users/{id}", s.audited("user.update", s.modifyAccount))
	s.mux.HandleFunc("POST /api/v1/admin/users/{id}/reset-password", s.audited("user.reset_password", s.modifyAccount))
	s.mux.HandleFunc("POST /api/v1/admin/password", s.audited("user.password", s.changePassword))
}

func loginBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "10")
	fail(w, 429, "rate_limited", "Too many sign-in attempts. Try again shortly.")
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) {
	var body struct{ Email, Role string }
	if !adminBody(w, r, &body) {
		return
	}
	primary := r.URL.Path == "/api/v1/admin/bootstrap-owner"
	if primary {
		if !currentAccount(r).Operator {
			fail(w, 403, "forbidden", "Operator access is required for initialization.")
			return
		}
		body.Role = control.RoleOwner
	}
	a, password, err := control.NewAccount(body.Email, body.Role, primary)
	if err == nil {
		if primary {
			err = s.admin.team.BootstrapAccount(r.Context(), a)
		} else {
			err = s.admin.team.CreateAccount(r.Context(), a)
		}
	}
	if err != nil {
		controlError(w, err)
		return
	}
	auditSuccess(r, a.ID, a.Revision)
	reply(w, 201, map[string]any{"user": a, "temporaryPassword": password})
}

func (s *Server) modifyAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if len(id) != 64 || !connectionID.MatchString(id) {
		invalidRequest(w)
		return
	}
	me := currentAccount(r)
	if id == me.ID {
		fail(w, 403, "forbidden", "Use your profile to change your password.")
		return
	}
	a, err := s.admin.team.Account(r.Context(), id)
	if err != nil {
		controlError(w, err)
		return
	}
	// Compare the version the owner reviewed, including for no-op edits.
	// Keep it for the conditional write in case another owner saves next.
	var change struct {
		Revision string
		Role     string
		Disabled *bool
	}
	var reset struct{ Revision string }
	var reviewed string
	if r.Method == http.MethodPut {
		if !adminBody(w, r, &change) {
			return
		}
		if !control.ValidRole(change.Role) || change.Disabled == nil {
			invalidRequest(w)
			return
		}
		reviewed = change.Revision
	} else {
		if a.Primary && !me.Operator {
			fail(w, 403, "forbidden", "Only the operator can reset the primary owner's password.")
			return
		}
		if !adminBody(w, r, &reset) {
			return
		}
		reviewed = reset.Revision
	}
	if strings.TrimSpace(reviewed) == "" {
		invalidRequest(w)
		return
	}
	if a.Revision != reviewed {
		controlError(w, control.ErrConflict)
		return
	}
	result := map[string]any{}
	if r.Method == http.MethodPut {
		if a.Primary && (change.Role != control.RoleOwner || *change.Disabled) {
			fail(w, 403, "forbidden", "The primary owner must remain active.")
			return
		}
		if a.Role == change.Role && a.Disabled == *change.Disabled {
			auditSuccess(r, a.ID, a.Revision)
			reply(w, 200, map[string]any{"user": a})
			return
		}
		a.Role = change.Role
		a.Disabled = *change.Disabled
		a.Revision = rand.Text()
	} else {
		password := rand.Text()
		if err = a.SetPassword(password, true); err != nil {
			controlError(w, err)
			return
		}
		result["temporaryPassword"] = password
	}
	if err = s.admin.team.UpdateAccount(r.Context(), a, reviewed); err != nil {
		controlError(w, err)
		return
	}
	auditSuccess(r, a.ID, a.Revision)
	result["user"] = a
	reply(w, 200, result)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	a := currentAccount(r)
	if a.Operator || a.ID == "" {
		fail(w, 403, "forbidden", "Use a named console account to change its password.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct{ CurrentPassword, NewPassword string }
	if !adminBody(w, r, &body) {
		return
	}
	if !a.PasswordMatches(body.CurrentPassword) {
		fail(w, 403, "forbidden", "The current password is incorrect.")
		return
	}
	if body.CurrentPassword == body.NewPassword {
		invalidRequest(w)
		return
	}
	old := a.Revision
	if err := a.SetPassword(body.NewPassword, false); err != nil {
		controlError(w, err)
		return
	}
	if err := s.admin.team.UpdateAccount(r.Context(), a, old); err != nil {
		controlError(w, err)
		return
	}
	auditSuccess(r, a.ID, a.Revision)
	w.WriteHeader(http.StatusNoContent)
}
