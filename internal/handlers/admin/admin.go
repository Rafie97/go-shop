package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/models"
	"github.com/rafa/go-shop/internal/reqinfo"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/admin"
	"github.com/rafa/go-shop/templates/layouts"
)

type Handler struct {
	Services *services.Services
	Auth     *auth.Auth
	Config   *config.Config
}

func New(svc *services.Services, authHandler *auth.Auth, cfg *config.Config) *Handler {
	return &Handler{
		Services: svc,
		Auth:     authHandler,
		Config:   cfg,
	}
}

func (h *Handler) getAdminUser(r *http.Request) *layouts.AdminUser {
	session := auth.GetSession(r.Context())
	if session == nil {
		return &layouts.AdminUser{Name: "Guest", Role: "guest"}
	}
	perms := make(map[string]bool, len(session.Permissions))
	for _, p := range session.Permissions {
		perms[p] = true
	}
	return &layouts.AdminUser{
		Name:        session.Name,
		Username:    session.Username,
		Role:        session.RoleName,
		IsOwner:     session.IsOwner,
		Permissions: perms,
	}
}

// landingPath sends a signed-in user to the first page they may open.
func landingPath(s *auth.SessionData) string {
	switch {
	case s.HasPermission(auth.PermItems):
		return "/admin"
	case s.HasPermission(auth.PermOrders):
		return "/admin/orders"
	case s.HasPermission(auth.PermReviews):
		return "/admin/reviews"
	case s.HasPermission(auth.PermManageStaff):
		return "/admin/users"
	case s.HasPermission(auth.PermActivityLog):
		return "/admin/activity"
	default:
		return "/admin/password"
	}
}

// logActivity appends an activity log entry for the signed-in user. A log
// failure is written to the server log but does not undo the change.
func (h *Handler) logActivity(r *http.Request, action, target, oldValue, newValue string) {
	session := auth.GetSession(r.Context())
	if session == nil {
		return
	}
	if err := h.Services.Activity.Log(r.Context(), services.ActivityEntryInput{
		ActorID:       session.UserID,
		ActorUsername: session.Username,
		Action:        action,
		Target:        target,
		OldValue:      oldValue,
		NewValue:      newValue,
	}); err != nil {
		log.Printf("admin: logging %s: %v", action, err)
	}
}

func formatPrice(p float64) string {
	return fmt.Sprintf("$%.2f", p)
}

func (h *Handler) LoginPage(w http.ResponseWriter, r *http.Request) {
	admin.Login("").Render(r.Context(), w)
}

func (h *Handler) LoginSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		admin.Login("Invalid form data").Render(r.Context(), w)
		return
	}

	// Second step for a device without a valid staff device cookie: the
	// password was accepted and a short-lived challenge was issued.
	if challenge := r.FormValue("challenge"); challenge != "" {
		h.loginCodeSubmit(w, r, challenge)
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")

	// Reject absurd usernames before they reach the throttle maps or bcrypt.
	if utf8.RuneCountInString(username) > 100 {
		admin.Login("Invalid username or password").Render(r.Context(), w)
		return
	}

	// Attempts for one username run one at a time with a growing failure
	// delay, and simultaneous password checks are capped. There is no per-IP
	// failure lockout. A browser with a valid staff device cookie for this
	// username (set after an earlier successful login) uses its own lane, so
	// strangers guessing this account's password cannot delay or block it.
	// ErrLoginBusy means a queue is full; ErrLoginTimeout means the wait
	// would exceed the guard's budget.
	device, knownDevice := h.Auth.KnownDevice(r.Context(), r, username)
	attempt, err := h.acquireLoginAttempt(r, username, knownDevice, device)
	if err != nil {
		h.renderLoginBusy(w, r)
		return
	}
	success := false
	defer func() { attempt.Release(success) }()

	session, err := h.Auth.LoginWithDevice(r.Context(), auth.LoginInput{
		Username: username,
		Password: password,
	}, knownDevice)
	if err != nil {
		var needCode *auth.CodeRequiredError
		if errors.As(err, &needCode) {
			// The password was right; ask for the authenticator code next.
			success = true
			challenge, challengeErr := h.Auth.NewLoginChallenge(needCode.UserID, needCode.Username, needCode.DeviceEpoch)
			if challengeErr != nil {
				log.Printf("admin: creating login challenge: %v", challengeErr)
				http.Error(w, "Login failed", http.StatusInternalServerError)
				return
			}
			admin.LoginCode(challenge, "").Render(r.Context(), w)
			return
		}
		if errors.Is(err, auth.ErrInvalidCredentials) {
			admin.Login("Invalid username or password").Render(r.Context(), w)
			return
		}
		log.Printf("admin: login: %v", err)
		http.Error(w, "Login failed", http.StatusInternalServerError)
		return
	}
	success = true
	h.finishLogin(w, r, session, knownDevice, device)
}

// loginCodeSubmit completes a login from an unknown device with an
// authenticator or recovery code.
func (h *Handler) loginCodeSubmit(w http.ResponseWriter, r *http.Request, challenge string) {
	ch, err := h.Auth.VerifyLoginChallenge(challenge)
	if err != nil {
		admin.Login("Your sign-in expired. Enter your username and password again.").Render(r.Context(), w)
		return
	}
	device, knownDevice := h.Auth.KnownDevice(r.Context(), r, ch.Username)
	attempt, err := h.acquireLoginAttempt(r, ch.Username, knownDevice, device)
	if err != nil {
		h.renderLoginBusy(w, r)
		return
	}
	success := false
	defer func() { attempt.Release(success) }()

	session, err := h.Auth.CompleteLoginChallenge(r.Context(), ch, r.FormValue("code"))
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidCode):
			admin.LoginCode(challenge, "Invalid code. Try again.").Render(r.Context(), w)
		case errors.Is(err, auth.ErrCodeLocked):
			admin.LoginCode(challenge, "Too many wrong codes. Wait a few minutes, then sign in again.").Render(r.Context(), w)
		case errors.Is(err, auth.ErrChallengeInvalid):
			admin.Login("Your sign-in expired. Enter your username and password again.").Render(r.Context(), w)
		default:
			log.Printf("admin: login code: %v", err)
			http.Error(w, "Login failed", http.StatusInternalServerError)
		}
		return
	}
	success = true
	h.finishLogin(w, r, session, knownDevice, device)
}

func (h *Handler) acquireLoginAttempt(r *http.Request, username string, knownDevice bool, device auth.DeviceToken) (*auth.LoginAttempt, error) {
	if knownDevice {
		return h.Auth.LoginGuard.AcquireDevice(r.Context(), device.DeviceID, username)
	}
	ipKey := reqinfo.IPKey(reqinfo.Get(r.Context()).ClientIP)
	return h.Auth.LoginGuard.Acquire(r.Context(), username, ipKey)
}

func (h *Handler) renderLoginBusy(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusTooManyRequests)
	admin.Login("Too many login attempts right now. Wait a few seconds and try again.").Render(r.Context(), w)
}

// finishLogin sets the session and device cookies and sends the user to their
// first page. A known device keeps its device ID; a new one gets a fresh ID.
func (h *Handler) finishLogin(w http.ResponseWriter, r *http.Request, session *auth.SessionData, knownDevice bool, device auth.DeviceToken) {
	if !session.IsOwner && session.RoleName == "" {
		h.Auth.Logout(r.Context(), session.Token)
		admin.Login("Admin access required").Render(r.Context(), w)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    session.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.Config.SecureCookies(),
		MaxAge:   int(h.Config.SessionExpiry.Seconds()),
	})

	deviceID := ""
	if knownDevice {
		deviceID = device.DeviceID
	}
	if c := h.Auth.DeviceCookieFor(session.UserID, session.DeviceEpoch, deviceID); c != nil {
		http.SetCookie(w, c)
	}

	http.Redirect(w, r, landingPath(session), http.StatusSeeOther)
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("session"); err == nil {
		h.Auth.Logout(r.Context(), cookie.Value)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.Config.SecureCookies(),
		MaxAge:   -1,
	})

	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}

// Home answers /admin. It shows the dashboard to staff who may see it and
// sends everyone else to the first page they may open.
func (h *Handler) Home(w http.ResponseWriter, r *http.Request) {
	if path := landingPath(auth.GetSession(r.Context())); path != "/admin" {
		http.Redirect(w, r, path, http.StatusSeeOther)
		return
	}
	h.Dashboard(w, r)
}

func (h *Handler) Dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	totalItems, _ := h.Services.Items.Count(ctx)
	promoItems, _ := h.Services.Items.CountPromos(ctx)
	lowStock, _ := h.Services.Items.CountLowStock(ctx)
	totalUsers, _ := h.Services.Users.Count(ctx)

	stats := &models.DashboardStats{
		TotalItems:    totalItems,
		PromoItems:    promoItems,
		LowStockItems: lowStock,
		TotalUsers:    totalUsers,
	}

	user := h.getAdminUser(r)
	if r.Header.Get("HX-Request") == "true" {
		admin.DashboardContent(stats, user).Render(ctx, w)
		return
	}
	admin.Dashboard(stats, user).Render(ctx, w)
}

func (h *Handler) Inventory(w http.ResponseWriter, r *http.Request) {
	items, err := h.Services.Items.GetAll(r.Context())
	if err != nil {
		http.Error(w, "Failed to load inventory", http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		admin.InventoryContent(items).Render(r.Context(), w)
		return
	}
	admin.Inventory(items, h.getAdminUser(r)).Render(r.Context(), w)
}

func (h *Handler) InventorySearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("search")
	items, err := h.Services.Items.Search(r.Context(), query)
	if err != nil {
		http.Error(w, "Search failed", http.StatusInternalServerError)
		return
	}

	for _, item := range items {
		admin.InventoryRow(item).Render(r.Context(), w)
	}
}

func (h *Handler) InventoryNewForm(w http.ResponseWriter, r *http.Request) {
	admin.InventoryEditForm(nil).Render(r.Context(), w)
}

func (h *Handler) InventoryEditForm(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	item, err := h.Services.Items.GetByID(r.Context(), id)
	if err != nil {
		http.Error(w, "Item not found", http.StatusNotFound)
		return
	}

	admin.InventoryEditForm(item).Render(r.Context(), w)
}

// toastNoSwap answers an HTMX request with an error toast and no swap, so the
// form keeps what staff typed (the generic htmx error handler would hide the
// real reason).
func toastNoSwap(w http.ResponseWriter, message string) {
	w.Header().Set("HX-Reswap", "none")
	showToastHeader(w, message, "error")
	w.WriteHeader(http.StatusOK) // last: later headers never reach the browser
}

// showToastHeader asks the browser to show a toast through the HX-Trigger
// showToast payload. Call it before writing the status or the body.
func showToastHeader(w http.ResponseWriter, message, toastType string) {
	payload, err := json.Marshal(map[string]any{
		"showToast": map[string]string{"message": message, "type": toastType},
	})
	if err == nil {
		w.Header().Set("HX-Trigger", string(payload))
	}
}

// userErrorMessage turns service errors into messages staff can act on. It
// returns "" for unexpected errors.
func userErrorMessage(err error) string {
	switch {
	case errors.Is(err, services.ErrOwnerProtected):
		return "The owner cannot be disabled, demoted or removed."
	case errors.Is(err, services.ErrNotAllowed):
		return "You can only manage staff with fewer permissions than you, using roles below yours."
	case errors.Is(err, services.ErrForbidden):
		return "You do not have permission to do that."
	case errors.Is(err, services.ErrOwnerOnly):
		return "Only the owner can do that."
	case errors.Is(err, services.ErrTransferTargetNeedsAuthenticator):
		return "The new owner must link an authenticator app first."
	case errors.Is(err, services.ErrRoleNotFound):
		return "That role no longer exists."
	case errors.Is(err, services.ErrRoleInUse):
		return "That role is still held by a staff account."
	case errors.Is(err, services.ErrRoleNameTaken):
		return "A role with that name already exists."
	case errors.Is(err, services.ErrRoleNameEmpty):
		return "Enter a role name."
	case errors.Is(err, services.ErrRoleNameLong):
		return "The role name can be at most 255 characters."
	}
	return ""
}

// itemFormError validates the fields shared by create and update. Only
// fields present in the form are checked.
func itemFormError(form map[string][]string) string {
	if v, ok := form["name"]; ok {
		name := strings.TrimSpace(firstValue(v))
		if name == "" {
			return "Enter a name for the item."
		}
		if utf8.RuneCountInString(name) > 255 {
			return "The name can be at most 255 characters."
		}
	}
	for _, field := range []string{"barcode", "category"} {
		if v, ok := form[field]; ok && utf8.RuneCountInString(strings.TrimSpace(firstValue(v))) > 255 {
			return "The " + field + " can be at most 255 characters."
		}
	}
	if v, ok := form["price"]; ok {
		// !(p >= 0 && p <= 1e6) also rejects NaN and Inf.
		if p, err := strconv.ParseFloat(strings.TrimSpace(firstValue(v)), 64); err != nil || !(p >= 0 && p <= 1e6) {
			return "Enter a price of 0 or more."
		}
	}
	if v, ok := form["stock"]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(firstValue(v))); err != nil || n < 0 || n > 1e6 {
			return "Enter a stock count of 0 or more."
		}
	}
	return ""
}

func firstValue(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

// optionalString returns a pointer to the trimmed form value, or nil when the
// field was not sent at all (meaning "leave unchanged").
func optionalString(form map[string][]string, field string) *string {
	v, ok := form[field]
	if !ok {
		return nil
	}
	s := strings.TrimSpace(firstValue(v))
	return &s
}

func (h *Handler) itemWriteFailed(w http.ResponseWriter, err error, action string) {
	if errors.Is(err, services.ErrDuplicateBarcode) {
		toastNoSwap(w, "Another item already uses this barcode.")
		return
	}
	log.Printf("admin: %s item: %v", action, err)
	http.Error(w, "Failed to "+action+" item", http.StatusInternalServerError)
}

func (h *Handler) InventoryCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	if _, ok := r.PostForm["name"]; !ok {
		toastNoSwap(w, "Enter a name for the item.")
		return
	}
	if msg := itemFormError(r.PostForm); msg != "" {
		toastNoSwap(w, msg)
		return
	}

	price, _ := strconv.ParseFloat(strings.TrimSpace(r.PostFormValue("price")), 64)
	stock, _ := strconv.Atoi(strings.TrimSpace(r.PostFormValue("stock")))

	item, err := h.Services.Items.Create(r.Context(), services.CreateItemInput{
		Name:      r.PostFormValue("name"),
		Barcode:   r.PostFormValue("barcode"),
		Category:  r.PostFormValue("category"),
		ImageLink: r.PostFormValue("image_link"),
		Price:     price,
		Stock:     stock,
		Promo:     r.PostFormValue("promo") == "on",
	})
	if err != nil {
		h.itemWriteFailed(w, err, "create")
		return
	}
	h.logActivity(r, services.ActivityItemCreate, item.Name, "", formatPrice(item.Price))

	// Return updated table rows
	items, _ := h.Services.Items.GetAll(r.Context())
	for _, item := range items {
		admin.InventoryRow(item).Render(r.Context(), w)
	}
}

// InventoryUpdate changes the fields the form sends. A text field that is
// sent empty is cleared (barcode, category and image link become NULL); a
// field that is not sent at all is left unchanged. The promo checkbox only
// counts when the form also sends promo_present (an unticked box sends
// nothing).
func (h *Handler) InventoryUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	if msg := itemFormError(r.PostForm); msg != "" {
		toastNoSwap(w, msg)
		return
	}

	oldItem, err := h.Services.Items.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Item not found", http.StatusNotFound)
			return
		}
		http.Error(w, "Failed to load item", http.StatusInternalServerError)
		return
	}

	barcode := optionalString(r.PostForm, "barcode")
	// The edit form sends the stored barcode back on every save. Keep a
	// preserved padded barcode only when the raw submitted value is exactly
	// the stored one; anything else is an explicit change and is validated.
	if barcode != nil && oldItem.Barcode.Valid && firstValue(r.PostForm["barcode"]) == oldItem.Barcode.String {
		barcode = nil
	}
	input := services.UpdateItemInput{
		Name:      optionalString(r.PostForm, "name"),
		Barcode:   barcode,
		Category:  optionalString(r.PostForm, "category"),
		ImageLink: optionalString(r.PostForm, "image_link"),
	}
	if v := optionalString(r.PostForm, "price"); v != nil {
		price, _ := strconv.ParseFloat(*v, 64)
		input.Price = &price
	}
	if v := optionalString(r.PostForm, "stock"); v != nil {
		stock, _ := strconv.Atoi(*v)
		input.Stock = &stock
	}
	// An unticked checkbox sends nothing, so the edit form marks that it
	// carries the promo field with promo_present.
	if _, ok := r.PostForm["promo_present"]; ok {
		promo := r.PostFormValue("promo") == "on"
		input.Promo = &promo
	}

	updated, err := h.Services.Items.Update(r.Context(), id, input)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Item not found", http.StatusNotFound)
			return
		}
		h.itemWriteFailed(w, err, "update")
		return
	}
	if updated.Price != oldItem.Price {
		h.logActivity(r, services.ActivityItemPrice, updated.Name, formatPrice(oldItem.Price), formatPrice(updated.Price))
	}

	items, _ := h.Services.Items.GetAll(r.Context())
	for _, item := range items {
		admin.InventoryRow(item).Render(r.Context(), w)
	}
}

func (h *Handler) InventoryDelete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	if err := h.Services.Items.Delete(r.Context(), id); err != nil {
		http.Error(w, "Failed to delete item", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *Handler) Promos(w http.ResponseWriter, r *http.Request) {
	filter := r.URL.Query().Get("filter")

	var items []models.Item
	var err error

	switch filter {
	case "on_sale":
		items, err = h.Services.Items.GetPromos(r.Context())
	case "regular":
		allItems, e := h.Services.Items.GetAll(r.Context())
		err = e
		for _, item := range allItems {
			if !item.Promo {
				items = append(items, item)
			}
		}
	default:
		items, err = h.Services.Items.GetAll(r.Context())
	}

	if err != nil {
		http.Error(w, "Failed to load items", http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		admin.PromosContent(items, filter).Render(r.Context(), w)
		return
	}
	admin.Promos(items, filter, h.getAdminUser(r)).Render(r.Context(), w)
}

func (h *Handler) PromoToggle(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	item, err := h.Services.Items.GetByID(r.Context(), id)
	if err != nil {
		http.Error(w, "Item not found", http.StatusNotFound)
		return
	}

	updatedItem, err := h.Services.Items.SetPromo(r.Context(), id, !item.Promo)
	if err != nil {
		http.Error(w, "Failed to update promo", http.StatusInternalServerError)
		return
	}

	admin.PromoToggleCard(*updatedItem).Render(r.Context(), w)
}

func (h *Handler) MapEditor(w http.ResponseWriter, r *http.Request) {
	mapData, err := h.Services.StoreMap.GetMap(r.Context(), "main")
	if err != nil {
		http.Error(w, "Failed to load map", http.StatusInternalServerError)
		return
	}

	items, err := h.Services.Items.GetAll(r.Context())
	if err != nil {
		http.Error(w, "Failed to load items", http.StatusInternalServerError)
		return
	}

	aisleItems := map[string][]uuid.UUID{}
	if mapData.StoreMap != nil && mapData.StoreMap.ID != uuid.Nil {
		aisleItems, err = h.Services.StoreMap.AisleItems(r.Context(), mapData.StoreMap.ID)
		if err != nil {
			http.Error(w, "Failed to load aisle items", http.StatusInternalServerError)
			return
		}
	}

	if r.Header.Get("HX-Request") == "true" {
		admin.MapEditorContent(mapData, items, aisleItems).Render(r.Context(), w)
		return
	}
	admin.MapEditor(mapData, items, aisleItems, h.getAdminUser(r)).Render(r.Context(), w)
}

func (h *Handler) MapSave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	input, err := parseMapSave(r.FormValue("map_data"))
	if err != nil {
		if errors.Is(err, errInvalidMapDimensions) {
			http.Error(w, "Invalid map dimensions", http.StatusBadRequest)
			return
		}
		http.Error(w, "Invalid map data", http.StatusBadRequest)
		return
	}

	if err := h.Services.StoreMap.SaveMap(r.Context(), input); err != nil {
		http.Error(w, "Failed to save map", http.StatusInternalServerError)
		return
	}

	w.Write([]byte("Map saved successfully"))
}

var errInvalidMapDimensions = errors.New("invalid map dimensions")

type mapSaveRequest struct {
	Width  int `json:"width"`
	Height int `json:"height"`
	Aisles []struct {
		X       int      `json:"x"`
		Y       int      `json:"y"`
		ItemIDs []string `json:"item_ids"`
	} `json:"aisles"`
	Walls []services.Coordinate `json:"walls"`
}

// parseMapSave reads the editor's JSON payload. The bounds match the editor's
// Resize validation: without them a payload with missing dimensions (0x0)
// would pass every aisle through the bounds filter and wipe the whole map.
func parseMapSave(raw string) (services.SaveMapInput, error) {
	var req mapSaveRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		return services.SaveMapInput{}, err
	}
	if req.Width < 5 || req.Width > 50 || req.Height < 5 || req.Height > 50 {
		return services.SaveMapInput{}, errInvalidMapDimensions
	}

	input := services.SaveMapInput{
		StoreID: "main",
		Width:   req.Width,
		Height:  req.Height,
		Walls:   req.Walls,
	}
	for _, aisle := range req.Aisles {
		itemIDs := make([]uuid.UUID, 0, len(aisle.ItemIDs))
		for _, rawID := range aisle.ItemIDs {
			if id, err := uuid.Parse(rawID); err == nil {
				itemIDs = append(itemIDs, id)
			}
		}
		input.Aisles = append(input.Aisles, services.AisleInput{
			X:       aisle.X,
			Y:       aisle.Y,
			ItemIDs: itemIDs,
		})
	}
	return input, nil
}

func (h *Handler) Users(w http.ResponseWriter, r *http.Request) {
	message := ""
	switch r.URL.Query().Get("msg") {
	case "created":
		message = "Staff account created."
	case "password":
		message = "Password reset. That user's sessions were ended."
	case "disabled":
		message = "Account disabled. That user's sessions were ended."
	case "enabled":
		message = "Account enabled."
	case "transferred":
		message = "Ownership transferred. You are now an admin."
	}
	h.renderUsersPage(w, r, message)
}

// usersPageData builds the Users page view model. Buttons for actions the
// signed-in user cannot perform are hidden here as well as refused by the
// service.
func (h *Handler) usersPageData(r *http.Request, message string) (admin.UsersPageData, error) {
	ctx := r.Context()
	users, err := h.Services.Users.GetAll(ctx)
	if err != nil {
		return admin.UsersPageData{}, err
	}
	roles, err := h.Services.Roles.List(ctx)
	if err != nil {
		return admin.UsersPageData{}, err
	}

	rolePerms := make(map[uuid.UUID][]string, len(roles))
	for _, role := range roles {
		rolePerms[role.ID] = role.Permissions
	}

	session := auth.GetSession(ctx)
	var actorID uuid.UUID
	var actorIsOwner bool
	var actorPerms []string
	if session != nil {
		actorID = session.UserID
		actorIsOwner = session.IsOwner
		actorPerms = session.Permissions
	}

	assignable := services.AssignableRoles(actorIsOwner, actorPerms, roles)
	rows := make([]admin.UserRowData, 0, len(users))
	for _, user := range users {
		rows = append(rows, admin.UserRowData{
			User:            user,
			CanManage:       services.CanManage(actorIsOwner, actorPerms, user.IsOwner, rolePerms[user.RoleID]),
			AssignableRoles: assignable,
			IsCurrent:       user.ID == actorID,
		})
	}
	return admin.UsersPageData{
		Rows:            rows,
		Message:         message,
		AssignableRoles: assignable,
		CurrentUserID:   actorID,
	}, nil
}

func (h *Handler) renderUsersPage(w http.ResponseWriter, r *http.Request, message string) {
	data, err := h.usersPageData(r, message)
	if err != nil {
		log.Printf("admin: loading users page: %v", err)
		http.Error(w, "Failed to load users", http.StatusInternalServerError)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		admin.UsersContent(data).Render(r.Context(), w)
		return
	}
	admin.Users(data, h.getAdminUser(r)).Render(r.Context(), w)
}

// findUserRow returns one row's view model, for re-rendering a row after an
// action.
func (h *Handler) findUserRow(r *http.Request, id uuid.UUID) (admin.UserRowData, error) {
	data, err := h.usersPageData(r, "")
	if err != nil {
		return admin.UserRowData{}, err
	}
	for _, row := range data.Rows {
		if row.User.ID == id {
			return row, nil
		}
	}
	return admin.UserRowData{}, services.ErrUserNotFound
}

func (h *Handler) UserRole(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	roleID, err := uuid.Parse(r.URL.Query().Get("role_id"))
	if err != nil {
		http.Error(w, "Invalid role", http.StatusBadRequest)
		return
	}

	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}

	if _, err := h.Services.Users.UpdateRole(r.Context(), session.UserID, id, roleID); err != nil {
		if errors.Is(err, services.ErrUserNotFound) {
			http.Error(w, "User not found", http.StatusNotFound)
			return
		}
		if msg := userErrorMessage(err); msg != "" {
			// Re-render the unchanged row and show the real reason as a toast
			// (the generic htmx error handler would hide it).
			row, getErr := h.findUserRow(r, id)
			if getErr != nil {
				http.Error(w, "Failed to update role", http.StatusInternalServerError)
				return
			}
			showToastHeader(w, msg, "error")
			admin.UserRow(row).Render(r.Context(), w)
			return
		}
		log.Printf("admin: updating role: %v", err)
		http.Error(w, "Failed to update role", http.StatusInternalServerError)
		return
	}

	row, err := h.findUserRow(r, id)
	if err != nil {
		http.Error(w, "Failed to load user", http.StatusInternalServerError)
		return
	}
	admin.UserRow(row).Render(r.Context(), w)
}

// UserCreate adds a staff account without signing it in.
func (h *Handler) UserCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	username := strings.TrimSpace(r.FormValue("username"))
	name := strings.TrimSpace(r.FormValue("name"))
	email := strings.TrimSpace(r.FormValue("email"))
	password := r.FormValue("password")
	roleID, _ := uuid.Parse(r.FormValue("role_id"))

	if username == "" || len(username) > 100 {
		h.renderUsersPage(w, r, "Enter a username (up to 100 characters).")
		return
	}
	if len(password) < 8 {
		h.renderUsersPage(w, r, "Password must be at least 8 characters.")
		return
	}
	if len([]byte(password)) > auth.MaxPasswordBytes {
		h.renderUsersPage(w, r, "Password must be at most 72 bytes.")
		return
	}
	if roleID == uuid.Nil {
		h.renderUsersPage(w, r, "Choose a role for the new staff account.")
		return
	}
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}

	if _, err := h.Services.Users.CreateStaff(r.Context(), session.UserID, services.CreateStaffInput{
		Username: username,
		Email:    email,
		Name:     name,
		Password: password,
		RoleID:   roleID,
	}); err != nil {
		if errors.Is(err, auth.ErrPasswordTooLong) {
			h.renderUsersPage(w, r, "Password must be at most 72 bytes.")
			return
		}
		if errors.Is(err, services.ErrUserExists) {
			h.renderUsersPage(w, r, "That username or email is already in use.")
			return
		}
		if msg := userErrorMessage(err); msg != "" {
			h.renderUsersPage(w, r, msg)
			return
		}
		log.Printf("admin: creating staff account: %v", err)
		http.Error(w, "Failed to create staff account", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/admin/users?msg=created", http.StatusSeeOther)
}

// UserResetPassword sets a new password for another account and ends its
// sessions.
func (h *Handler) UserResetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	password := r.FormValue("password")
	if len(password) < 8 {
		h.renderUsersPage(w, r, "Password must be at least 8 characters.")
		return
	}
	if len([]byte(password)) > auth.MaxPasswordBytes {
		h.renderUsersPage(w, r, "Password must be at most 72 bytes.")
		return
	}

	if session := auth.GetSession(r.Context()); session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	} else if err := h.Services.Users.ResetPassword(r.Context(), session.UserID, id, password); err != nil {
		if errors.Is(err, auth.ErrPasswordTooLong) {
			h.renderUsersPage(w, r, "Password must be at most 72 bytes.")
			return
		}
		if errors.Is(err, services.ErrUserNotFound) {
			http.Error(w, "User not found", http.StatusNotFound)
			return
		}
		if msg := userErrorMessage(err); msg != "" {
			h.renderUsersPage(w, r, msg)
			return
		}
		log.Printf("admin: resetting password: %v", err)
		http.Error(w, "Failed to reset password", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/admin/users?msg=password", http.StatusSeeOther)
}

func (h *Handler) setUserDisabled(w http.ResponseWriter, r *http.Request, disabled bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	if err := h.Services.Users.SetDisabled(r.Context(), session.UserID, id, disabled); err != nil {
		if errors.Is(err, services.ErrUserNotFound) {
			http.Error(w, "User not found", http.StatusNotFound)
			return
		}
		if msg := userErrorMessage(err); msg != "" {
			h.renderUsersPage(w, r, msg)
			return
		}
		log.Printf("admin: changing account status: %v", err)
		http.Error(w, "Failed to update account", http.StatusInternalServerError)
		return
	}

	if disabled {
		http.Redirect(w, r, "/admin/users?msg=disabled", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/admin/users?msg=enabled", http.StatusSeeOther)
}

func (h *Handler) UserDisable(w http.ResponseWriter, r *http.Request) {
	h.setUserDisabled(w, r, true)
}

func (h *Handler) UserEnable(w http.ResponseWriter, r *http.Request) {
	h.setUserDisabled(w, r, false)
}

// PasswordPage renders the self-service password form for logged-in staff.
func (h *Handler) PasswordPage(w http.ResponseWriter, r *http.Request) {
	admin.PasswordPage("", h.getAdminUser(r)).Render(r.Context(), w)
}

// PasswordChange changes the logged-in staff member's password and signs out
// every session of that account.
func (h *Handler) PasswordChange(w http.ResponseWriter, r *http.Request) {
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}

	if err := r.ParseForm(); err != nil {
		admin.PasswordPage("Invalid form data", h.getAdminUser(r)).Render(r.Context(), w)
		return
	}

	current := r.FormValue("current_password")
	newPassword := r.FormValue("new_password")
	confirm := r.FormValue("confirm_password")

	if newPassword != confirm {
		admin.PasswordPage("New passwords do not match", h.getAdminUser(r)).Render(r.Context(), w)
		return
	}
	if len(newPassword) < 8 {
		admin.PasswordPage("Password must be at least 8 characters", h.getAdminUser(r)).Render(r.Context(), w)
		return
	}
	if len([]byte(newPassword)) > auth.MaxPasswordBytes {
		admin.PasswordPage("Password must be at most 72 bytes", h.getAdminUser(r)).Render(r.Context(), w)
		return
	}

	if err := h.Services.Users.ChangeOwnPassword(r.Context(), session.UserID, current, newPassword); err != nil {
		if errors.Is(err, auth.ErrPasswordTooLong) {
			admin.PasswordPage("Password must be at most 72 bytes", h.getAdminUser(r)).Render(r.Context(), w)
			return
		}
		if errors.Is(err, services.ErrInvalidPassword) {
			admin.PasswordPage("Could not change your password. Check your current password or sign in again.", h.getAdminUser(r)).Render(r.Context(), w)
			return
		}
		log.Printf("admin: changing own password: %v", err)
		admin.PasswordPage("Failed to change password", h.getAdminUser(r)).Render(r.Context(), w)
		return
	}

	// ChangeOwnPassword already deleted this user's sessions; clear the cookie.
	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.Config.SecureCookies(),
		MaxAge:   -1,
	})
	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}

func (h *Handler) Reviews(w http.ResponseWriter, r *http.Request) {
	message := ""
	switch r.URL.Query().Get("msg") {
	case "approved":
		message = "Review approved."
	case "deleted":
		message = "Review deleted."
	case "bulk":
		deleted, _ := strconv.Atoi(r.URL.Query().Get("deleted"))
		kept, _ := strconv.Atoi(r.URL.Query().Get("kept"))
		message = bulkDeleteMessage(deleted, kept)
	}
	h.renderReviewsPage(w, r, message)
}

func (h *Handler) renderReviewsPage(w http.ResponseWriter, r *http.Request, message string) {
	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			page = parsed
		}
	}

	pageSize := services.ModerationPageSize
	offset := (page - 1) * pageSize

	moderation, total, err := h.Services.Reviews.ListPage(r.Context(), pageSize, offset)
	if err != nil {
		http.Error(w, "Failed to load reviews", http.StatusInternalServerError)
		return
	}

	totalPages := (total + pageSize - 1) / pageSize
	if totalPages < 1 {
		totalPages = 1
	}
	if page > totalPages {
		page = totalPages
		offset = (page - 1) * pageSize
		moderation, total, err = h.Services.Reviews.ListPage(r.Context(), pageSize, offset)
		if err != nil {
			http.Error(w, "Failed to load reviews", http.StatusInternalServerError)
			return
		}
	}

	rows := make([]admin.ReviewRow, 0, len(moderation))
	for _, m := range moderation {
		rows = append(rows, admin.ReviewRow{
			ID:           m.Review.ID,
			ItemID:       m.Review.ItemID,
			ItemName:     m.ItemName,
			ReviewerName: m.Review.ReviewerName,
			Rating:       m.Review.Rating,
			Text:         m.Review.ReviewText,
			Approved:     m.Review.Approved,
			CreatedAt:    m.Review.CreatedAt,
			UpdatedAt:    m.Review.UpdatedAt,
		})
	}

	pending, err := h.Services.Reviews.PendingVersions(r.Context())
	if err != nil {
		http.Error(w, "Failed to load reviews", http.StatusInternalServerError)
		return
	}
	tokens := make([]string, 0, len(pending))
	for _, v := range pending {
		tokens = append(tokens, admin.ReviewToken(v.ID, v.UpdatedAt))
	}

	data := admin.ReviewsPage{
		Rows:          rows,
		Message:       message,
		Page:          page,
		TotalPages:    totalPages,
		Total:         total,
		PendingTokens: tokens,
	}
	if r.Header.Get("HX-Request") == "true" {
		admin.ReviewsContent(data).Render(r.Context(), w)
		return
	}
	admin.Reviews(data, h.getAdminUser(r)).Render(r.Context(), w)
}

// parseReviewTokens reads the "<id>|<updated_at>" values bulk forms post.
// Malformed values are skipped; at most MaxBulkReviewVersions are kept.
func parseReviewTokens(values []string) []services.ReviewVersion {
	out := make([]services.ReviewVersion, 0, len(values))
	seen := make(map[uuid.UUID]bool, len(values))
	for _, raw := range values {
		if len(out) >= services.MaxBulkReviewVersions {
			break
		}
		idPart, stampPart, ok := strings.Cut(raw, "|")
		if !ok {
			continue
		}
		id, err := uuid.Parse(idPart)
		if err != nil || seen[id] {
			continue
		}
		stamp, err := time.Parse(time.RFC3339Nano, stampPart)
		if err != nil {
			continue
		}
		seen[id] = true
		out = append(out, services.ReviewVersion{ID: id, UpdatedAt: stamp})
	}
	return out
}

func bulkDeleteMessage(deleted, kept int) string {
	msg := fmt.Sprintf("Deleted %d pending review(s).", deleted)
	if kept > 0 {
		msg += fmt.Sprintf(" Kept %d that were approved, edited or already removed since the page loaded.", kept)
	}
	return msg
}

func (h *Handler) bulkDelete(w http.ResponseWriter, r *http.Request, versions []services.ReviewVersion) {
	deleted, err := h.Services.Reviews.DeletePendingVersions(r.Context(), versions)
	if err != nil {
		log.Printf("admin: bulk deleting reviews: %v", err)
		http.Error(w, "Failed to delete reviews", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/admin/reviews?msg=bulk&deleted=%d&kept=%d", deleted, len(versions)-deleted), http.StatusSeeOther)
}

// ReviewDeleteSelected deletes the ticked reviews that are still pending and
// unchanged since the page was loaded.
func (h *Handler) ReviewDeleteSelected(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	versions := parseReviewTokens(r.PostForm["review"])
	if len(versions) == 0 {
		h.renderReviewsPage(w, r, "Select at least one pending review to delete.")
		return
	}
	h.bulkDelete(w, r, versions)
}

// ReviewDeletePending deletes every pending review the page listed, after a
// confirmation step. Reviews approved or edited since then are kept.
func (h *Handler) ReviewDeletePending(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	versions := parseReviewTokens(r.PostForm["review"])
	if len(versions) == 0 {
		h.renderReviewsPage(w, r, "There are no pending reviews to delete.")
		return
	}
	if r.PostFormValue("confirm") != "yes" {
		tokens := make([]string, 0, len(versions))
		for _, v := range versions {
			tokens = append(tokens, admin.ReviewToken(v.ID, v.UpdatedAt))
		}
		admin.ConfirmDeletePending(tokens, h.getAdminUser(r)).Render(r.Context(), w)
		return
	}
	h.bulkDelete(w, r, versions)
}

func (h *Handler) ReviewApprove(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, r.FormValue("updated_at"))
	if err != nil {
		http.Error(w, "Invalid review version", http.StatusBadRequest)
		return
	}

	if err := h.Services.Reviews.Approve(r.Context(), id, updatedAt); err != nil {
		switch {
		case errors.Is(err, services.ErrReviewChanged):
			h.renderReviewsPage(w, r, "This review changed, please check it again.")
		case errors.Is(err, services.ErrReviewNotFound):
			http.Error(w, "Review not found", http.StatusNotFound)
		default:
			log.Printf("admin: approving review: %v", err)
			http.Error(w, "Failed to update review", http.StatusInternalServerError)
		}
		return
	}

	http.Redirect(w, r, "/admin/reviews?msg=approved", http.StatusSeeOther)
}

func (h *Handler) ReviewDelete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	if err := h.Services.Reviews.Delete(r.Context(), id); err != nil {
		if errors.Is(err, services.ErrReviewNotFound) {
			http.Error(w, "Review not found", http.StatusNotFound)
			return
		}
		log.Printf("admin: deleting review: %v", err)
		http.Error(w, "Failed to update review", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/admin/reviews?msg=deleted", http.StatusSeeOther)
}

func (h *Handler) Preview(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		admin.PreviewContent(models.PreviewDevices).Render(r.Context(), w)
		return
	}
	admin.Preview(models.PreviewDevices, h.getAdminUser(r)).Render(r.Context(), w)
}

// Recipe form limits.
const (
	maxRecipeIngredients = 50
	maxRecipeFeeds       = 100
	maxRecipeSearch      = 20
)

func toTemplateRecipe(r services.RecipeWithDetails) admin.RecipeWithIngredients {
	return admin.RecipeWithIngredients{Recipe: r.Recipe, Ingredients: r.Ingredients, TotalCost: r.TotalCost}
}

// RecipeNewForm renders an empty recipe editor.
func (h *Handler) RecipeNewForm(w http.ResponseWriter, r *http.Request) {
	admin.RecipeForm(nil, nil).Render(r.Context(), w)
}

// RecipeEditForm renders the editor for one recipe.
func (h *Handler) RecipeEditForm(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	recipe, err := h.Services.Recipes.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Recipe not found", http.StatusNotFound)
			return
		}
		http.Error(w, "Failed to load recipe", http.StatusInternalServerError)
		return
	}
	tr := toTemplateRecipe(*recipe)
	admin.RecipeForm(&tr, nil).Render(r.Context(), w)
}

// RecipeSearchItems lists items (not recipes) matching q, marking the ones
// already in the form's ingredients[].
func (h *Handler) RecipeSearchItems(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" || utf8.RuneCountInString(q) > 100 {
		return
	}
	items, err := h.Services.Items.Search(r.Context(), q)
	if err != nil {
		http.Error(w, "Search failed", http.StatusInternalServerError)
		return
	}
	added := make(map[string]bool)
	for _, id := range r.URL.Query()["ingredients[]"] {
		added[id] = true
	}
	shown := 0
	for _, item := range items {
		if item.IsRecipe {
			continue
		}
		if shown >= maxRecipeSearch {
			break
		}
		admin.ItemSearchResult(item, added[item.ID.String()]).Render(r.Context(), w)
		shown++
	}
	if shown == 0 {
		admin.ItemSearchEmpty().Render(r.Context(), w)
	}
}

// parseRecipeForm validates the editor form. It returns a message for staff
// when the form is invalid.
func parseRecipeForm(r *http.Request) (services.CreateRecipeInput, string) {
	var in services.CreateRecipeInput
	in.Name = strings.TrimSpace(r.PostFormValue("name"))
	if in.Name == "" {
		return in, "Enter a name for the recipe."
	}
	if utf8.RuneCountInString(in.Name) > 255 {
		return in, "The recipe name can be at most 255 characters."
	}
	feeds, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("feeds")))
	if err != nil || feeds < 1 || feeds > maxRecipeFeeds {
		return in, fmt.Sprintf("Serves must be a number from 1 to %d.", maxRecipeFeeds)
	}
	in.Feeds = feeds
	in.ImageLink = strings.TrimSpace(r.PostFormValue("image_link"))
	if in.ImageLink != "" {
		u, err := url.Parse(in.ImageLink)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(in.ImageLink) > 2048 {
			return in, "The image URL must start with http:// or https://."
		}
	}
	seen := make(map[uuid.UUID]bool)
	for _, raw := range r.PostForm["ingredients[]"] {
		id, err := uuid.Parse(strings.TrimSpace(raw))
		if err != nil {
			return in, "One of the ingredients is not valid. Reload the page and try again."
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		in.Ingredients = append(in.Ingredients, id)
	}
	if len(in.Ingredients) > maxRecipeIngredients {
		return in, fmt.Sprintf("A recipe can have at most %d ingredients.", maxRecipeIngredients)
	}
	return in, ""
}

// renderRecipeSaved answers a successful create/update: the refreshed grid
// (the form's target), an out-of-band reset of the editor panel and a toast.
func (h *Handler) renderRecipeSaved(w http.ResponseWriter, r *http.Request) {
	recipes, err := h.Services.Recipes.GetAll(r.Context())
	if err != nil {
		http.Error(w, "Failed to load recipes", http.StatusInternalServerError)
		return
	}
	list := make([]admin.RecipeWithIngredients, 0, len(recipes))
	for _, rec := range recipes {
		list = append(list, toTemplateRecipe(rec))
	}
	if payload, err := json.Marshal(map[string]any{
		"showToast": map[string]string{"message": "Recipe saved.", "type": "success"},
	}); err == nil {
		w.Header().Set("HX-Trigger", string(payload))
	}
	admin.RecipeGrid(list).Render(r.Context(), w)
	admin.RecipePanel(true).Render(r.Context(), w)
}

func (h *Handler) recipeWriteFailed(w http.ResponseWriter, err error, action string) {
	switch {
	case errors.Is(err, services.ErrInvalidIngredients):
		toastNoSwap(w, "One of the ingredients no longer exists. Remove it and save again.")
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "Recipe not found", http.StatusNotFound)
	default:
		log.Printf("admin: %s recipe: %v", action, err)
		http.Error(w, "Failed to "+action+" recipe", http.StatusInternalServerError)
	}
}

// RecipeCreate saves a new recipe (an is_recipe item plus its ingredients).
func (h *Handler) RecipeCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	in, msg := parseRecipeForm(r)
	if msg != "" {
		toastNoSwap(w, msg)
		return
	}
	if _, err := h.Services.Recipes.Create(r.Context(), in); err != nil {
		h.recipeWriteFailed(w, err, "create")
		return
	}
	h.renderRecipeSaved(w, r)
}

// RecipeUpdate replaces a recipe's name, image, servings and ingredients.
func (h *Handler) RecipeUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	in, msg := parseRecipeForm(r)
	if msg != "" {
		toastNoSwap(w, msg)
		return
	}
	if _, err := h.Services.Recipes.Update(r.Context(), id, in); err != nil {
		h.recipeWriteFailed(w, err, "update")
		return
	}
	h.renderRecipeSaved(w, r)
}

func (h *Handler) Recipes(w http.ResponseWriter, r *http.Request) {
	recipes, err := h.Services.Recipes.GetAll(r.Context())
	if err != nil {
		http.Error(w, "Failed to load recipes", http.StatusInternalServerError)
		return
	}

	items, _ := h.Services.Items.GetAll(r.Context())

	// Convert to template type
	var templateRecipes []admin.RecipeWithIngredients
	for _, r := range recipes {
		templateRecipes = append(templateRecipes, admin.RecipeWithIngredients{
			Recipe:      r.Recipe,
			Ingredients: r.Ingredients,
			TotalCost:   r.TotalCost,
		})
	}

	if r.Header.Get("HX-Request") == "true" {
		admin.RecipesContent(templateRecipes, items).Render(r.Context(), w)
		return
	}
	admin.Recipes(templateRecipes, items, h.getAdminUser(r)).Render(r.Context(), w)
}
