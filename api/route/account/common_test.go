package account

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/common"
	"github.com/cygy-solutions/ginamite/common/authentication"

	"github.com/gin-gonic/gin"
)

// processStubs configures the functions used by validateOrCancelUpdateProperty.
type processStubs struct {
	verifyErr, userErr, updateErr, deleteProcessErr error
	missing                                         string // name of the function to leave undefined.
	processType                                     string // type of the process of the key.
}

func (p processStubs) install() {
	testProcesses.VerifyProcessFn = func(context.Context, string, string) (authentication.Process, error) {
		process := authentication.Process{UserID: testUserID, Type: p.processType, Value: "value"}
		switch p.processType {
		case authentication.ProcessVerifyEmailAddress:
			process.Value = testUser.EmailAddress
		case authentication.ProcessUpdateEmailAddress, authentication.ProcessApplyEmailAddress, authentication.ProcessCancelEmailAddress:
			process.FormerValue = testUser.EmailAddress
		}

		return process, p.verifyErr
	}
	testAccounts.GetUserDetailsByIDFn = func(context.Context, string) (authentication.User, error) { return testUser, p.userErr }
	testProcesses.DeleteProcessByIDFn = func(context.Context, string) error { return p.deleteProcessErr }
	testAccounts.UpdateUserEmailAddressFn = func(context.Context, string, string, string) error { return p.updateErr }
	testAccounts.UpdateUserPasswordFn = func(context.Context, string, string, bool) error { return p.updateErr }
	testAccounts.UserEmailAddressIsVerifiedFn = func(context.Context, string, string) error { return p.updateErr }
	testAccounts.DeleteUserByIDFn = func(context.Context, string) error { return p.updateErr }
	testAccounts.DisableUserByIDFn = func(context.Context, string) (authentication.User, error) { return testUser, p.updateErr }
	testProcesses.AcceptUpdateEmailAddressProcessFn = func(context.Context, string) (string, string, error) { return "id", "key", p.updateErr }
	testProcesses.DeleteUpdateEmailAddressProcessesFn = func(context.Context, string) error { return p.deleteProcessErr }

	switch p.missing {
	case "Accounts":
		withoutAccounts()
	case "Processes":
		withoutProcesses()
	}
}

//nolint:paralleltest // changes account.testConfig, through account.setup
func TestValidateOrCancelUpdateProperty(t *testing.T) {
	properties := []string{
		authentication.ProcessUpdateEmailAddress,
		authentication.ProcessUpdatePassword,
		authentication.ProcessVerifyEmailAddress,
		authentication.ProcessDeleteAccount,
		authentication.ProcessDisableAccount,
	}
	params := gin.Params{{Key: "id", Value: "process"}, {Key: "key", Value: "secret"}}

	tests := []struct {
		name     string
		validate bool
		stubs    processStubs
		params   gin.Params
		want     int
	}{
		{"validate success", true, processStubs{}, params, http.StatusOK},
		{"validate missing key", true, processStubs{}, params[:1], http.StatusBadRequest},
		{"validate missing process", true, processStubs{}, nil, http.StatusBadRequest},
		{"validate without the accounts", true, processStubs{missing: "Accounts"}, params, http.StatusBadRequest},
		{"validate without the processes", true, processStubs{missing: "Processes"}, params, http.StatusBadRequest},
		{"validate verify error", true, processStubs{verifyErr: errBoom}, params, http.StatusBadRequest},
		{"validate user error", true, processStubs{userErr: errBoom}, params, http.StatusBadRequest},
		{"validate update error", true, processStubs{updateErr: errBoom}, params, http.StatusBadRequest},
		{"validate ignores process deletion error", true, processStubs{deleteProcessErr: errBoom}, params, http.StatusOK},
		{"cancel success", false, processStubs{}, params, http.StatusOK},
		{"cancel without the accounts", false, processStubs{missing: "Accounts"}, params, http.StatusBadRequest},
		{"cancel verify error", false, processStubs{verifyErr: errBoom}, params, http.StatusBadRequest},
		{"cancel process deletion error", false, processStubs{deleteProcessErr: errBoom}, params, http.StatusBadRequest},
	}
	for _, property := range properties {
		for _, tt := range tests {
			// A new password deletes its process with the others, see TestLinks_Sessions for their errors.
			if property == authentication.ProcessUpdatePassword && tt.validate && tt.stubs.deleteProcessErr != nil {
				continue
			}
			t.Run(property+"/"+tt.name, func(t *testing.T) {
				setup(t)
				tt.stubs.processType = property
				tt.stubs.install()

				c, recorder := newContext(tt.params)
				validateOrCancelUpdateProperty(c, property, tt.validate)
				c.Writer.WriteHeaderNow()

				if recorder.Code != tt.want {
					t.Errorf("status = %d, want %d", recorder.Code, tt.want)
				}
			})
		}
	}
}

// The key of a process is refused by the routes of the other types, and changes nothing.
//
//nolint:paralleltest // changes account.testConfig, through account.setup
func TestValidateOrCancelUpdateProperty_TypeOfTheProcess(t *testing.T) {
	types := []string{
		authentication.ProcessUpdateEmailAddress,
		authentication.ProcessApplyEmailAddress,
		authentication.ProcessCancelEmailAddress,
		authentication.ProcessUpdatePassword,
		authentication.ProcessVerifyEmailAddress,
		authentication.ProcessDeleteAccount,
		authentication.ProcessDisableAccount,
	}
	params := gin.Params{{Key: "id", Value: "process"}, {Key: "key", Value: "secret"}}

	for _, property := range types {
		// These types have no route of their own: the new email address is applied by the route validating an address, and
		// an update accepted is cancelled by the route of the update.
		if property == authentication.ProcessApplyEmailAddress || property == authentication.ProcessCancelEmailAddress {
			continue
		}
		for _, processType := range types {
			for _, validate := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%s/%v", property, processType, validate), func(t *testing.T) {
					setup(t)
					processStubs{processType: processType}.install()
					deleted := false
					deleteProcess := func(context.Context, string) error { deleted = true; return nil }
					testProcesses.DeleteProcessByIDFn = deleteProcess
					testProcesses.DeleteUpdateEmailAddressProcessesFn = deleteProcess
					testProcesses.DeleteUpdateProcessesByUserIDFn = deleteProcess

					c, recorder := newContext(params)
					validateOrCancelUpdateProperty(c, property, validate)
					c.Writer.WriteHeaderNow()

					want := http.StatusBadRequest
					if processType == property || (property == authentication.ProcessVerifyEmailAddress && processType == authentication.ProcessApplyEmailAddress) ||
						(property == authentication.ProcessUpdateEmailAddress && processType == authentication.ProcessCancelEmailAddress && !validate) {
						want = http.StatusOK
					}
					// The process of an update accepted is kept, to cancel it.
					wantDeleted := want == http.StatusOK && (property != authentication.ProcessUpdateEmailAddress || !validate)
					if recorder.Code != want || deleted != wantDeleted {
						t.Errorf("status = %d, process deleted = %v, want %d and %v", recorder.Code, deleted, want, wantDeleted)
					}
				})
			}
		}
	}
}

//nolint:paralleltest // changes account.testStorage, through account.newContext
func TestDeletePendingProcesses_WithoutStorage(t *testing.T) {
	setup(t)
	withoutProcesses()

	c, _ := newContext(nil)
	if err := DeletePendingProcesses(c, testUserID); !errors.Is(err, errNoProcesses) {
		t.Errorf("DeletePendingProcesses() = %v, want %v", err, errNoProcesses)
	}
}

//nolint:paralleltest // changes account.testConfig, through account.setup
func TestValidateOrCancelUpdateProperty_WrongProcess(t *testing.T) {
	setup(t)

	c, recorder := newContext(nil)
	validateOrCancelUpdateProperty(c, "unknown", true)
	c.Writer.WriteHeaderNow()

	if recorder.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

//nolint:paralleltest // changes account.testStorage, through account.newContext
func TestValidatePassword(t *testing.T) {
	tests := []struct {
		name     string
		password string
		want     bool
		status   int
	}{
		{"empty", "", false, http.StatusBadRequest},
		{"too short", "Ab1", false, http.StatusBadRequest},
		{"too short with accents", "Ab1éééééé", false, http.StatusBadRequest},
		{"shortest with accents", "Ab1ééééééé", true, http.StatusOK},
		{"no lowercase", "ABCDEFGHIJ1", false, http.StatusBadRequest},
		{"no uppercase", "abcdefghij1", false, http.StatusBadRequest},
		{"no digit", "Abcdefghijk", false, http.StatusBadRequest},
		{"valid", "Abcdefghij1", true, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)

			c, recorder := newContext(nil)
			if got := validatePassword(c, tt.password, "placeholder"); got != tt.want {
				t.Fatalf("validatePassword() = %v, want %v", got, tt.want)
			}
			c.Writer.WriteHeaderNow()
			if recorder.Code != tt.status {
				t.Errorf("status = %d, want %d", recorder.Code, tt.status)
			}
		})
	}
}

//nolint:paralleltest // changes account.testStorage, through account.newContext
func TestValidateEmailAddress(t *testing.T) {
	tests := []struct {
		name         string
		emailAddress string
		want         bool
		status       int
	}{
		{"empty", "", false, http.StatusBadRequest},
		{"no at sign", "john.example.com", false, http.StatusBadRequest},
		{"no domain", "john@", false, http.StatusBadRequest},
		{"no dot in the domain", "john@home", false, http.StatusBadRequest},
		{"longest", strings.Repeat("é", common.EmailAddressMaxLength-len("@example.com")) + "@example.com", true, http.StatusOK},
		{"too long", strings.Repeat("é", common.EmailAddressMaxLength-len("@example.com")+1) + "@example.com", false, http.StatusBadRequest},
		{"valid", "john@example.com", true, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)

			c, recorder := newContext(nil)
			if got := validateEmailAddress(c, tt.emailAddress, "placeholder"); got != tt.want {
				t.Fatalf("validateEmailAddress() = %v, want %v", got, tt.want)
			}
			c.Writer.WriteHeaderNow()
			if recorder.Code != tt.status {
				t.Errorf("status = %d, want %d", recorder.Code, tt.status)
			}
		})
	}
}
