package delivery

import (
	"context"
	"fmt"
	"log/slog"
	"net/smtp"
	"strings"
)

// EmailSender sends notification and alert emails.
type EmailSender interface {
	Send(ctx context.Context, to []string, subject, textBody string) error
}

// SMTPMailer sends email over standard SMTP (compatible with AWS SES SMTP, Stalwart, Postmark, Mailpit).
type SMTPMailer struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
}

func (m *SMTPMailer) Send(_ context.Context, to []string, subject, textBody string) error {
	if len(to) == 0 {
		return nil
	}
	if m.Host == "" {
		slog.Warn("SMTP_HOST not configured; skipping outbound email", "to", to, "subject", subject)
		return nil
	}

	addr := fmt.Sprintf("%s:%d", m.Host, m.Port)
	var auth smtp.Auth
	if m.Username != "" {
		auth = smtp.PlainAuth("", m.Username, m.Password, m.Host)
	}

	msg := strings.Join([]string{
		"From: " + m.From,
		"To: " + strings.Join(to, ", "),
		"Subject: " + subject,
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"",
		textBody,
	}, "\r\n")

	return smtp.SendMail(addr, auth, m.From, to, []byte(msg))
}
