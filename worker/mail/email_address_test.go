package mail

import (
	"testing"

	"github.com/cygy-solutions/ginamite/common/weburl"
)

func TestUpdateEmailAddressConfirmation(t *testing.T) {
	t.Parallel()

	checkProcess(t, (*Mailer).UpdateEmailAddressConfirmation, "update_email_address.confirm", weburl.AccountUpdateEmailAddressConfirm, weburl.AccountUpdateEmailAddressCancel, true)
}

func TestUpdateEmailAddressAccepted(t *testing.T) {
	t.Parallel()

	checkNotification(t, (*Mailer).UpdateEmailAddressAccepted, "update_email_address.accepted", true)
}

// No account has the former email address anymore when the email is sent: the check is ignored.
func TestUpdateEmailAddressConfirmed(t *testing.T) {
	t.Parallel()

	checkNotification(t, (*Mailer).UpdateEmailAddressConfirmed, "update_email_address.confirmed", false)
}

func TestUpdateEmailAddressCancelled(t *testing.T) {
	t.Parallel()

	checkNotification(t, (*Mailer).UpdateEmailAddressCancelled, "update_email_address.cancelled", true)
}

// The new email address is not valid yet when the email is sent: the check is ignored (issue 95).
func TestValidateNewEmailAddress(t *testing.T) {
	t.Parallel()

	checkProcess(t, (*Mailer).ValidateNewEmailAddress, "validate_new_email_address", weburl.AccountValidateNewEmailAddress, "", false)
}
