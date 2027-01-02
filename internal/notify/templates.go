package notify

import (
	"bytes"
	"html/template"
	"strings"
)

var emailTemplate = template.Must(template.New("email").Parse(`<!doctype html>
<html lang="en"><body style="margin:0;background:#fbefed;padding:24px 12px;font-family:Arial,Helvetica,sans-serif;color:#3f2a2c">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:520px;background:#ffffff;border:1px solid #e9dcda;border-radius:14px">
<tr><td style="padding:22px 28px;border-bottom:1px solid #e9dcda;font-family:Georgia,serif;font-size:24px;font-weight:bold;color:#6b263e">emmac.</td></tr>
<tr><td style="padding:28px">
<h1 style="margin:0 0 14px;font-family:Georgia,serif;font-size:24px;line-height:1.3;color:#6b263e">{{.Title}}</h1>
<p style="margin:0 0 10px;font-size:15px;line-height:1.6">Hello{{if .Name}} {{.Name}}{{end}},</p>
<p style="margin:0 0 22px;font-size:15px;line-height:1.6">{{.Body}}</p>
{{if .Image}}<img src="{{.Image}}" alt="" width="160" style="display:block;max-width:160px;height:auto;margin:0 0 22px;border-radius:10px">{{end}}
<a href="{{.URL}}" style="display:inline-block;background:#6b263e;color:#ffffff;text-decoration:none;font-size:15px;font-weight:bold;padding:13px 24px;border-radius:9px">{{.Action}}</a>
</td></tr>
<tr><td style="padding:18px 28px;border-top:1px solid #e9dcda;font-size:12px;line-height:1.6;color:#78666a">Emmac Beauty, Mairo Inya, Nyahururu. <a href="{{.Settings}}" style="color:#6b263e">Choose which messages you get</a>.</td></tr>
</table></td></tr></table></body></html>`))

const settingsPath = "/account?tab=notifications"

func (e *Engine) emailBody(n notice, name string) (text, html string) {
	link, settings := e.cfg.StorefrontURL+n.Href, e.cfg.StorefrontURL+settingsPath
	hello := "Hello"
	if name != "" {
		hello += " " + name
	}
	text = hello + ",\n\n" + n.Body + "\n\n" + n.Action + ": " + link + "\n\nEmmac Beauty, Mairo Inya, Nyahururu\nChoose which messages you get: " + settings + "\n"
	var out bytes.Buffer
	if err := emailTemplate.Execute(&out, map[string]string{"Title": n.Title, "Name": name, "Body": n.Body, "Image": n.ImageURL, "URL": link, "Action": n.Action, "Settings": settings}); err != nil {
		return text, ""
	}
	return text, out.String()
}

// plainSMS keeps a text in the basic SMS alphabet. One character outside it,
// such as a curly quote, more than halves how much fits in each paid part.
var plainSMS = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`, "–", "-", "—", "-", "…", "...", "·", "-", "é", "e", "è", "e", "ê", "e", "á", "a", "à", "a", "â", "a", "ó", "o", "ô", "o", "ö", "o", "ü", "u", "ú", "u", "í", "i", "ñ", "n", "ç", "c", "\u00a0", " ")

func (e *Engine) smsBody(n notice) string {
	text := plainSMS.Replace("Emmac Beauty: " + n.SMS + " " + e.cfg.StorefrontURL + n.Href)
	return strings.Map(func(r rune) rune {
		if r == '\n' || r >= 32 && r < 127 && r != '`' {
			return r
		}
		return -1
	}, text)
}
