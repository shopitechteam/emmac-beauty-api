package auth

import (
	"net/http"
	"strings"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/domain"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type profileInput struct {
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Phone     string `json:"phone"`
}

type passwordInput struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

type closeInput struct {
	Password string `json:"password"`
}

type addressInput struct {
	Label       string `json:"label"`
	FirstName   string `json:"firstName"`
	LastName    string `json:"lastName"`
	Phone       string `json:"phone"`
	AddressLine string `json:"addressLine"`
	Town        string `json:"town"`
	County      string `json:"county"`
	IsDefault   bool   `json:"isDefault"`
}

func limited(value string, max int) string {
	value = strings.TrimSpace(value)
	if len([]rune(value)) > max {
		return ""
	}
	return value
}

func (a *Handler) updateProfile(c *gin.Context) {
	var in profileInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Bad(c, "Invalid profile details")
		return
	}
	firstName, lastName := limited(in.FirstName, 80), limited(in.LastName, 80)
	if firstName == "" || lastName == "" {
		httpx.Bad(c, "First and last name are required (up to 80 characters each)")
		return
	}
	phone := strings.TrimSpace(in.Phone)
	if phone != "" {
		var valid bool
		phone, valid = service.NormalizeKenyanPhone(phone)
		if !valid {
			httpx.Bad(c, "Enter a valid Kenyan mobile number")
			return
		}
	}
	u := CurrentUser(c)
	if err := a.store.Users().UpdateProfile(c.Request.Context(), u.ID, firstName, lastName, phone); err != nil {
		httpx.Internal(c, err)
		return
	}
	u.FirstName, u.LastName, u.Phone = firstName, lastName, phone
	httpx.Success(c, http.StatusOK, publicUser(u))
}

func (a *Handler) changePassword(c *gin.Context) {
	var in passwordInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Bad(c, "Invalid password details")
		return
	}
	u := CurrentUser(c)
	if !a.auth.CheckPassword(u.PasswordHash, in.CurrentPassword) {
		httpx.Failure(c, http.StatusForbidden, "INVALID_PASSWORD", "Current password is incorrect")
		return
	}
	if in.CurrentPassword == in.NewPassword || !service.ValidRegistration(u.Email, in.NewPassword) {
		httpx.Bad(c, "Choose a new password with at least 8 characters, uppercase, lowercase and a number")
		return
	}
	hash, err := a.auth.HashPassword(in.NewPassword)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if err := a.store.Users().ChangePassword(c.Request.Context(), u.ID, hash); err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, http.StatusOK, gin.H{"changed": true})
}

func (a *Handler) closeAccount(c *gin.Context) {
	var in closeInput
	if c.ShouldBindJSON(&in) != nil || in.Password == "" {
		httpx.Bad(c, "Enter your password to close your account")
		return
	}
	u := CurrentUser(c)
	if service.HasRole(u.Roles, "admin") {
		httpx.Failure(c, http.StatusForbidden, "FORBIDDEN", "Admin accounts cannot be closed here")
		return
	}
	if !a.auth.CheckPassword(u.PasswordHash, in.Password) {
		httpx.Failure(c, http.StatusForbidden, "INVALID_PASSWORD", "Password is incorrect")
		return
	}
	open, err := a.store.Users().CountOpenOrders(c.Request.Context(), u.ID)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if open > 0 {
		httpx.Failure(c, http.StatusConflict, "OPEN_ORDERS", "Please wait until your active orders are delivered or cancelled before closing your account")
		return
	}
	if err := a.store.Users().CloseAccount(c.Request.Context(), u.ID); err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, http.StatusOK, gin.H{"closed": true})
}

func normalizeAddress(in addressInput) (domain.SavedAddress, bool) {
	address := domain.SavedAddress{
		Label: limited(in.Label, 40), FirstName: limited(in.FirstName, 80), LastName: limited(in.LastName, 80),
		AddressLine: limited(in.AddressLine, 180), Town: limited(in.Town, 80), County: limited(in.County, 80), IsDefault: in.IsDefault,
	}
	phone, valid := service.NormalizeKenyanPhone(in.Phone)
	address.Phone = phone
	return address, valid && address.Label != "" && address.FirstName != "" && address.LastName != "" && address.AddressLine != "" && address.Town != "" && address.County != ""
}

func (a *Handler) listAddresses(c *gin.Context) {
	addresses := CurrentUser(c).Addresses
	if addresses == nil {
		addresses = []domain.SavedAddress{}
	}
	httpx.Success(c, http.StatusOK, addresses)
}

func (a *Handler) saveAddresses(c *gin.Context, u user, addresses []domain.SavedAddress) bool {
	saved, err := a.store.Users().ReplaceAddresses(c.Request.Context(), u.ID, u.UpdatedAt, addresses)
	if err != nil {
		httpx.Internal(c, err)
		return false
	}
	if !saved {
		httpx.Failure(c, http.StatusConflict, "CONFLICT", "Addresses changed in another session. Reload and try again")
		return false
	}
	return true
}

func (a *Handler) createAddress(c *gin.Context) {
	var in addressInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Bad(c, "Invalid address details")
		return
	}
	address, valid := normalizeAddress(in)
	if !valid {
		httpx.Bad(c, "Complete every address field and enter a valid Kenyan mobile number")
		return
	}
	u := CurrentUser(c)
	if len(u.Addresses) >= 10 {
		httpx.Bad(c, "You can save up to 10 addresses")
		return
	}
	address.ID = bson.NewObjectID().Hex()
	if len(u.Addresses) == 0 || address.IsDefault {
		for i := range u.Addresses {
			u.Addresses[i].IsDefault = false
		}
		address.IsDefault = true
	}
	addresses := append(u.Addresses, address)
	if !a.saveAddresses(c, u, addresses) {
		return
	}
	httpx.Success(c, http.StatusCreated, address)
}

func (a *Handler) updateAddress(c *gin.Context) {
	var in addressInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Bad(c, "Invalid address details")
		return
	}
	address, valid := normalizeAddress(in)
	if !valid {
		httpx.Bad(c, "Complete every address field and enter a valid Kenyan mobile number")
		return
	}
	u := CurrentUser(c)
	index := -1
	for i := range u.Addresses {
		if u.Addresses[i].ID == c.Param("id") {
			index = i
			break
		}
	}
	if index < 0 {
		httpx.NotFound(c, "Address")
		return
	}
	address.ID = u.Addresses[index].ID
	address.IsDefault = address.IsDefault || u.Addresses[index].IsDefault
	if address.IsDefault {
		for i := range u.Addresses {
			u.Addresses[i].IsDefault = false
		}
	}
	u.Addresses[index] = address
	if !a.saveAddresses(c, u, u.Addresses) {
		return
	}
	httpx.Success(c, http.StatusOK, address)
}

func (a *Handler) deleteAddress(c *gin.Context) {
	u := CurrentUser(c)
	index := -1
	for i := range u.Addresses {
		if u.Addresses[i].ID == c.Param("id") {
			index = i
			break
		}
	}
	if index < 0 {
		httpx.NotFound(c, "Address")
		return
	}
	wasDefault := u.Addresses[index].IsDefault
	addresses := append(append([]domain.SavedAddress{}, u.Addresses[:index]...), u.Addresses[index+1:]...)
	if wasDefault && len(addresses) > 0 {
		addresses[0].IsDefault = true
	}
	if !a.saveAddresses(c, u, addresses) {
		return
	}
	httpx.Success(c, http.StatusOK, gin.H{"deleted": true})
}
