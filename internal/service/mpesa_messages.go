package service

import (
	"errors"
	"strconv"
	"strings"
)

// MpesaResultMessage explains a Daraja STK result code to the buyer. Raw
// provider text is kept separately for staff; it is not written for buyers.
func MpesaResultMessage(code string) string {
	switch strings.TrimSpace(code) {
	case "1032":
		return "You cancelled the M-Pesa prompt."
	case "1037":
		return "The M-Pesa prompt timed out. Your phone could not be reached or the PIN was not entered in time."
	case "1019":
		return "The M-Pesa prompt expired before it was completed."
	case "2001":
		return "The M-Pesa PIN entered was incorrect."
	case "1":
		return "Your M-Pesa balance was not enough for this payment."
	case "1001":
		return "Another M-Pesa payment was in progress on your phone. Wait a moment and try again."
	case "1025", "9999":
		return "M-Pesa could not send the prompt to your phone."
	default:
		return "M-Pesa could not complete this payment."
	}
}

// PushFailureMessage explains why an STK push was refused before any prompt
// reached the buyer's phone.
func PushFailureMessage(err error) string {
	var gateway *DarajaError
	if errors.As(err, &gateway) {
		switch gateway.Code {
		case "AMOUNT":
			return "This order total is too small for M-Pesa."
		case "AUTH":
			return "M-Pesa is unavailable right now. Please try again in a few minutes."
		}
	}
	return "M-Pesa could not send a payment prompt to this number. Check the number and try again."
}

// KES formats a whole-shilling amount the way the storefront shows prices.
func KES(amount int) string {
	digits := strconv.Itoa(amount)
	if amount < 0 {
		digits = digits[1:]
	}
	var out strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(r)
	}
	if amount < 0 {
		return "KSh -" + out.String()
	}
	return "KSh " + out.String()
}
