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
}

var DeliveryOptions = []DeliveryOption{
	{"nairobi-same-day", "Nairobi Same Day", "Order before 2pm — delivered today", "Today", 200, false},
	{"nairobi-standard", "Nairobi Standard", "Delivered within 1–2 business days", "1–2 days", 150, false},
	{"nationwide", "Nationwide Courier", "G4S / DHL — all 47 counties covered", "2–4 days", 350, false},
	{"pickup", "Pick up at our shop", "Collect from Emmac Beauty in Mairo Inya, on the outskirts of Nyahururu, near the 4NTE and tuktuk stages. Look for the Emmac Beauty sign.", "Open 8am–6pm", 0, true},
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
	if subtotal >= 1500 {
		return 0
	}
	return option.Price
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

func DeliveryAvailable(option DeliveryOption, county string) bool {
	if option.ID == "nairobi-same-day" || option.ID == "nairobi-standard" {
		county = strings.ToLower(strings.TrimSpace(county))
		return county == "nairobi" || county == "nairobi city"
	}
	return true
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
