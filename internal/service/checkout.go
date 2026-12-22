package service

import (
	"crypto/rand"
	"encoding/hex"
	"math"
	"regexp"
	"strings"
	"time"
)

type DeliveryOption struct {
	ID, Label, Description, ETA string
	Price                       int
	IsPickup                    bool
	// FreeFrom: orders with at least this subtotal deliver free. 0 means no free threshold.
	FreeFrom int
	// MinOrder: the smallest subtotal this option accepts. 0 means no minimum.
	MinOrder int
	// Areas the option serves: county names, plus town names shoppers often type
	// in the county field. Empty means anywhere in Kenya.
	Areas []string
}

// FreeDeliveryThreshold is the nearby-towns threshold, reported to clients for
// the "add KSh X for free delivery" hint in the bag.
const FreeDeliveryThreshold = 1500

// The delivery zones, as the storefront describes them: free around Nyahururu,
// free over KSh 1,500 to the nearby towns, and a courier to the rest of Kenya
// for orders of KSh 5,000 or more.
var DeliveryOptions = []DeliveryOption{
	{
		ID:          "nyahururu",
		Label:       "Nyahururu and surroundings",
		Description: "Free delivery on every order in Nyahururu and the surrounding area",
		ETA:         "Same day",
		Areas:       []string{"laikipia", "nyandarua", "nyahururu"},
	},
	{
		ID:          "nearby-towns",
		Label:       "Nyeri, Nakuru, Rumuruti, Ol Kalou or Gilgil",
		Description: "KSh 200, free on orders of KSh 1,500 or more",
		ETA:         "1–2 days",
		Price:       200,
		FreeFrom:    FreeDeliveryThreshold,
		Areas:       []string{"nyeri", "nakuru", "laikipia", "nyandarua", "rumuruti", "ol kalou", "olkalou", "gilgil", "nyahururu"},
	},
	{
		ID:          "rest-of-kenya",
		Label:       "Rest of Kenya",
		Description: "Courier delivery for orders of KSh 5,000 or more",
		ETA:         "3–5 days",
		Price:       350,
		MinOrder:    5000,
	},
	{
		ID:          "pickup",
		Label:       "Pick up at our shop",
		Description: "Collect from Emmac Beauty in Mairo Inya, on the outskirts of Nyahururu, near the 4NTE and tuktuk stages. Look for the Emmac Beauty sign.",
		ETA:         "Mon–Sat, 8am–6pm",
		IsPickup:    true,
	},
}

func FindDeliveryOption(id string) (DeliveryOption, bool) {
	for _, option := range DeliveryOptions {
		if option.ID == id {
			return option, true
		}
	}
	return DeliveryOption{}, false
}

func DeliveryFee(subtotal int, option DeliveryOption) int {
	if option.FreeFrom > 0 && subtotal >= option.FreeFrom {
		return 0
	}
	return option.Price
}

// MeetsDeliveryMinimum reports whether the subtotal is large enough for the option.
func MeetsDeliveryMinimum(subtotal int, option DeliveryOption) bool {
	return subtotal >= option.MinOrder
}

// DeliveryMinimumMessage explains a refused order to the shopper.
func DeliveryMinimumMessage(option DeliveryOption) string {
	return option.Label + " delivery is for orders of " + KES(option.MinOrder) + " or more. Add a little more to your bag, or choose another option."
}

var kenyanPhone = regexp.MustCompile(`^(?:\+?254|0)[17]\d{8}$`)

func NormalizeKenyanPhone(raw string) (string, bool) {
	value := strings.Join(strings.Fields(raw), "")
	if !kenyanPhone.MatchString(value) {
		return "", false
	}
	if strings.HasPrefix(value, "0") {
		return "+254" + value[1:], true
	}
	if strings.HasPrefix(value, "+") {
		return value, true
	}
	return "+" + value, true
}

// DeliveryAvailable reports whether the option serves the given county.
// "Laikipia County", "laikipia" and " Laikipia " all match.
func DeliveryAvailable(option DeliveryOption, county string) bool {
	if len(option.Areas) == 0 {
		return true
	}
	county = strings.TrimSpace(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(county)), " county"))
	for _, area := range option.Areas {
		if area == county {
			return true
		}
	}
	return false
}

func VATIncluded(total int) int { return int(math.Round(float64(total) * 0.16 / 1.16)) }

func OrderStatusAllowed(from, to string) bool {
	if from == to {
		return true
	}
	for _, allowed := range map[string][]string{
		"pending":    {"processing", "cancelled"},
		"processing": {"shipped", "cancelled"},
		"shipped":    {"delivered"},
	}[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

func NewOrderReference() (string, error) {
	buffer := make([]byte, 3)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return "EM-" + time.Now().Format("20060102") + "-" + hex.EncodeToString(buffer), nil
}
