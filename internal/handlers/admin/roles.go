package admin

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/models"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/admin"
)

// Roles shows the owner-only roles page: role checkboxes and ownership
// transfer.
func (h *Handler) Roles(w http.ResponseWriter, r *http.Request) {
	message := ""
	switch r.URL.Query().Get("msg") {
	case "created":
		message = "Role created."
	case "updated":
		message = "Role saved."
	case "deleted":
		message = "Role deleted."
	}
	h.renderRolesPage(w, r, message)
}

func (h *Handler) renderRolesPage(w http.ResponseWriter, r *http.Request, message string) {
	ctx := r.Context()
	roles, err := h.Services.Roles.List(ctx)
	if err != nil {
		log.Printf("admin: loading roles: %v", err)
		http.Error(w, "Failed to load roles", http.StatusInternalServerError)
		return
	}
	users, err := h.Services.Users.GetAll(ctx)
	if err != nil {
		log.Printf("admin: loading staff for roles page: %v", err)
		http.Error(w, "Failed to load roles", http.StatusInternalServerError)
		return
	}
	staff := make([]models.User, 0, len(users))
	for _, user := range users {
		if !user.IsOwner && !user.Disabled && user.RoleID != uuid.Nil {
			staff = append(staff, user)
		}
	}
	data := admin.RolesPageData{
		Roles:       roles,
		Permissions: auth.AllPermissions(),
		Staff:       staff,
		Message:     message,
	}
	if r.Header.Get("HX-Request") == "true" {
		admin.RolesContent(data).Render(ctx, w)
		return
	}
	admin.Roles(data, h.getAdminUser(r)).Render(ctx, w)
}

// parseRoleForm reads the name and ticked permissions of a role form.
func parseRoleForm(r *http.Request) (string, []string, string) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		return "", nil, "Enter a role name."
	}
	if utf8.RuneCountInString(name) > 255 {
		return "", nil, "The role name can be at most 255 characters."
	}
	return name, auth.NormalizePermissions(r.PostForm["permissions"]), ""
}

func (h *Handler) roleFailed(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	if msg := userErrorMessage(err); msg != "" {
		h.renderRolesPage(w, r, msg)
		return
	}
	log.Printf("admin: %s: %v", strings.ToLower(fallback), err)
	http.Error(w, fallback, http.StatusInternalServerError)
}

// RoleCreate adds a role. Only the owner reaches this handler.
func (h *Handler) RoleCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	name, perms, msg := parseRoleForm(r)
	if msg != "" {
		h.renderRolesPage(w, r, msg)
		return
	}
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	if _, err := h.Services.Roles.Create(r.Context(), session.UserID, name, perms); err != nil {
		h.roleFailed(w, r, err, "Failed to create role")
		return
	}
	http.Redirect(w, r, "/admin/roles?msg=created", http.StatusSeeOther)
}

// RoleUpdate saves one role's name and permissions.
func (h *Handler) RoleUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	name, perms, msg := parseRoleForm(r)
	if msg != "" {
		h.renderRolesPage(w, r, msg)
		return
	}
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	if _, err := h.Services.Roles.Update(r.Context(), session.UserID, id, name, perms); err != nil {
		if errors.Is(err, services.ErrRoleNotFound) {
			http.NotFound(w, r)
			return
		}
		h.roleFailed(w, r, err, "Failed to save role")
		return
	}
	http.Redirect(w, r, "/admin/roles?msg=updated", http.StatusSeeOther)
}

// RoleDelete removes a role that nobody holds.
func (h *Handler) RoleDelete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	if err := h.Services.Roles.Delete(r.Context(), session.UserID, id); err != nil {
		if errors.Is(err, services.ErrRoleNotFound) {
			http.NotFound(w, r)
			return
		}
		h.roleFailed(w, r, err, "Failed to delete role")
		return
	}
	http.Redirect(w, r, "/admin/roles?msg=deleted", http.StatusSeeOther)
}

// RoleTransfer starts or confirms an ownership transfer. Without confirm=yes
// it shows a confirmation page; with confirm=yes it swaps owners in one step.
func (h *Handler) RoleTransfer(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	targetID, err := uuid.Parse(r.PostFormValue("user_id"))
	if err != nil {
		h.renderRolesPage(w, r, "Choose a staff member.")
		return
	}
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}

	if r.PostFormValue("confirm") != "yes" {
		target, err := h.Services.Users.GetByID(r.Context(), targetID)
		if err != nil {
			if errors.Is(err, services.ErrUserNotFound) {
				h.renderRolesPage(w, r, "Choose a staff member.")
				return
			}
			h.roleFailed(w, r, err, "Failed to load staff member")
			return
		}
		if target.IsOwner || target.Disabled || target.RoleID == uuid.Nil {
			h.renderRolesPage(w, r, "Choose an enabled staff member with a role.")
			return
		}
		admin.ConfirmTransfer(target, h.getAdminUser(r)).Render(r.Context(), w)
		return
	}

	if err := h.Services.Roles.TransferOwnership(r.Context(), session.UserID, targetID); err != nil {
		if errors.Is(err, services.ErrUserNotFound) {
			h.renderRolesPage(w, r, "Choose a staff member.")
			return
		}
		h.roleFailed(w, r, err, "Failed to transfer ownership")
		return
	}

	// The old owner now has only the Admin role's permissions, which may no
	// longer include the staff page.
	next := "/admin"
	if fresh, err := h.Auth.Sessions.Validate(r.Context(), session.Token); err == nil {
		next = landingPath(fresh)
		if fresh.HasPermission(auth.PermManageStaff) {
			next = "/admin/users?msg=transferred"
		}
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}
