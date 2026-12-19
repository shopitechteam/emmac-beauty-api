package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
)

var ErrDarajaNotConfigured = errors.New("Daraja is not configured")

type DarajaError struct {
	Code      string
	Message   string
	Ambiguous bool
}

func (e *DarajaError) Error() string { return e.Message }

type PushAccepted struct {
	MerchantRequestID string
	CheckoutRequestID string
	CustomerMessage   string
}

type QueryResult struct {
	State       string // paid, failed, or pending
	Code        string
	Description string
}

type Daraja struct {
	cfg          config.MpesaConfig
	client       *http.Client
	mu           sync.Mutex
	token        string
	tokenExpires time.Time
}

func NewDaraja(cfg config.MpesaConfig, client *http.Client) *Daraja {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &Daraja{cfg: cfg, client: client}
}

func (d *Daraja) Ready() bool { return d.cfg.Ready() }

func (d *Daraja) accessToken(ctx context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.token != "" && time.Until(d.tokenExpires) > time.Minute {
		return d.token, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	endpoint := d.cfg.BaseURL + "/oauth/v1/generate?grant_type=client_credentials"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(d.cfg.ConsumerKey, d.cfg.ConsumerSecret)
	resp, err := d.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   any    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}
	if resp.StatusCode != 200 || body.AccessToken == "" {
		return "", &DarajaError{Code: "AUTH", Message: "Daraja rejected the API credentials"}
	}
	seconds, err := strconv.Atoi(textValue(body.ExpiresIn))
	if err != nil || seconds < 1 {
		seconds = 3599
	}
	d.token, d.tokenExpires = body.AccessToken, time.Now().Add(time.Duration(seconds)*time.Second)
	return d.token, nil
}

func (d *Daraja) post(ctx context.Context, path string, payload any, timeout time.Duration) (int, map[string]any, error) {
	for attempt := 0; attempt < 2; attempt++ {
		token, err := d.accessToken(ctx)
		if err != nil {
			return 0, nil, err
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		req, err := http.NewRequestWithContext(callCtx, http.MethodPost, d.cfg.BaseURL+path, bytes.NewReader(body))
		if err != nil {
			cancel()
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := d.client.Do(req)
		if err != nil {
			cancel()
			return 0, nil, &DarajaError{Code: "NETWORK", Message: "Daraja did not answer", Ambiguous: path == "/mpesa/stkpush/v1/processrequest"}
		}
		var result map[string]any
		decodeErr := json.NewDecoder(resp.Body).Decode(&result)
		_ = resp.Body.Close()
		cancel()
		if decodeErr != nil {
			result = map[string]any{}
		}
		if resp.StatusCode == 401 || textValue(result["errorCode"]) == "404.001.03" {
			d.mu.Lock()
			d.token = ""
			d.mu.Unlock()
			continue
		}
		return resp.StatusCode, result, nil
	}
	return 0, nil, &DarajaError{Code: "AUTH", Message: "Daraja rejected the access token"}
}

func darajaTimestamp(now time.Time) string {
	return now.In(time.FixedZone("EAT", 3*60*60)).Format("20060102150405")
}

func (d *Daraja) password(timestamp string) string {
	return base64.StdEncoding.EncodeToString([]byte(d.cfg.Shortcode + d.cfg.Passkey + timestamp))
}

func darajaPhone(canonical string) string { return strings.TrimPrefix(canonical, "+") }

func (d *Daraja) Push(ctx context.Context, amount int, phone, reference string) (PushAccepted, error) {
	if !d.Ready() {
		return PushAccepted{}, ErrDarajaNotConfigured
	}
	if amount < 1 {
		return PushAccepted{}, &DarajaError{Code: "AMOUNT", Message: "M-Pesa amount must be at least KES 1"}
	}
	timestamp := darajaTimestamp(time.Now())
	if len(reference) > 12 {
		reference = reference[:12]
	}
	payload := map[string]any{
		"BusinessShortCode": d.cfg.Shortcode, "Password": d.password(timestamp), "Timestamp": timestamp,
		"TransactionType": d.cfg.TransactionType, "Amount": amount, "PartyA": darajaPhone(phone),
		"PartyB": d.cfg.PartyB, "PhoneNumber": darajaPhone(phone), "CallBackURL": d.cfg.CallbackURL,
		"AccountReference": reference, "TransactionDesc": "Emmac order",
	}
	status, body, err := d.post(ctx, "/mpesa/stkpush/v1/processrequest", payload, 30*time.Second)
	if err != nil {
		return PushAccepted{}, err
	}
	if status == 200 && textValue(body["ResponseCode"]) == "0" {
		id := textValue(body["CheckoutRequestID"])
		if id == "" {
			return PushAccepted{}, &DarajaError{Code: "UNKNOWN", Message: "Daraja accepted the prompt without a checkout ID", Ambiguous: true}
		}
		return PushAccepted{MerchantRequestID: textValue(body["MerchantRequestID"]), CheckoutRequestID: id, CustomerMessage: textValue(body["CustomerMessage"])}, nil
	}
	if status >= 500 && textValue(body["errorCode"]) == "" {
		return PushAccepted{}, &DarajaError{Code: strconv.Itoa(status), Message: "Daraja could not confirm whether the prompt started", Ambiguous: true}
	}
	return PushAccepted{}, &DarajaError{Code: textValue(body["errorCode"]), Message: "Daraja rejected the payment request"}
}

func (d *Daraja) Query(ctx context.Context, checkoutID string) (QueryResult, error) {
	if !d.Ready() {
		return QueryResult{}, ErrDarajaNotConfigured
	}
	timestamp := darajaTimestamp(time.Now())
	status, body, err := d.post(ctx, "/mpesa/stkpushquery/v1/query", map[string]any{"BusinessShortCode": d.cfg.Shortcode, "Password": d.password(timestamp), "Timestamp": timestamp, "CheckoutRequestID": checkoutID}, 20*time.Second)
	if err != nil {
		return QueryResult{}, err
	}
	code := textValue(body["ResultCode"])
	if code == "0" {
		return QueryResult{State: "paid", Code: code, Description: textValue(body["ResultDesc"])}, nil
	}
	if code == "" || code == "4999" || code == "500.001.1001" {
		return QueryResult{State: "pending", Code: textValue(body["errorCode"]), Description: textValue(body["errorMessage"])}, nil
	}
	if status >= 500 {
		return QueryResult{State: "pending", Code: code}, nil
	}
	return QueryResult{State: "failed", Code: code, Description: textValue(body["ResultDesc"])}, nil
}

func textValue(value any) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

type STKCallback struct {
	CheckoutRequestID string  `bson:"checkoutRequestId"`
	MerchantRequestID string  `bson:"merchantRequestId"`
	ResultCode        string  `bson:"resultCode"`
	ResultDescription string  `bson:"resultDescription"`
	Amount            float64 `bson:"amount"`
	Phone             string  `bson:"phone"`
	Receipt           string  `bson:"receipt"`
}

func ParseSTKCallback(body []byte) (STKCallback, error) {
	var envelope struct {
		Body struct {
			STK struct {
				CheckoutRequestID string `json:"CheckoutRequestID"`
				MerchantRequestID string `json:"MerchantRequestID"`
				ResultCode        any    `json:"ResultCode"`
				ResultDesc        string `json:"ResultDesc"`
				CallbackMetadata  struct {
					Item []struct {
						Name  string `json:"Name"`
						Value any    `json:"Value"`
					} `json:"Item"`
				} `json:"CallbackMetadata"`
			} `json:"stkCallback"`
		} `json:"Body"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&envelope); err != nil {
		return STKCallback{}, err
	}
	stk := envelope.Body.STK
	if stk.CheckoutRequestID == "" || stk.ResultCode == nil {
		return STKCallback{}, errors.New("missing CheckoutRequestID or ResultCode")
	}
	result := STKCallback{CheckoutRequestID: stk.CheckoutRequestID, MerchantRequestID: stk.MerchantRequestID, ResultCode: textValue(stk.ResultCode), ResultDescription: stk.ResultDesc}
	for _, item := range stk.CallbackMetadata.Item {
		switch item.Name {
		case "Amount":
			amount, _ := strconv.ParseFloat(textValue(item.Value), 64)
			result.Amount = amount
		case "PhoneNumber":
			result.Phone = textValue(item.Value)
		case "MpesaReceiptNumber":
			result.Receipt = textValue(item.Value)
		}
	}
	return result, nil
}
