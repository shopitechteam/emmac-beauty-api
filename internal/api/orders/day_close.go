package orders

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Closing the day: at the end of trading someone counts the cash drawer and
// the system says what it should hold.
//
//	expected = float left in from the last close
//	         + cash taken for sales paid today (shop and cash on delivery)
//	         − cash refunds given today
//	         − expenses paid from the drawer today
//
// The count is saved with the difference, and what is left in the drawer
// becomes the next day's float. M-Pesa is shown for checking against the
// M-Pesa statement but never goes in the drawer.

type dayFigures struct {
	Date         string `bson:"date" json:"date"`
	Sales        int    `bson:"sales" json:"sales"`
	Items        int    `bson:"items" json:"items"`
	Cash         int    `bson:"cash" json:"cash"`
	CashSales    int    `bson:"cashSales" json:"cashSales"`
	Mpesa        int    `bson:"mpesa" json:"mpesa"`
	MpesaSales   int    `bson:"mpesaSales" json:"mpesaSales"`
	Shop         int    `bson:"shop" json:"shop"`
	Online       int    `bson:"online" json:"online"`
	CashRefunds  int    `bson:"cashRefunds" json:"cashRefunds"`
	CashExpenses int    `bson:"cashExpenses" json:"cashExpenses"`
	Expenses     int    `bson:"expenses" json:"expenses"`
	Float        int    `bson:"float" json:"float"`
	Expected     int    `bson:"expected" json:"expected"`
}

type dayCloseRecord struct {
	Date       string     `bson:"_id" json:"date"`
	Figures    dayFigures `bson:"figures" json:"figures"`
	Counted    int        `bson:"counted" json:"counted"`
	Difference int        `bson:"difference" json:"difference"`
	TakenOut   int        `bson:"takenOut" json:"takenOut"`
	Left       int        `bson:"left" json:"left"`
	Note       string     `bson:"note,omitempty" json:"note,omitempty"`
	ClosedBy   string     `bson:"closedBy" json:"closedBy"`
	ClosedAt   time.Time  `bson:"closedAt" json:"closedAt"`
	// Earlier counts for the same day, when it was closed again.
	History []dayCloseRecord `bson:"history,omitempty" json:"history,omitempty"`
}

func parseDay(s string) (time.Time, bool) {
	day, err := time.ParseInLocation("2006-01-02", s, nairobi)
	if err != nil || day.After(time.Now().In(nairobi)) {
		return time.Time{}, false
	}
	return day, true
}

// figuresFor works out the day's money. profit is the gross profit of the
// sales paid that day, for the owner's summary.
func (a *Handler) figuresFor(ctx context.Context, date string, day time.Time) (dayFigures, salesTally, error) {
	f := dayFigures{Date: date}
	var t salesTally
	start, end := day.UTC(), day.AddDate(0, 0, 1).UTC()
	cur, err := a.collection("orders").Find(ctx, bson.M{"payment.status": "paid", "status": bson.M{"$ne": "cancelled"}, "payment.paidAt": bson.M{"$gte": start, "$lt": end}})
	if err != nil {
		return f, t, err
	}
	var paid []Order
	if err := cur.All(ctx, &paid); err != nil {
		return f, t, err
	}
	for _, o := range paid {
		f.Sales++
		for _, item := range o.Items {
			f.Items += item.Quantity
		}
		switch o.Payment.Method {
		case "cash":
			f.Cash += o.Totals.Total
			f.CashSales++
		default:
			f.Mpesa += o.Totals.Total
			f.MpesaSales++
		}
		if o.channel() == channelShop {
			f.Shop += o.Totals.Total
		} else {
			f.Online += o.Totals.Total
		}
		t.add(o.tally())
	}
	// Refunds can be for an order paid on any day.
	cur, err = a.collection("orders").Find(ctx, bson.M{"payment.refunds": bson.M{"$elemMatch": bson.M{"method": "cash", "at": bson.M{"$gte": start, "$lt": end}}}})
	if err != nil {
		return f, t, err
	}
	var refunded []Order
	if err := cur.All(ctx, &refunded); err != nil {
		return f, t, err
	}
	for _, o := range refunded {
		for _, r := range o.Payment.Refunds {
			if r.Method == "cash" && !r.At.Before(start) && r.At.Before(end) {
				f.CashRefunds += r.Amount
			}
		}
	}
	_, spent, err := a.expensesBetween(ctx, date, date)
	if err != nil {
		return f, t, err
	}
	f.Expenses, f.CashExpenses = spent.Total, spent.Cash
	// The float is what the last close before this day left in the drawer.
	var last dayCloseRecord
	err = a.collection("day_closes").FindOne(ctx, bson.M{"_id": bson.M{"$lt": date}}, options.FindOne().SetSort(bson.D{{Key: "_id", Value: -1}})).Decode(&last)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return f, t, err
	}
	f.Float = last.Left
	f.Expected = f.Float + f.Cash - f.CashRefunds - f.CashExpenses
	return f, t, nil
}

// dayClose: date (YYYY-MM-DD, default today). The figures, and the close if
// the day has one.
func (a *Handler) dayClose(c *gin.Context) {
	date := c.DefaultQuery("date", time.Now().In(nairobi).Format("2006-01-02"))
	day, ok := parseDay(date)
	if !ok {
		bad(c, "date must be today or an earlier day, as YYYY-MM-DD")
		return
	}
	ctx := c.Request.Context()
	f, t, err := a.figuresFor(ctx, date, day)
	if err != nil {
		internal(c, err)
		return
	}
	out := gin.H{"date": date, "figures": f, "closed": nil}
	var rec dayCloseRecord
	err = a.collection("day_closes").FindOne(ctx, bson.M{"_id": date}).Decode(&rec)
	if err == nil {
		out["closed"] = rec
	} else if !errors.Is(err, mongo.ErrNoDocuments) {
		internal(c, err)
		return
	}
	if auth.SeesCosts(c) {
		out["profit"] = gin.H{"profit": t.Profit, "costedSale": t.CostedSale, "uncosted": t.Uncosted, "afterExpenses": t.Profit - f.Expenses}
	}
	success(c, http.StatusOK, out)
}

// closeDay saves the drawer count for a day. Closing a day again keeps the
// earlier count in its history.
func (a *Handler) closeDay(c *gin.Context) {
	date := c.Param("date")
	day, ok := parseDay(date)
	if !ok {
		bad(c, "date must be today or an earlier day, as YYYY-MM-DD")
		return
	}
	var in struct {
		Counted  *int   `json:"counted"`
		TakenOut int    `json:"takenOut"`
		Note     string `json:"note"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Counted == nil || *in.Counted < 0 || *in.Counted > 100_000_000 {
		bad(c, "Enter the cash counted in the drawer")
		return
	}
	note := strings.TrimSpace(in.Note)
	switch {
	case in.TakenOut < 0 || in.TakenOut > *in.Counted:
		bad(c, "Cash taken out must be between 0 and the cash counted")
		return
	case len(note) > 500:
		bad(c, "Keep the note under 500 characters")
		return
	}
	ctx := c.Request.Context()
	f, _, err := a.figuresFor(ctx, date, day)
	if err != nil {
		internal(c, err)
		return
	}
	rec := dayCloseRecord{Date: date, Figures: f, Counted: *in.Counted, Difference: *in.Counted - f.Expected, TakenOut: in.TakenOut, Left: *in.Counted - in.TakenOut, Note: note, ClosedBy: staffOf(c).Name, ClosedAt: time.Now().UTC()}
	if rec.Difference != 0 && note == "" {
		bad(c, "The count is different from what the drawer should hold. Add a note saying why, or count again.")
		return
	}
	var previous dayCloseRecord
	err = a.collection("day_closes").FindOne(ctx, bson.M{"_id": date}).Decode(&previous)
	switch {
	case err == nil:
		rec.History = previous.History
		previous.History = nil
		rec.History = append(rec.History, previous)
	case !errors.Is(err, mongo.ErrNoDocuments):
		internal(c, err)
		return
	}
	if _, err := a.collection("day_closes").ReplaceOne(ctx, bson.M{"_id": date}, rec, options.Replace().SetUpsert(true)); err != nil {
		internal(c, err)
		return
	}
	a.dayCloseWith(c, date)
}

func (a *Handler) dayCloseWith(c *gin.Context, date string) {
	q := c.Request.URL.Query()
	q.Set("date", date)
	c.Request.URL.RawQuery = q.Encode()
	a.dayClose(c)
}

// dayCloseHistory lists the last 60 closes, newest first.
func (a *Handler) dayCloseHistory(c *gin.Context) {
	cur, err := a.collection("day_closes").Find(c.Request.Context(), bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: -1}}).SetLimit(60).SetProjection(bson.M{"history": 0}))
	if err != nil {
		internal(c, err)
		return
	}
	rows := []dayCloseRecord{}
	if err := cur.All(c.Request.Context(), &rows); err != nil {
		internal(c, err)
		return
	}
	success(c, http.StatusOK, gin.H{"items": rows})
}
