package notify

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Product is the part of a product that stock alerts need.
type Product struct {
	ID       bson.ObjectID `bson:"_id"`
	Name     string        `bson:"name"`
	Slug     string        `bson:"slug"`
	Brand    string        `bson:"brand"`
	Status   string        `bson:"status"`
	Variants []struct {
		ID          bson.ObjectID `bson:"_id"`
		Attributes  []bson.M      `bson:"attributes"`
		Stock       int           `bson:"stock"`
		IsActive    bool          `bson:"isActive"`
		IsOnRequest bool          `bson:"isOnRequest"`
		ImageKeys   []string      `bson:"imageKeys"`
	} `bson:"variants"`
}

// Option is one variant of a product as an alert describes it.
type Option struct {
	Label     string
	ImageURL  string
	Href      string
	Stock     int
	Active    bool // on sale in the storefront
	Available bool // can be bought now
}

var productFields = bson.M{"name": 1, "slug": 1, "brand": 1, "status": 1, "variants._id": 1, "variants.attributes": 1, "variants.stock": 1, "variants.isActive": 1, "variants.isOnRequest": 1, "variants.imageKeys": 1}

// ProductFields is what to project when reading a Product.
func ProductFields() bson.M { return productFields }

// Option describes a variant, and reports whether the product has it.
func (e *Engine) Option(p Product, variant bson.ObjectID) (Option, bool) {
	for _, v := range p.Variants {
		if v.ID != variant {
			continue
		}
		label := []string{}
		for _, a := range v.Attributes {
			value, _ := a["value"].(string)
			unit, _ := a["unit"].(string)
			if text := strings.TrimSpace(value + " " + unit); text != "" {
				label = append(label, text)
			}
		}
		out := Option{Label: strings.Join(label, ", "), Href: "/products/" + url.PathEscape(p.Slug), Stock: v.Stock, Active: p.Status == "active" && v.IsActive}
		out.Available = out.Active && (v.Stock > 0 || v.IsOnRequest)
		if len(p.Variants) > 1 {
			out.Href += "?variant=" + v.ID.Hex()
		}
		if len(v.ImageKeys) > 0 {
			out.ImageURL = service.NewStorage(e.cfg).PublicURL(v.ImageKeys[0])
		}
		return out, true
	}
	return Option{}, false
}

// CheckProduct tells everyone waiting for an option of this product that can
// now be bought. An alert is used up by the same transaction that writes its
// notification, so it can neither be lost nor told twice.
func (e *Engine) CheckProduct(ctx context.Context, id bson.ObjectID) error {
	waiting := bson.M{"product": id, "status": "waiting"}
	if n, err := e.collection("stock_alerts").CountDocuments(ctx, waiting, options.Count().SetLimit(1)); err != nil || n == 0 {
		return err
	}
	var p Product
	err := e.collection("products").FindOne(ctx, bson.M{"_id": id}, options.FindOne().SetProjection(productFields)).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil
	}
	if err != nil {
		return err
	}
	// Longest waiting first: stock is first come, first served.
	cur, err := e.collection("stock_alerts").Find(ctx, waiting, options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return err
	}
	var alerts []StockAlert
	if err := cur.All(ctx, &alerts); err != nil {
		return err
	}
	for _, alert := range alerts {
		option, found := e.Option(p, alert.Variant)
		if !found || !option.Available {
			continue
		}
		name := p.Name
		if option.Label != "" && len(p.Variants) > 1 {
			name += " (" + option.Label + ")"
		}
		n := notice{
			Notification: Notification{Key: "stock:" + alert.ID.Hex(), Audience: AudienceCustomer, User: alert.User, Type: "stock.back", Topic: TopicStock, Title: "Back in stock", Body: name + " is available again. Order soon, as it may sell out.", Href: option.Href, ImageURL: option.ImageURL},
			Email:        true, SMS: shorten(name, 50) + " is back in stock. Order soon:", Action: "Shop now", At: time.Now().UTC(),
		}
		if err := e.create(ctx, n, func(ctx context.Context) (bool, error) {
			now := time.Now().UTC()
			res, err := e.collection("stock_alerts").UpdateOne(ctx, bson.M{"_id": alert.ID, "status": "waiting"}, bson.M{"$set": bson.M{"status": "notified", "notifiedAt": now}})
			return err == nil && res.ModifiedCount > 0, err
		}); err != nil {
			return err
		}
	}
	return nil
}

// soldOut tells staff that an item just sold its last unit, once a day.
func (e *Engine) soldOut(ctx context.Context, m repository.Movement) error {
	if m.AvailableAfter != 0 || m.Available >= 0 || m.Type == "removed" {
		return nil
	}
	var p Product
	err := e.collection("products").FindOne(ctx, bson.M{"_id": m.Product}, options.FindOne().SetProjection(productFields)).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil
	}
	if err != nil {
		return err
	}
	option, found := e.Option(p, m.Variant)
	if !found || option.Available || !option.Active {
		return nil
	}
	body := p.Name
	if option.Label != "" {
		body += " (" + option.Label + ")"
	}
	return e.create(ctx, notice{
		Notification: Notification{Key: "staff:soldout:" + m.Variant.Hex() + ":" + m.At.Format(time.DateOnly), Audience: AudienceStaff, Type: "stock.soldout", Topic: TopicStock, Title: "Sold out", Body: body + " has no units left to sell.", Href: "/dashboard/inventory?state=out", ImageURL: option.ImageURL},
		At:           m.At,
	}, nil)
}

func shorten(text string, max int) string {
	r := []rune(text)
	if len(r) <= max {
		return text
	}
	return strings.TrimSpace(string(r[:max-3])) + "..."
}
