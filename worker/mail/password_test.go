package mail

import (
	"context"
	"testing"

	"github.com/cygy-solutions/ginamite/common/queue"
	"github.com/cygy-solutions/ginamite/common/weburl"
)

func TestPasswordNotifications(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		send sender
		key  string
	}{
		{"ForgotPasswordConfirmed", (*Mailer).ForgotPasswordConfirmed, "forgot_password.confirmed"},
		{"ForgotPasswordCancelled", (*Mailer).ForgotPasswordCancelled, "forgot_password.cancelled"},
		{"UpdatePasswordConfirmed", (*Mailer).UpdatePasswordConfirmed, "update_password.confirmed"},
		{"UpdatePasswordCancelled", (*Mailer).UpdatePasswordCancelled, "update_password.cancelled"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			checkNotification(t, tt.send, tt.key, true)
		})
	}
}

func TestPasswordConfirmations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		send            sender
		key             string
		confirm, cancel string
	}{
		{"ForgotPasswordConfirmation", (*Mailer).ForgotPasswordConfirmation, "forgot_password.confirm", weburl.AccountForgotPasswordConfirm, weburl.AccountForgotPasswordCancel},
		{"UpdatePasswordConfirmation", (*Mailer).UpdatePasswordConfirmation, "update_password.confirm", weburl.AccountUpdatePasswordConfirm, weburl.AccountUpdatePasswordCancel},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			checkProcess(t, tt.send, tt.key, tt.confirm, tt.cancel, true)
		})
	}
}

// The address of an account which awaits its confirmation is not valid yet: only the email of the forgot password is sent.
func TestPasswordConfirmations_AwaitsConfirmation(t *testing.T) {
	t.Parallel()

	notValid := func(context.Context, string) (bool, error) { return false, nil }
	tests := []struct {
		name   string
		send   sender
		awaits bool
		want   int
	}{
		{"forgot password", (*Mailer).ForgotPasswordConfirmation, true, 1},
		{"forgot password, address not valid", (*Mailer).ForgotPasswordConfirmation, false, 0},
		{"update of the password", (*Mailer).UpdatePasswordConfirmation, true, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mailer, delivered := stub(t)
			payload := encode(t, queue.MailProcessConfirmation{EmailAddress: address, Locale: "en", AwaitsConfirmation: tt.awaits})
			if err := tt.send(mailer, t.Context(), payload, notValid); err != nil || len(*delivered) != tt.want {
				t.Errorf("error = %v, delivered = %d messages, want %d", err, len(*delivered), tt.want)
			}
		})
	}
}
