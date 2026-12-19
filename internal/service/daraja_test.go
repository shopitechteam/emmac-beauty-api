package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestDarajaPushQueryAndCallback(t *testing.T) {
	var push map[string]any
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := ""
		switch r.URL.Path {
		case "/oauth/v1/generate":
			if _, _, ok := r.BasicAuth(); !ok {
				t.Error("missing basic authentication")
			}
			body = `{"access_token":"mock-token","expires_in":"3599"}`
		case "/mpesa/stkpush/v1/processrequest":
			if r.Header.Get("Authorization") != "Bearer mock-token" {
				t.Error("missing bearer token")
			}
			_ = json.NewDecoder(r.Body).Decode(&push)
			body = `{"ResponseCode":"0","CheckoutRequestID":"ws_test_1","MerchantRequestID":"mr_1"}`
		case "/mpesa/stkpushquery/v1/query":
			body = `{"ResultCode":"0","ResultDesc":"Processed"}`
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{}`)), Header: http.Header{}}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
	cfg := config.MpesaConfig{BaseURL: "https://daraja.test", ConsumerKey: "key", ConsumerSecret: "secret", Shortcode: "174379", Passkey: "passkey", PartyB: "174379", TransactionType: "CustomerPayBillOnline", CallbackToken: strings.Repeat("a", 32), CallbackURL: "https://example.test/api/v1/payments/stk/token"}
	daraja := NewDaraja(cfg, client)
	accepted, err := daraja.Push(context.Background(), 550, "+254712345678", "EM-20261219-abcdef")
	if err != nil || accepted.CheckoutRequestID != "ws_test_1" {
		t.Fatalf("push: %+v %v", accepted, err)
	}
	if push["Amount"] != float64(550) || push["PhoneNumber"] != "254712345678" || len(push["AccountReference"].(string)) > 12 {
		t.Fatalf("incorrect Daraja payload: %v", push)
	}
	result, err := daraja.Query(context.Background(), accepted.CheckoutRequestID)
	if err != nil || result.State != "paid" {
		t.Fatalf("query: %+v %v", result, err)
	}
	callback, err := ParseSTKCallback([]byte(`{"Body":{"stkCallback":{"CheckoutRequestID":"ws_test_1","ResultCode":0,"CallbackMetadata":{"Item":[{"Name":"Amount","Value":550},{"Name":"MpesaReceiptNumber","Value":"AB123"},{"Name":"PhoneNumber","Value":254712345678}]}}}}`))
	if err != nil || callback.Amount != 550 || callback.Receipt != "AB123" || callback.Phone != "254712345678" {
		t.Fatalf("callback: %+v %v", callback, err)
	}
	if _, err := ParseSTKCallback([]byte(`{"Body":{"stkCallback":{"CheckoutRequestID":"ws_test_1"}}}`)); err == nil {
		t.Fatal("callback without result code accepted")
	}
	if darajaTimestamp(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)) != "20261219150000" {
		t.Fatal("timestamp must use East Africa Time")
	}
}
