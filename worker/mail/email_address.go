package mail

import (
	"context"

	"github.com/cygy-solutions/ginamite/common/weburl"
)

var (
	updateEmailAddress      = process{"update_email_address.confirm", weburl.AccountUpdateEmailAddressConfirm, weburl.AccountUpdateEmailAddressCancel}
	validateNewEmailAddress = process{key: "validate_new_email_address", confirm: weburl.AccountValidateNewEmailAddress}
)

// UpdateEmailAddressConfirmation sends an email asking to confirm, or to cancel, the update of the email address.
func (m *Mailer) UpdateEmailAddressConfirmation(ctx context.Context, payload []byte, isEmailAddressValid IsEmailAddressValidFunc) error {
	return m.sendProcess(ctx, payload, updateEmailAddress, isEmailAddressValid)
}

// UpdateEmailAddressAccepted sends an email to the current email address to notify that a link was sent to the new one.
func (m *Mailer) UpdateEmailAddressAccepted(ctx context.Context, payload []byte, isEmailAddressValid IsEmailAddressValidFunc) error {
	return m.sendNotification(ctx, payload, "update_email_address.accepted", isEmailAddressValid)
}

// UpdateEmailAddressConfirmed sends an email to the former email address to notify its update is confirmed.
// The check of the email address is ignored: no account has the former address anymore. The API only asks for this email
// if the address was valid.
func (m *Mailer) UpdateEmailAddressConfirmed(ctx context.Context, payload []byte, _ IsEmailAddressValidFunc) error {
	return m.sendNotification(ctx, payload, "update_email_address.confirmed", alwaysValid)
}

// UpdateEmailAddressCancelled sends an email to notify the update of the email address is cancelled.
func (m *Mailer) UpdateEmailAddressCancelled(ctx context.Context, payload []byte, isEmailAddressValid IsEmailAddressValidFunc) error {
	return m.sendNotification(ctx, payload, "update_email_address.cancelled", isEmailAddressValid)
}

// ValidateNewEmailAddress sends an email asking to validate the new email address.
// The check of the email address is ignored: the new address is not valid until this email is confirmed.
func (m *Mailer) ValidateNewEmailAddress(ctx context.Context, payload []byte, _ IsEmailAddressValidFunc) error {
	return m.sendProcess(ctx, payload, validateNewEmailAddress, alwaysValid)
}
