package orders

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// An expense is money the shop spends that is not stock for sale: rent,
// wages, transport, electricity. Stock is costed through each product's
// buying price, so recording a supplier payment here would count it twice.
// Profit after expenses is the gross profit of the period less these.
type expense struct {
	ID       bson.ObjectID `bson:"_id" json:"id"`
	Date     string        `bson:"date" json:"date"` // YYYY-MM-DD, Nairobi
	Category string        `bson:"category" json:"category"`
	Amount   int           `bson:"amount" json:"amount"`
	Note     string        `bson:"note,omitempty" json:"note,omitempty"`
	// PaidWith is cash, mpesa or bank. Cash comes out of the till drawer and
	// lowers what closing the day expects to find there.
	PaidWith  string        `bson:"paidWith" json:"paidWith"`
	By        bson.ObjectID `bson:"by" json:"-"`
	ByName    string        `bson:"byName" json:"byName"`
	CreatedAt time.Time     `bson:"createdAt" json:"createdAt"`
}

var expenseCategories = []string{"rent", "salaries", "transport", "utilities", "airtime", "packaging", "marketing", "licences", "repairs", "other"}

func validExpenseCategory(s string) bool {
	for _, c := range expenseCategories {
		if c == s {
			return true
		}
	}
	return false
}

type expenseTotals struct {
	Total      int            `json:"total"`
	Count      int            `json:"count"`
	ByCategory map[string]int `json:"byCategory"`
	Cash       int            `json:"cash"`
}

// expensesBetween returns the expenses dated from..to (inclusive, YYYY-MM-DD)
// and their totals.
func (a *Handler) expensesBetween(ctx context.Context, from, to string) ([]expense, expenseTotals, error) {
	totals := expenseTotals{ByCategory: map[string]int{}}
	cur, err := a.collection("expenses").Find(ctx, bson.M{"date": bson.M{"$gte": from, "$lte": to}}, options.Find().SetSort(bson.D{{Key: "date", Value: -1}, {Key: "createdAt", Value: -1}}).SetLimit(2000))
	if err != nil {
		return nil, totals, err
	}
	rows := []expense{}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, totals, err
	}
	for _, e := range rows {
		totals.Total += e.Amount
		totals.Count++
		totals.ByCategory[e.Category] += e.Amount
		if e.PaidWith == "cash" {
			totals.Cash += e.Amount
		}
	}
	return rows, totals, nil
}

func dateRange(c *gin.Context) (string, string, bool) {
	today := time.Now().In(nairobi).Format("2006-01-02")
	from, to := c.DefaultQuery("from", today), c.DefaultQuery("to", today)
	f, errFrom := time.ParseInLocation("2006-01-02", from, nairobi)
	t, errTo := time.ParseInLocation("2006-01-02", to, nairobi)
	if errFrom != nil || errTo != nil || t.Before(f) || t.Sub(f) > 366*24*time.Hour {
		bad(c, "from and to must be dates (YYYY-MM-DD), from on or before to, at most a year apart")
		return "", "", false
	}
	return from, to, true
}

// listExpenses: from, to (YYYY-MM-DD, default today).
func (a *Handler) listExpenses(c *gin.Context) {
	from, to, ok := dateRange(c)
	if !ok {
		return
	}
	rows, totals, err := a.expensesBetween(c.Request.Context(), from, to)
	if err != nil {
		internal(c, err)
		return
	}
	type share struct {
		Category string `json:"category"`
		Amount   int    `json:"amount"`
	}
	shares := []share{}
	for k, v := range totals.ByCategory {
		shares = append(shares, share{k, v})
	}
	sort.Slice(shares, func(i, j int) bool { return shares[i].Amount > shares[j].Amount })
	success(c, http.StatusOK, gin.H{"from": from, "to": to, "items": rows, "total": totals.Total, "count": totals.Count, "cash": totals.Cash, "byCategory": shares, "categories": expenseCategories})
}

func (a *Handler) createExpense(c *gin.Context) {
	var in struct {
		Date     string `json:"date"`
		Category string `json:"category"`
		Amount   int    `json:"amount"`
		Note     string `json:"note"`
		PaidWith string `json:"paidWith"`
	}
	if c.ShouldBindJSON(&in) != nil {
		bad(c, "Invalid expense")
		return
	}
	today := time.Now().In(nairobi)
	if in.Date == "" {
		in.Date = today.Format("2006-01-02")
	}
	day, err := time.ParseInLocation("2006-01-02", in.Date, nairobi)
	note := strings.TrimSpace(in.Note)
	switch {
	case err != nil || day.After(today) || today.Sub(day) > 400*24*time.Hour:
		bad(c, "Choose a date in the last year, not in the future")
		return
	case !validExpenseCategory(in.Category):
		bad(c, "Choose what the money was for")
		return
	case in.Amount < 1 || in.Amount > 10_000_000:
		bad(c, "Enter an amount of at least KES 1")
		return
	case in.PaidWith != "cash" && in.PaidWith != "mpesa" && in.PaidWith != "bank":
		bad(c, "Choose how it was paid: cash, M-Pesa or bank")
		return
	case len(note) > 300:
		bad(c, "Keep the note under 300 characters")
		return
	case in.Category == "other" && note == "":
		bad(c, "Add a short note saying what it was for")
		return
	}
	who := staffOf(c)
	e := expense{ID: bson.NewObjectID(), Date: in.Date, Category: in.Category, Amount: in.Amount, Note: note, PaidWith: in.PaidWith, By: who.ID, ByName: who.Name, CreatedAt: time.Now().UTC()}
	if _, err := a.collection("expenses").InsertOne(c.Request.Context(), e); err != nil {
		internal(c, err)
		return
	}
	success(c, http.StatusCreated, e)
}

func (a *Handler) deleteExpense(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		notFound(c, "Expense")
		return
	}
	var e expense
	err = a.collection("expenses").FindOneAndDelete(c.Request.Context(), bson.M{"_id": id}).Decode(&e)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Expense")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	success(c, http.StatusOK, gin.H{"deleted": true})
}
