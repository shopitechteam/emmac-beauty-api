package orders

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Profit here is gross profit: what the goods sold for less what they cost
// the shop, at the prices recorded on each order line when it was sold. Units
// that came back are left out with their cost, delivery fees are not profit,
// and a line sold without a buying price is counted separately (uncosted) so
// the figure never pretends an unknown cost was zero.

// salesTally adds up a set of paid orders.
type salesTally struct {
	Orders     int `json:"orders"`
	Units      int `json:"units"`
	Sales      int `json:"sales"`      // goods sold, at the prices paid
	AtRRP      int `json:"atRrp"`      // the same goods at their RRP
	Discount   int `json:"discount"`   // given below RRP
	Delivery   int `json:"delivery"`   // delivery fees charged
	Received   int `json:"received"`   // money kept: paid less refunded
	Cost       int `json:"cost"`       // buying price of the goods with one
	Profit     int `json:"profit"`     // sales less cost, over goods with a buying price
	Uncosted   int `json:"uncosted"`   // units sold without a buying price
	CostedSale int `json:"costedSale"` // sales over goods with a buying price
}

func (t *salesTally) add(o salesTally) {
	t.Orders += o.Orders
	t.Units += o.Units
	t.Sales += o.Sales
	t.AtRRP += o.AtRRP
	t.Discount += o.Discount
	t.Delivery += o.Delivery
	t.Received += o.Received
	t.Cost += o.Cost
	t.Profit += o.Profit
	t.Uncosted += o.Uncosted
	t.CostedSale += o.CostedSale
}

// keptLine is an order line and how many of its units the customer kept.
type keptLine struct {
	item orderItem
	kept int
}

// keptLines is every line with units still sold, after returns.
func (o Order) keptLines() []keptLine {
	returned := map[bson.ObjectID]int{}
	for _, r := range o.Returns {
		for _, l := range r.Lines {
			returned[l.Item] += l.Quantity
		}
	}
	out := []keptLine{}
	for _, i := range o.Items {
		if kept := i.Quantity - returned[i.ID]; kept > 0 {
			out = append(out, keptLine{item: i, kept: kept})
		}
	}
	return out
}

// lineTally is one line's part of a tally.
func lineTally(l keptLine) salesTally {
	i, kept := l.item, l.kept
	list := i.ListPrice
	if list == 0 {
		list = i.UnitPrice
	}
	t := salesTally{Units: kept, Sales: i.UnitPrice * kept, AtRRP: list * kept}
	if list > i.UnitPrice {
		t.Discount = (list - i.UnitPrice) * kept
	}
	if i.UnitCost > 0 {
		t.Cost = i.UnitCost * kept
		t.CostedSale = i.UnitPrice * kept
		t.Profit = t.CostedSale - t.Cost
	} else {
		t.Uncosted = kept
	}
	return t
}

// tally is one paid order's contribution to the record book.
func (o Order) tally() salesTally {
	t := salesTally{Orders: 1, Received: o.Totals.Total - o.Payment.RefundedTotal}
	if o.Status != "returned" {
		t.Delivery = o.Totals.DeliveryFee
	}
	for _, l := range o.keptLines() {
		t.add(lineTally(l))
	}
	return t
}

// categoryRef names the top-level category a product sits under.
type categoryRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// topCategories maps each product to its top-level category (Skincare,
// Haircare...), so profit can be read by department. Products since deleted,
// or never categorised, are left out of the map.
func (a *Handler) topCategories(ctx context.Context, products []bson.ObjectID) (map[bson.ObjectID]categoryRef, error) {
	out := map[bson.ObjectID]categoryRef{}
	if len(products) == 0 {
		return out, nil
	}
	cur, err := a.collection("products").Find(ctx, bson.M{"_id": bson.M{"$in": products}}, options.Find().SetProjection(bson.M{"category": 1}))
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID       bson.ObjectID `bson:"_id"`
		Category bson.ObjectID `bson:"category"`
	}
	if err = cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	// The category tree is small (a few hundred rows): read it once.
	cur, err = a.collection("categories").Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"name": 1, "slug": 1, "parent": 1}))
	if err != nil {
		return nil, err
	}
	var cats []struct {
		ID     bson.ObjectID  `bson:"_id"`
		Name   string         `bson:"name"`
		Slug   string         `bson:"slug"`
		Parent *bson.ObjectID `bson:"parent"`
	}
	if err = cur.All(ctx, &cats); err != nil {
		return nil, err
	}
	type node struct {
		name, slug string
		parent     *bson.ObjectID
	}
	tree := map[bson.ObjectID]node{}
	for _, c := range cats {
		tree[c.ID] = node{c.Name, c.Slug, c.Parent}
	}
	root := func(id bson.ObjectID) (categoryRef, bool) {
		for depth := 0; depth < 10; depth++ {
			n, ok := tree[id]
			if !ok {
				return categoryRef{}, false
			}
			if n.parent == nil || n.parent.IsZero() {
				return categoryRef{ID: id.Hex(), Name: n.name, Slug: n.slug}, true
			}
			id = *n.parent
		}
		return categoryRef{}, false
	}
	for _, r := range rows {
		if ref, ok := root(r.Category); ok {
			out[r.ID] = ref
		}
	}
	return out, nil
}
