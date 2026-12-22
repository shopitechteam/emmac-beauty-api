package orders

import (
	"sort"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The customer book is everyone who has bought, built from orders: online
// shoppers by account, shop customers by the phone number given at the till.
// A shop customer and an online account with the same phone are one person.
// Walk-in sales with no phone are not anyone in particular, so they are left
// out.

type bookEntry struct {
	Key        string    `json:"key"`
	Name       string    `json:"name"`
	Phone      string    `json:"phone"`
	Email      string    `json:"email"`
	UserID     string    `json:"userId,omitempty"`
	Shop       bool      `json:"shop"`
	Online     bool      `json:"online"`
	Orders     int       `json:"orders"`
	Spent      int       `json:"spent"`
	FirstOrder time.Time `json:"firstOrderAt"`
	LastOrder  time.Time `json:"lastOrderAt"`
	Favourites []string  `json:"favourites"`
	units      map[string]int
}

// customerBook: q (name, phone or email), sort (recent|spent|orders),
// page, limit.
func (a *Handler) customerBook(c *gin.Context) {
	ctx := c.Request.Context()
	projection := bson.M{"user": 1, "email": 1, "delivery.address": 1, "channel": 1, "createdAt": 1, "payment.status": 1, "payment.refundedTotal": 1, "totals.total": 1, "items.name": 1, "items.quantity": 1}
	cur, err := a.collection("orders").Find(ctx, bson.M{"status": bson.M{"$ne": "cancelled"}}, options.Find().SetProjection(projection).SetSort(bson.D{{Key: "createdAt", Value: 1}}).SetLimit(50000))
	if err != nil {
		internal(c, err)
		return
	}
	var orders []Order
	if err := cur.All(ctx, &orders); err != nil {
		internal(c, err)
		return
	}
	byKey := map[string]*bookEntry{}
	byPhone := map[string]string{} // phone -> key, to join a shop customer to their account
	for _, o := range orders {
		address := o.Delivery.Address
		phone, _ := service.NormalizeKenyanPhone(stringOf(address["phone"]))
		key := ""
		switch {
		case !o.User.IsZero():
			key = "u:" + o.User.Hex()
		case phone != "":
			key = "p:" + phone
		default:
			continue
		}
		if phone != "" {
			if other, seen := byPhone[phone]; seen && other != key {
				// Join onto whichever entry the phone first belonged to.
				key = other
			} else {
				byPhone[phone] = key
			}
		}
		e := byKey[key]
		if e == nil {
			e = &bookEntry{Key: key, FirstOrder: o.CreatedAt, units: map[string]int{}}
			byKey[key] = e
		}
		if !o.User.IsZero() {
			e.UserID = o.User.Hex()
		}
		if name := strings.TrimSpace(stringOf(address["firstName"]) + " " + stringOf(address["lastName"])); name != "" {
			e.Name = name
		}
		if phone != "" {
			e.Phone = phone
		}
		if o.Email != "" {
			e.Email = o.Email
		}
		if o.channel() == channelShop {
			e.Shop = true
		} else {
			e.Online = true
		}
		e.Orders++
		if o.Payment.Status == "paid" {
			e.Spent += o.Totals.Total - o.Payment.RefundedTotal
		}
		e.LastOrder = o.CreatedAt
		for _, item := range o.Items {
			e.units[item.Name] += item.Quantity
		}
	}
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))
	digits := strings.TrimLeft(strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, q), "0")
	rows := []*bookEntry{}
	for _, e := range byKey {
		if e.Name == "" {
			e.Name = "Customer"
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Name+" "+e.Email), q) && (digits == "" || !strings.Contains(e.Phone, digits)) {
			continue
		}
		type fav struct {
			name  string
			units int
		}
		favs := []fav{}
		for name, units := range e.units {
			favs = append(favs, fav{name, units})
		}
		sort.Slice(favs, func(i, j int) bool {
			if favs[i].units != favs[j].units {
				return favs[i].units > favs[j].units
			}
			return favs[i].name < favs[j].name
		})
		e.Favourites = []string{}
		for i := 0; i < len(favs) && i < 3; i++ {
			e.Favourites = append(e.Favourites, favs[i].name)
		}
		rows = append(rows, e)
	}
	switch c.DefaultQuery("sort", "recent") {
	case "spent":
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Spent > rows[j].Spent })
	case "orders":
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Orders > rows[j].Orders })
	default:
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].LastOrder.After(rows[j].LastOrder) })
	}
	page, limit := pageLimit(c)
	total := int64(len(rows))
	start := (page - 1) * limit
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	items := make([]gin.H, 0, end-start)
	for _, e := range rows[start:end] {
		items = append(items, gin.H{"key": e.Key, "name": e.Name, "phone": e.Phone, "email": e.Email, "userId": e.UserID, "shop": e.Shop, "online": e.Online, "orders": e.Orders, "spent": e.Spent, "firstOrderAt": e.FirstOrder, "lastOrderAt": e.LastOrder, "favourites": e.Favourites})
	}
	pageResponse(c, items, total, page, limit)
}
