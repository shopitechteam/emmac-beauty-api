package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
)

// sendError says whether trying again is safe and useful.
type sendError struct {
	message string
	retry   bool
}

func (e *sendError) Error() string { return e.message }

func permanent(format string, args ...any) error {
	return &sendError{message: fmt.Sprintf(format, args...)}
}
func temporary(format string, args ...any) error {
	return &sendError{message: fmt.Sprintf(format, args...), retry: true}
}

// sender delivers one message and returns the provider's id for it.
type sender interface {
	Ready() bool
	Send(ctx context.Context, d Delivery) (string, error)
}

// ── Email ──────────────────────────────────────────────────────────────────

type smtpSender struct{ cfg config.SMTPConfig }

func (s smtpSender) Ready() bool { return s.cfg.Ready() }

func (s smtpSender) Send(ctx context.Context, d Delivery) (string, error) {
	from, err := mail.ParseAddress(s.cfg.From)
	if err != nil {
		return "", permanent("EMAIL_FROM is not a valid address")
	}
	to, err := mail.ParseAddress(d.To)
	if err != nil {
		return "", permanent("Not a valid email address")
	}
	id := d.ID.Hex() + "@" + from.Address[strings.LastIndex(from.Address, "@")+1:]
	message, err := buildEmail(from, to, id, d)
	if err != nil {
		return "", permanent("Could not build the email: %v", err)
	}
	address := net.JoinHostPort(s.cfg.Host, s.cfg.Port)
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return "", temporary("Could not reach the email server")
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	tlsConfig := &tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}
	secure := s.cfg.Port == "465"
	if secure {
		conn = tls.Client(conn, tlsConfig)
	}
	client, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		return "", smtpError(err)
	}
	defer client.Close()
	if !secure {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsConfig); err != nil {
				return "", temporary("The email server's secure connection failed")
			}
		} else if !isLoopback(s.cfg.Host) {
			return "", permanent("The email server does not offer a secure connection")
		}
	}
	if s.cfg.User != "" {
		if err := client.Auth(smtp.PlainAuth("", s.cfg.User, s.cfg.Password, s.cfg.Host)); err != nil {
			return "", temporary("The email server refused the SMTP sign-in")
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return "", smtpError(err)
	}
	if err := client.Rcpt(to.Address); err != nil {
		return "", smtpError(err)
	}
	w, err := client.Data()
	if err != nil {
		return "", smtpError(err)
	}
	if _, err := w.Write(message); err != nil {
		return "", smtpError(err)
	}
	if err := w.Close(); err != nil {
		return "", smtpError(err)
	}
	_ = client.Quit() // Already accepted.
	return id, nil
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

func smtpError(err error) error {
	var reply *textproto.Error
	if errors.As(err, &reply) && reply.Code >= 500 {
		return permanent("The email server refused it: %d %s", reply.Code, reply.Msg)
	}
	return temporary("The email server did not accept it: %v", err)
}

func headerText(value string) string {
	return mime.QEncoding.Encode("utf-8", strings.Join(strings.Fields(value), " "))
}

func buildEmail(from, to *mail.Address, id string, d Delivery) ([]byte, error) {
	var out bytes.Buffer
	parts := multipart.NewWriter(&out)
	fmt.Fprintf(&out, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s>\r\nAuto-Submitted: auto-generated\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%q\r\n\r\n",
		from.String(), to.String(), headerText(d.Subject), time.Now().Format(time.RFC1123Z), id, parts.Boundary())
	for _, part := range []struct{ kind, body string }{{"text/plain", d.Text}, {"text/html", d.HTML}} {
		if part.body == "" {
			continue
		}
		w, err := parts.CreatePart(textproto.MIMEHeader{"Content-Type": {part.kind + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		if err != nil {
			return nil, err
		}
		q := quotedprintable.NewWriter(w)
		if _, err := io.WriteString(q, part.body); err != nil {
			return nil, err
		}
		if err := q.Close(); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), parts.Close()
}

// ── SMS: Africa's Talking ──────────────────────────────────────────────────

type smsSender struct {
	cfg    config.SMSConfig
	client *http.Client
}

func (s smsSender) Ready() bool { return s.cfg.Ready() }

// Send never asks for a retry once the request may have reached Africa's
// Talking: a second copy of a text costs money and annoys the customer. Staff
// can resend it from the admin.
func (s smsSender) Send(ctx context.Context, d Delivery) (string, error) {
	form := url.Values{"username": {s.cfg.Username}, "to": {d.To}, "message": {d.Text}, "bulkSMSMode": {"1"}}
	if s.cfg.SenderID != "" {
		form.Set("from", s.cfg.SenderID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.BaseURL+"/version1/messaging", strings.NewReader(form.Encode()))
	if err != nil {
		return "", permanent("The Africa's Talking address is not valid")
	}
	req.Header.Set("apiKey", s.cfg.APIKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := s.client.Do(req)
	if err != nil {
		var dial *net.OpError
		if errors.As(err, &dial) && dial.Op == "dial" {
			return "", temporary("Could not reach Africa's Talking")
		}
		return "", permanent("No answer from Africa's Talking; the SMS may have been sent")
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return "", permanent("Africa's Talking refused the username or API key")
	case res.StatusCode == http.StatusTooManyRequests:
		return "", temporary("Africa's Talking asked us to slow down")
	case res.StatusCode >= 500:
		return "", permanent("Africa's Talking had an error (%d); the SMS may have been sent", res.StatusCode)
	case res.StatusCode >= 300:
		return "", permanent("Africa's Talking refused the request (%d)", res.StatusCode)
	}
	var out struct {
		Data struct {
			Message    string `json:"Message"`
			Recipients []struct {
				StatusCode int    `json:"statusCode"`
				Status     string `json:"status"`
				MessageID  string `json:"messageId"`
			} `json:"Recipients"`
		} `json:"SMSMessageData"`
	}
	if err != nil || json.Unmarshal(body, &out) != nil {
		return "", permanent("Africa's Talking sent an unreadable answer; the SMS may have been sent")
	}
	if len(out.Data.Recipients) == 0 {
		return "", permanent("Africa's Talking did not send it: %s", out.Data.Message)
	}
	r := out.Data.Recipients[0]
	switch {
	case r.StatusCode >= 100 && r.StatusCode <= 102 || r.StatusCode == 0 && r.Status == "Success":
		return r.MessageID, nil
	case r.StatusCode == 405:
		return "", temporary("Your Africa's Talking balance is too low")
	}
	return "", permanent("Africa's Talking did not send it: %s", r.Status)
}
