package service

import (
	"errors"
	"testing"
)

func TestMpesaResultMessage(t *testing.T) {
	cases := map[string]string{
		"1032":  "You cancelled the M-Pesa prompt.",
		" 2001": "The M-Pesa PIN entered was incorrect.",
		"1":     "Your M-Pesa balance was not enough for this payment.",
		"4242":  "M-Pesa could not complete this payment.",
	}
	for code, want := range cases {
		if got := MpesaResultMessage(code); got != want {
			t.Errorf("MpesaResultMessage(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestPushFailureMessage(t *testing.T) {
	if got := PushFailureMessage(&DarajaError{Code: "AUTH"}); got != "M-Pesa is unavailable right now. Please try again in a few minutes." {
		t.Errorf("auth failure: %q", got)
	}
	if got := PushFailureMessage(errors.New("boom")); got != "M-Pesa could not send a payment prompt to this number. Check the number and try again." {
		t.Errorf("generic failure: %q", got)
	}
}

func TestKES(t *testing.T) {
	for amount, want := range map[int]string{0: "KSh 0", 950: "KSh 950", 1500: "KSh 1,500", 1234567: "KSh 1,234,567"} {
		if got := KES(amount); got != want {
			t.Errorf("KES(%d) = %q, want %q", amount, got, want)
		}
	}
}
