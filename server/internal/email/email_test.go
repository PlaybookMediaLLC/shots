package email

import "testing"

func TestSender(t *testing.T) {
	for _, value := range []string{"", "Screenshot Studio <noreply@oppulence.app>", "noreply@playbookmedia.io", "NOREPLY@USEDANTE.APP"} {
		if got := Sender(value); got != "Dante <noreply@usedante.app>" {
			t.Errorf("Sender(%q) = %q", value, got)
		}
	}
	for _, value := range []string{"Studio <sender@example.org>", "hello@oppulence.app", "invalid"} {
		if got := Sender(value); got != value {
			t.Errorf("unexpected override of %q", value)
		}
	}
}
