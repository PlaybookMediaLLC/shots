// Package email renders Dante messages without network access or a web runtime.
// Delivery, unsubscribe signatures and retry policy stay with the caller.
package email

import (
	_ "embed"
	"html/template"
	"net/mail"
	"strings"
)

const DefaultSender = "Dante <noreply@usedante.app>"

// Sender migrates the product mailboxes even when an older deployment still
// sets AUTH_EMAIL_FROM. Leave self-hosted addresses to the transport validator.
func Sender(configured string) string {
	configured = strings.TrimSpace(configured)
	if configured == "" {
		return DefaultSender
	}
	if addr, err := mail.ParseAddress(configured); err == nil {
		switch strings.ToLower(addr.Address) {
		case "noreply@oppulence.app", "noreply@playbookmedia.io", "noreply@usedante.app":
			return DefaultSender
		}
	}
	return configured
}

//go:embed layout.html
var source string

var layout = template.Must(template.New("email").Parse(source))

type Post struct {
	Account, Status, URL, Failure string
}

// Message contains plain values only. html/template escapes them in context.
type Message struct {
	Category, Title, Intro                   string
	Paragraphs                               []string
	Posts                                    []Post
	Action, URL                              string
	ShowURL                                  bool
	Footer, Preferences, Unsubscribe, Postal string
}

func (m Message) HTML() (string, error) {
	var b strings.Builder
	if err := layout.Execute(&b, m); err != nil {
		return "", err
	}
	return b.String(), nil
}
