package orders

import (
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// nairobi is the shop's clock: "today" starts at midnight in Nyahururu, not UTC.
var nairobi = func() *time.Location {
	if loc, err := time.LoadLocation("Africa/Nairobi"); err == nil {
		return loc
	}
	return time.FixedZone("EAT", 3*60*60)
}()

// adminSummary is the dashboard's commerce panel: what needs doing now, and
// what has been sold and made. Revenue counts money received and kept (paid orders, by
// when they were paid, less refunds); order counts exclude cancelled orders.
func (a *Handler) adminSummary(c *gin.Context) {
	ctx := c.Request.Context()
	now := time.Now().In(nairobi)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, nairobi).UTC()
	week := today.AddDate(0, 0, -6)
	month := today.AddDate(0, 0, -29)
	// The chart covers 60 days so the last 30 can be compared with the 30 before.
	const chartDays = 60
	chartFrom := today.AddDate(0, 0, -(chartDays - 1))
	day := func(field string) bson.M {
		return bson.M{"$dateToString": bson.M{"format": "%Y-%m-%d", "date": "$" + field, "timezone": "Africa/Nairobi"}}
	}

	window := func(field string, since time.Time) bson.M {
		kept := bson.M{"$subtract": bson.A{"$totals.total", bson.M{"$ifNull": bson.A{"$payment.refundedTotal", 0}}}}
		return bson.M{"$sum": bson.M{"$cond": bson.A{bson.M{"$gte": bson.A{"$" + field, since}}, kept, 0}}}
	}
	count := func(since time.Time) bson.M {
		return bson.M{"$sum": bson.M{"$cond": bson.A{bson.M{"$gte": bson.A{"$createdAt", since}}, 1, 0}}}
	}
	pipeline := mongo.Pipeline{
		{{Key: "$facet", Value: bson.M{
			"byStatus":      bson.A{bson.M{"$group": bson.M{"_id": "$status", "n": bson.M{"$sum": 1}}}},
			"paymentReview": bson.A{bson.M{"$match": bson.M{"payment.status": "needs_review"}}, bson.M{"$count": "n"}},
			"refunds":       bson.A{bson.M{"$match": bson.M{"refundDue": bson.M{"$gt": 0}}}, bson.M{"$group": bson.M{"_id": nil, "n": bson.M{"$sum": 1}, "amount": bson.M{"$sum": "$refundDue"}}}},
			"revenue": bson.A{
				bson.M{"$match": bson.M{"payment.status": "paid", "payment.paidAt": bson.M{"$gte": month}}},
				bson.M{"$group": bson.M{"_id": nil, "today": window("payment.paidAt", today), "week": window("payment.paidAt", week), "month": window("payment.paidAt", month)}},
			},
			"orders": bson.A{
				bson.M{"$match": bson.M{"status": bson.M{"$ne": "cancelled"}, "createdAt": bson.M{"$gte": month}}},
				bson.M{"$group": bson.M{"_id": nil, "today": count(today), "week": count(week), "month": count(month)}},
			},
			"dailyRevenue": bson.A{
				bson.M{"$match": bson.M{"payment.status": "paid", "payment.paidAt": bson.M{"$gte": chartFrom}}},
				bson.M{"$group": bson.M{"_id": day("payment.paidAt"), "amount": bson.M{"$sum": bson.M{"$subtract": bson.A{"$totals.total", bson.M{"$ifNull": bson.A{"$payment.refundedTotal", 0}}}}}}},
			},
			"dailyOrders": bson.A{
				bson.M{"$match": bson.M{"status": bson.M{"$ne": "cancelled"}, "createdAt": bson.M{"$gte": chartFrom}}},
				bson.M{"$group": bson.M{"_id": day("createdAt"), "n": bson.M{"$sum": 1}}},
			},
			"topProducts": bson.A{
				bson.M{"$match": bson.M{"status": bson.M{"$ne": "cancelled"}, "createdAt": bson.M{"$gte": month}}},
				bson.M{"$unwind": "$items"},
				bson.M{"$group": bson.M{"_id": "$items.product", "name": bson.M{"$first": "$items.name"}, "imageUrl": bson.M{"$first": "$items.imageUrl"}, "units": bson.M{"$sum": "$items.quantity"}, "revenue": bson.M{"$sum": "$items.lineTotal"}}},
				bson.M{"$sort": bson.D{{Key: "units", Value: -1}, {Key: "revenue", Value: -1}}},
				bson.M{"$limit": 5},
			},
		}}},
	}
	var facets []struct {
		ByStatus []struct {
			ID string `bson:"_id"`
			N  int    `bson:"n"`
		} `bson:"byStatus"`
		PaymentReview []struct {
			N int `bson:"n"`
		} `bson:"paymentReview"`
		Refunds []struct {
			N      int `bson:"n"`
			Amount int `bson:"amount"`
		} `bson:"refunds"`
		Revenue []struct {
			Today int `bson:"today"`
			Week  int `bson:"week"`
			Month int `bson:"month"`
		} `bson:"revenue"`
		Orders []struct {
			Today int `bson:"today"`
			Week  int `bson:"week"`
			Month int `bson:"month"`
		} `bson:"orders"`
		DailyRevenue []struct {
			Day    string `bson:"_id"`
			Amount int    `bson:"amount"`
		} `bson:"dailyRevenue"`
		DailyOrders []struct {
			Day string `bson:"_id"`
			N   int    `bson:"n"`
		} `bson:"dailyOrders"`
		TopProducts []struct {
			ID       bson.ObjectID `bson:"_id"`
			Name     string        `bson:"name"`
			ImageURL string        `bson:"imageUrl"`
			Units    int           `bson:"units"`
			Revenue  int           `bson:"revenue"`
		} `bson:"topProducts"`
	}
	var paid, recentOrders []Order
	find := func(into *[]Order, filter bson.M, opts *options.FindOptionsBuilder) error {
		cur, err := a.collection("orders").Find(ctx, filter, opts)
		if err != nil {
			return err
		}
		return cur.All(ctx, into)
	}
	err := httpx.Together(
		func() error {
			cur, err := a.collection("orders").Aggregate(ctx, pipeline)
			if err != nil {
				return err
			}
			return cur.All(ctx, &facets)
		},
		func() error {
			return find(&paid, bson.M{"payment.status": "paid", "status": bson.M{"$ne": "cancelled"}, "payment.paidAt": bson.M{"$gte": chartFrom}},
				options.Find().SetProjection(bson.M{"items": 1, "returns": 1, "status": 1, "totals": 1, "payment": 1}))
		},
		func() error {
			return find(&recentOrders, bson.M{}, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(6))
		},
	)
	if err != nil {
		internal(c, err)
		return
	}
	statuses := gin.H{"pending": 0, "processing": 0, "shipped": 0, "delivered": 0, "cancelled": 0, "returned": 0}
	review, refunds, refundAmount := 0, 0, 0
	revenue := gin.H{"today": 0, "week": 0, "month": 0}
	orders := gin.H{"today": 0, "week": 0, "month": 0}
	top := []gin.H{}
	dayRevenue, dayOrders := map[string]int{}, map[string]int{}
	if len(facets) == 1 {
		f := facets[0]
		for _, d := range f.DailyRevenue {
			dayRevenue[d.Day] = d.Amount
		}
		for _, d := range f.DailyOrders {
			dayOrders[d.Day] = d.N
		}
		for _, s := range f.ByStatus {
			statuses[s.ID] = s.N
		}
		if len(f.PaymentReview) == 1 {
			review = f.PaymentReview[0].N
		}
		if len(f.Refunds) == 1 {
			refunds, refundAmount = f.Refunds[0].N, f.Refunds[0].Amount
		}
		if len(f.Revenue) == 1 {
			revenue = gin.H{"today": f.Revenue[0].Today, "week": f.Revenue[0].Week, "month": f.Revenue[0].Month}
		}
		if len(f.Orders) == 1 {
			orders = gin.H{"today": f.Orders[0].Today, "week": f.Orders[0].Week, "month": f.Orders[0].Month}
		}
		for _, p := range f.TopProducts {
			top = append(top, gin.H{"productId": p.ID.Hex(), "name": p.Name, "imageUrl": p.ImageURL, "units": p.Units, "revenue": p.Revenue})
		}
	}

	// Profit per day, worked out the same way as the Sales record book (see
	// profit.go): paid, not cancelled, goods kept, over lines with a buying price.
	dayProfit := map[string]*salesTally{}
	profit := map[string]*salesTally{"today": {}, "week": {}, "month": {}}
	for _, o := range paid {
		if o.Payment.PaidAt == nil {
			continue
		}
		t := o.tally()
		at := *o.Payment.PaidAt
		d := at.In(nairobi).Format("2006-01-02")
		if dayProfit[d] == nil {
			dayProfit[d] = &salesTally{}
		}
		dayProfit[d].add(t)
		for name, since := range map[string]time.Time{"today": today, "week": week, "month": month} {
			if !at.Before(since) {
				profit[name].add(t)
			}
		}
	}
	profitOut := gin.H{}
	for name, t := range profit {
		profitOut[name] = gin.H{"profit": t.Profit, "costedSale": t.CostedSale, "cost": t.Cost, "uncosted": t.Uncosted}
	}

	// Every day appears, oldest first, so a quiet day shows as zero, not a gap.
	daily := make([]gin.H, 0, chartDays)
	for i := chartDays - 1; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		p := dayProfit[d]
		if p == nil {
			p = &salesTally{}
		}
		day := gin.H{"date": d, "revenue": dayRevenue[d], "orders": dayOrders[d], "profit": p.Profit, "costedSale": p.CostedSale, "uncosted": p.Uncosted}
		if !auth.SeesCosts(c) {
			delete(day, "profit")
			delete(day, "costedSale")
			delete(day, "uncosted")
		}
		daily = append(daily, day)
	}
	if !auth.SeesCosts(c) {
		profitOut = nil
	}

	recent := make([]gin.H, 0, len(recentOrders))
	for _, o := range recentOrders {
		recent = append(recent, o.adminCard())
	}
	success(c, 200, gin.H{
		"statusCounts": statuses,
		"needsAction":  gin.H{"toProcess": statuses["pending"].(int) + statuses["processing"].(int), "paymentReview": review, "refundsDue": refunds, "refundDueAmount": refundAmount},
		"revenue":      revenue,
		"profit":       profitOut,
		"orders":       orders,
		"topProducts":  top,
		"daily":        daily,
		"recentOrders": recent,
		"currency":     "KES",
		"timezone":     "Africa/Nairobi",
		"generatedAt":  time.Now().UTC(),
	})
}
