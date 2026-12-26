package account

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/cygy-solutions/ginamite/common/ctxkey"

	ctxAuthToken "github.com/cygy-solutions/ginamite/api/context/authtoken"
	ctxLocale "github.com/cygy-solutions/ginamite/api/context/locale"
	"github.com/cygy-solutions/ginamite/api/response"
	"github.com/cygy-solutions/ginamite/api/route/audit"
	"github.com/cygy-solutions/ginamite/api/validator"
	"github.com/cygy-solutions/ginamite/common"
	"github.com/cygy-solutions/ginamite/common/authentication"
	"github.com/cygy-solutions/ginamite/common/localization"
	"github.com/cygy-solutions/ginamite/common/queue"
	"github.com/cygy-solutions/ginamite/common/texts"

	"github.com/gin-gonic/gin"
)

// newTokenValidator returns the validator of the tokens issued by a third-party authentication method: the one of the
// functions of the context if any, the validators of Facebook and Google else. It returns nil for another method.
func newTokenValidator(c *gin.Context, method string) validator.TokenValidator {
	if newValidator := StorageOf(c).NewTokenValidator; newValidator != nil {
		return newValidator(c, method)
	}

	switch method {
	case authentication.MethodFacebook:
		return validator.NewFacebookTokenValidator(ctxkey.Config.Get(c).Facebook.AppID, ctxkey.Config.Get(c).Facebook.AppSecret, ctxkey.Config.Get(c).Facebook.APIVersion, ctxkey.Config.Get(c).Facebook.TimeOut, ctxkey.Config.Get(c).Facebook.RetryCount, ctxkey.Config.Get(c).IsDebugModeEnabled())
	case authentication.MethodGoogle:
		return validator.NewGoogleTokenValidator(ctxkey.Config.Get(c).Google.ClientID, ctxkey.Config.Get(c).Google.APIVersion, ctxkey.Config.Get(c).Google.TimeOut, ctxkey.Config.Get(c).Google.RetryCount, ctxkey.Config.Get(c).IsDebugModeEnabled())
	}

	return nil
}

// keyAction returns the action of the audit log of the validation, or the cancellation, of a process with its key.
func keyAction(process string, validate bool) string {
	if validate {
		return "account." + process + ".validate"
	}

	return "account." + process + ".cancel"
}

// acceptUpdateEmailAddressAction is the action of the audit log of the update of the email address accepted from the
// current address. The one of keyAction is written once the new address is applied.
const acceptUpdateEmailAddressAction = "account." + authentication.ProcessUpdateEmailAddress + ".accept"

// DeletePendingProcesses deletes the pending requests of the user, whatever their type: their links stop working. The
// forgot password one is deleted first: the others are kept if this fails.
func DeletePendingProcesses(c *gin.Context, userID string) error {
	processes := StorageOf(c).Processes
	if processes == nil {
		return errNoProcesses
	}

	if err := processes.DeleteForgotPasswordProcessByUserID(c, userID); err != nil {
		return err
	}

	return processes.DeleteUpdateProcessesByUserID(c, userID)
}

func validateOrCancelUpdateProperty(c *gin.Context, property string, validate bool) {
	// Check the type of the process.
	isEmailAddressProcess := property == authentication.ProcessUpdateEmailAddress
	isPasswordProcess := property == authentication.ProcessUpdatePassword
	isValidateEmailAddressProcess := property == authentication.ProcessVerifyEmailAddress
	isDeleteAccountProcess := property == authentication.ProcessDeleteAccount
	isDisableAccountProcess := property == authentication.ProcessDisableAccount

	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	// Here is a local function that returns an error. This route does only return a single error.
	sendError := func(err error) {
		if err != nil {
			c.Error(err)
		}

		var message, reason, recovery string
		if validate {
			if isEmailAddressProcess {
				message = t("error.update_email_address.validate.message")
			} else if isPasswordProcess {
				message = t("error.update_password.validate.message")
			} else if isValidateEmailAddressProcess {
				message = t("error.validate_email_address.message")
			} else if isDeleteAccountProcess {
				message = t("error.delete_account.validate.message")
			} else if isDisableAccountProcess {
				message = t("error.disable_account.validate.message")
			}
		} else {
			if isEmailAddressProcess {
				message = t("error.update_email_address.cancel.message")
			} else if isPasswordProcess {
				message = t("error.update_password.cancel.message")
			} else if isDeleteAccountProcess {
				message = t("error.delete_account.cancel.message")
			} else if isDisableAccountProcess {
				message = t("error.disable_account.cancel.message")
			}
		}

		if isEmailAddressProcess {
			reason = t("error.update_email_address.validate_or_cancel.reason")
			recovery = t("error.update_email_address.validate_or_cancel.recovery")
		} else if isPasswordProcess {
			reason = t("error.update_password.validate_or_cancel.reason")
			recovery = t("error.update_password.validate_or_cancel.recovery")
		} else if isValidateEmailAddressProcess {
			reason = t("error.validate_email_address.reason")
			recovery = t("error.validate_email_address.recovery")
		} else if isDeleteAccountProcess {
			reason = t("error.delete_account.validate_or_cancel.reason")
			recovery = t("error.delete_account.validate_or_cancel.recovery")
		} else if isDisableAccountProcess {
			reason = t("error.disable_account.validate_or_cancel.reason")
			recovery = t("error.disable_account.validate_or_cancel.recovery")
		}

		response.InvalidRequestParameterWithDetails(c, message, reason, recovery)
	}

	// Do not continue if the process if unknown!
	if !isEmailAddressProcess && !isPasswordProcess && !isValidateEmailAddressProcess && !isDeleteAccountProcess && !isDisableAccountProcess {
		sendError(errors.New("wrong process '" + property + "'"))
		return
	}

	// ID and key are mandatory.
	processID := c.Param("id")
	key := c.Param("key")
	if len(processID) == 0 || len(key) == 0 {
		sendError(errors.New("the process ID or the key is missing"))
		return
	}

	if StorageOf(c).Accounts == nil || StorageOf(c).Processes == nil {
		sendError(errors.New("the storages of the accounts and of the processes must be defined"))
		return
	}

	// The other sessions of the account end once the new password is set.
	if isPasswordProcess && validate && StorageOf(c).Tokens == nil {
		sendError(errNoTokens)
		return
	}

	// Verify the process.
	process, err := StorageOf(c).Processes.VerifyProcess(c, processID, key)
	if err != nil {
		sendError(err)
		return
	}
	userID, value := process.UserID, process.Value

	// The link sent to a new email address and the one validating the current address have the same route.
	isApplyEmailAddressProcess := isValidateEmailAddressProcess && process.Type == authentication.ProcessApplyEmailAddress

	// The key of an update of the email address already accepted still cancels it.
	isCancelEmailAddressProcess := isEmailAddressProcess && !validate && process.Type == authentication.ProcessCancelEmailAddress

	// A key is only valid for the type of its process.
	if process.Type != property && !isApplyEmailAddressProcess && !isCancelEmailAddressProcess {
		sendError(errors.New("the process is not of the type '" + property + "'"))
		return
	}

	user, err := StorageOf(c).Accounts.GetUserDetailsByID(c, userID)
	if err != nil {
		sendError(err)
		return
	}

	// The process applying the new email address, started by the link sent to the current one.
	var applyProcessID, applyProcessKey string

	// Another account may have taken the new address since the request: it is refused and the update deleted.
	refuseUsedEmailAddress := func() (bool, error) {
		exists, err := StorageOf(c).Accounts.DoesAccountWithEmailAddressExist(c, value)
		if err != nil || !exists {
			return false, err
		}
		if err := StorageOf(c).Processes.DeleteUpdateEmailAddressProcessesByUserID(c, userID); err != nil {
			c.Error(err)
		}
		sendEmailAddressUsedError(c, "error.update_email_address.validate.message")

		return true, nil
	}

	// Now update the password/email address.
	if validate {
		if isEmailAddressProcess || isApplyEmailAddressProcess {
			// The update applies to the address the account had at the request.
			if process.FormerValue != user.EmailAddress {
				sendError(errors.New("the process is not the one of the current email address"))
				return
			}

			refused, err := refuseUsedEmailAddress()
			if err != nil {
				sendError(err)
				return
			}
			if refused {
				return
			}
		}

		if isEmailAddressProcess {
			// The account keeps its current address until the link sent to the new one is opened.
			applyProcessID, applyProcessKey, err = StorageOf(c).Processes.AcceptUpdateEmailAddressProcess(c, processID)
			if err != nil {
				sendError(err)
				return
			}
			sendMailToNewEmailAddress(c, user, value, applyProcessID, applyProcessKey)
		} else if isApplyEmailAddressProcess {
			// The new address deletes every pending request of the account, this one included. It is not applied if this
			// fails.
			if err := DeletePendingProcesses(c, userID); err != nil {
				sendError(err)
				return
			}
			if err := StorageOf(c).Accounts.UpdateUserEmailAddress(c, userID, user.EmailAddress, value); err != nil {
				// The storage refuses an address taken since the check above: the answer is the same.
				if refused, checkErr := refuseUsedEmailAddress(); checkErr == nil && refused {
					return
				}
				sendError(err)
				return
			}
		} else if isPasswordProcess {
			if err := StorageOf(c).Accounts.UpdateUserPassword(c, userID, value, true); err != nil {
				sendError(err)
				return
			}

			// The password is saved, whatever comes next.
			audit.ByKey(c, keyAction(property, true), audit.User(userID), nil)
			ctxkey.Queue.Get(c).SendMail(queue.MessageMailUpdatePasswordConfirmed, queue.MailUpdatePasswordConfirmed{
				EmailAddress: user.EmailAddress,
				Username:     user.Username,
				Locale:       user.Locale,
			})

			// The new password ends the other sessions of the account, then deletes its pending requests, this one included.
			// The process is kept if one fails, so the same link can be tried again.
			if err := EndSessions(c, userID, ctxAuthToken.GetIDOfUser(c, userID)); err != nil {
				sendError(err)
				return
			}
			if err := DeletePendingProcesses(c, userID); err != nil {
				sendError(err)
				return
			}
		} else if isValidateEmailAddressProcess {
			// The link confirms only the address it was sent to.
			if value != user.EmailAddress {
				sendError(errors.New("the process is not the one of the current email address"))
				return
			}
			if err := StorageOf(c).Accounts.UserEmailAddressIsVerified(c, userID, value); err != nil {
				sendError(err)
				return
			}
		} else if isDeleteAccountProcess {
			if err := StorageOf(c).Accounts.DeleteUserByID(c, userID); err != nil {
				sendError(err)
				return
			}

			// The task is sent even if this fails: the worker ends the sessions left.
			if err := EndSessions(c, userID, ""); err != nil {
				c.Error(err)
			}
			ctxkey.Queue.Get(c).DeleteUser(queue.TaskDeleteUser{
				UserID: userID,
			})
		} else if isDisableAccountProcess {
			if _, err := StorageOf(c).Accounts.DisableUserByID(c, userID); err != nil {
				sendError(err)
				return
			}

			// The task is sent even if this fails: the worker ends the sessions left.
			if err := EndSessions(c, userID, ""); err != nil {
				c.Error(err)
			}
			ctxkey.Queue.Get(c).DisableUser(queue.TaskDisableUser{
				UserID: userID,
			})
		}
	}

	// Now delete the process. The one of an update accepted still cancels it, the one of an update applied or of a new
	// password is deleted.
	if isEmailAddressProcess || isApplyEmailAddressProcess {
		if !validate {
			err = StorageOf(c).Processes.DeleteUpdateEmailAddressProcessesByUserID(c, userID)
		}
	} else if !isPasswordProcess || !validate {
		err = StorageOf(c).Processes.DeleteProcessByID(c, processID)
	}
	if err != nil && !validate {
		sendError(err)
		return
	}

	// The value of a password process is the password: only the new email address is recorded. The line of a new password
	// is already written.
	action := keyAction(property, validate)
	var values map[string]any
	if validate && isEmailAddressProcess {
		action = acceptUpdateEmailAddressAction
		values = map[string]any{"email_address": value}
	} else if isApplyEmailAddressProcess {
		action = keyAction(authentication.ProcessUpdateEmailAddress, true)
		values = map[string]any{"email_address": value}
	}
	if !isPasswordProcess || !validate {
		audit.ByKey(c, action, audit.User(userID), values)
	}

	// Send mail
	if validate {
		if isEmailAddressProcess {
			// The current email address is told that a link was sent to the new one.
			ctxkey.Queue.Get(c).SendMail(queue.MessageMailUpdateEmailAddressAccepted, queue.MailUpdateEmailAddressAccepted{
				EmailAddress: user.EmailAddress,
				Username:     user.Username,
				Locale:       user.Locale,
			})
			sendLinkSentToNewEmailAddress(c, applyProcessID, applyProcessKey)
		} else if isApplyEmailAddressProcess {
			// The confirmation mail is sent to the previous email address, if it was valid.
			if user.IsEmailValid {
				ctxkey.Queue.Get(c).SendMail(queue.MessageMailUpdateEmailAddressConfirmed, queue.MailUpdateEmailAddressConfirmed{
					EmailAddress: user.EmailAddress,
					Username:     user.Username,
					Locale:       user.Locale,
				})
			}

			response.OkWithStatus(c, t("status.update_email_address.confirmed"))
		} else if isPasswordProcess {
			response.OkWithStatus(c, t("status.update_password.confirmed"))
		} else if isValidateEmailAddressProcess {
			response.OkWithStatus(c, t("status.validate_email_address.confirmed"))
		} else if isDeleteAccountProcess {
			ctxkey.Queue.Get(c).SendMail(queue.MessageMailDeleteAccountConfirmed, queue.MailDeleteAccountConfirmed{
				EmailAddress: user.EmailAddress,
				Username:     user.Username,
				Locale:       user.Locale,
			})
			response.OkWithStatus(c, t("status.delete_account.confirmed"))
		} else if isDisableAccountProcess {
			ctxkey.Queue.Get(c).SendMail(queue.MessageMailDisableAccountConfirmed, queue.MailDisableAccountConfirmed{
				EmailAddress: user.EmailAddress,
				Username:     user.Username,
				Locale:       user.Locale,
			})
			response.OkWithStatus(c, t("status.disable_account.confirmed"))
		}
	} else {
		if isEmailAddressProcess {
			ctxkey.Queue.Get(c).SendMail(queue.MessageMailUpdateEmailAddressCancelled, queue.MailUpdateEmailAddressCancelled{
				EmailAddress: user.EmailAddress,
				Username:     user.Username,
				Locale:       user.Locale,
			})
			response.OkWithStatus(c, t("status.update_email_address.cancelled"))
		} else if isPasswordProcess {
			ctxkey.Queue.Get(c).SendMail(queue.MessageMailUpdatePasswordCancelled, queue.MailUpdatePasswordCancelled{
				EmailAddress: user.EmailAddress,
				Username:     user.Username,
				Locale:       user.Locale,
			})
			response.OkWithStatus(c, t("status.update_password.cancelled"))
		} else if isDeleteAccountProcess {
			ctxkey.Queue.Get(c).SendMail(queue.MessageMailDeleteAccountCancelled, queue.MailDeleteAccountCancelled{
				EmailAddress: user.EmailAddress,
				Username:     user.Username,
				Locale:       user.Locale,
			})
			response.OkWithStatus(c, t("status.delete_account.cancelled"))
		} else if isDisableAccountProcess {
			ctxkey.Queue.Get(c).SendMail(queue.MessageMailDisableAccountCancelled, queue.MailDisableAccountCancelled{
				EmailAddress: user.EmailAddress,
				Username:     user.Username,
				Locale:       user.Locale,
			})
			response.OkWithStatus(c, t("status.disable_account.cancelled"))
		}
	}
}

// passwordHashError answers the error of a password hash which could not be computed: 503 if the server is busy, 500
// otherwise.
func passwordHashError(c *gin.Context, err error) {
	c.Error(err)
	if errors.Is(err, authentication.ErrBusy) {
		response.ServiceUnavailable(c)
		return
	}
	response.InternalServerError(c)
}

func validatePassword(c *gin.Context, password, messageKey string) bool {
	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	message := t(messageKey)

	// Password is mandatory.
	if len(password) == 0 {
		response.NotFoundParameterValue(c, "password",
			message,
			t("error.login.password.not_found.reason"),
			t("error.login.password.not_found.recovery"),
		)
		return false
	}

	var reason, recovery string

	// Password must contain at least X characters.
	if utf8.RuneCountInString(password) < authentication.MinimumCharactersForPassword {
		reason = t("error.password.minimum_characters.reason", localization.H{"Count": authentication.MinimumCharactersForPassword})
		recovery = t("error.password.minimum_characters.recovery", localization.H{"Count": authentication.MinimumCharactersForPassword})
	}

	// Password must contain at least 1 lowercase character.
	if !strings.ContainsAny(password, "abcdefghijklmnopqrstuvwxyz") {
		reason = t("error.password.missing_lowercase_character.reason")
		recovery = t("error.password.missing_lowercase_character.recovery")
	}

	// Password must contain at least 1 uppercase character.
	if !strings.ContainsAny(password, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		reason = t("error.password.missing_uppercase_character.reason")
		recovery = t("error.password.missing_uppercase_character.recovery")
	}

	// Password must contain at least 1 numeric character.
	if !strings.ContainsAny(password, "0123456789") {
		reason = t("error.password.missing_numeric_character.reason")
		recovery = t("error.password.missing_numeric_character.recovery")
	}

	if len(reason) > 0 {
		response.InvalidParameterValue(c, "password", message, reason, recovery)
		return false
	}

	return true
}

func validateEmailAddress(c *gin.Context, emailAddress, messageKey string) bool {
	locale := ctxLocale.Get(c)
	t := ctxkey.Localization.Get(c).Translate(locale)

	message := t(messageKey)

	// Email address is mandatory.
	if len(emailAddress) == 0 {
		response.NotFoundParameterValue(c, "email_address",
			message,
			t("error.registration.email.not_found.reason"),
			t("error.registration.email.not_found.recovery"),
		)
		return false
	}

	// Email address must be valid.
	if !texts.IsEmailAddress(emailAddress) {
		response.InvalidParameterValue(c, "email_address",
			message,
			t("error.registration.email.invalid.reason"),
			t("error.registration.email.invalid.recovery"),
		)
		return false
	}

	// Email address must not exceed a max length.
	if utf8.RuneCountInString(emailAddress) > common.EmailAddressMaxLength {
		response.TooLongParameterValue(c, locale, "email_address", messageKey, common.EmailAddressMaxLength)
		return false
	}

	return true
}
