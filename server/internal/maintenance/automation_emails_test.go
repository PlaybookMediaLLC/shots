package maintenance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDanteReminder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var message struct {
			From, Subject, HTML, Text string
			Headers                   map[string]string
		}
		if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
			t.Error(err)
			return
		}
		if message.From != "Dante <noreply@usedante.app>" || !strings.Contains(message.Subject, "Acme") {
			t.Errorf("unexpected sender or subject: %q %q", message.From, message.Subject)
		}
		unsubscribe := "https://app.example/api/v1/email/unsubscribe?token=" + AutomationUnsubscribeToken("user", "secret")
		if r.Header.Get("Idempotency-Key") != "automation/claim" || message.Headers["List-Unsubscribe"] != "<"+unsubscribe+">" || message.Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" {
			t.Error("missing idempotency or signed unsubscribe headers")
		}
		for _, part := range []string{message.HTML, message.Text} {
			for _, want := range []string{"Dante", "Acme", "https://app.example/publish/calendar", "https://app.example/settings/notifications", unsubscribe, "Example Street"} {
				if !strings.Contains(part, want) {
					t.Errorf("missing %q", want)
				}
			}
			if strings.Contains(part, "Shots") || strings.Contains(part, "Screenshot Studio") {
				t.Error("old brand in reminder")
			}
		}
		if strings.Contains(message.HTML, "<script>") || !strings.Contains(message.HTML, "&lt;script&gt;") {
			t.Error("unescaped workspace")
		}
		_, _ = w.Write([]byte(`{"id":"receipt"}`))
	}))
	defer server.Close()
	m := Mailer{APIKey: "test", From: "Screenshot Studio <noreply@oppulence.app>", BaseURL: "https://app.example", SigningSecret: "secret", Endpoint: server.URL, PostalAddress: "Example Street"}
	id, rejected, err := m.SendAutomationReminder(context.Background(), "claim", "user", "user@example.test", "Your publishing queue is empty in Acme <script>", "No posts", "/publish/calendar", "Open publishing calendar")
	if err != nil || rejected || id != "receipt" {
		t.Fatalf("delivery: %q %v %v", id, rejected, err)
	}
}

func TestAutomationTemplatesAndCooldown(t *testing.T) {
	s, _ := setup(t)
	exec(t, s.DB, `UPDATE "user" SET "emailVerified" = true WHERE id='user'`)
	exec(t, s.DB, `UPDATE organization SET "createdAt"=now()-interval '8 days', name=CASE id WHEN 'a' THEN 'Northstar' ELSE 'Fieldwork' END`)
	exec(t, s.DB, `INSERT INTO member(id,"userId","organizationId",role,"createdAt") VALUES('ma','user','a','owner',now()),('mb','user','b','owner',now())`)
	exec(t, s.DB, `INSERT INTO channel_connection (id,"organizationId",provider,"externalAccountId","secretReference","createdByUserId","updatedAt",status) VALUES ('conn','a','social','ext','KEY','user',now(),'ACTIVE')`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct{ From, Subject, HTML, Text string }
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
			return
		}
		var path string
		switch msg.Subject {
		case "Your publishing queue is empty in Northstar":
			path = "/publish/calendar"
		case "Connect your first social account in Fieldwork":
			path = "/settings/channels"
		default:
			t.Errorf("unexpected subject %q", msg.Subject)
			return
		}
		if msg.From != "Dante <noreply@usedante.app>" || !strings.Contains(msg.HTML, `href="https://app.example`+path+`"`) || !strings.Contains(msg.Text, "https://app.example"+path) {
			t.Error("wrong sender or action")
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": path})
	}))
	defer server.Close()
	s.Mail = &Mailer{APIKey: "test", From: "Screenshot Studio <noreply@oppulence.app>", BaseURL: "https://app.example", SigningSecret: "secret", Endpoint: server.URL}
	for _, want := range []int{2, 0} {
		if sent, err := s.AutomationReminders(context.Background()); err != nil || sent != want {
			t.Fatalf("sent %d, want %d: %v", sent, want, err)
		}
	}
	expect(t, s.DB, 2, `SELECT count(*) FROM user_automation_email_log WHERE status='SENT' AND (("organizationId"='a' AND "providerReceipt"='/publish/calendar') OR ("organizationId"='b' AND "providerReceipt"='/settings/channels'))`)
}
