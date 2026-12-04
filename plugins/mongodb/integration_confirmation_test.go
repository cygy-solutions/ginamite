//go:build integration

package mongodb

import (
	"context"
	"testing"

	"github.com/cygy-solutions/ginamite/common/authentication"
	apiFunctions "github.com/cygy-solutions/ginamite/plugins/mongodb/api/functions"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"

	"github.com/google/uuid"
	mongobson "go.mongodb.org/mongo-driver/v2/bson"
)

// TestPlugin_Integration_Confirmation checks the filters and the updates of the confirmation of the accounts on a real
// MongoDB server: the count of the confirmed accounts, the renewal of the registration code, the confirmation by a users
// manager and the one of a login with Google.
func TestPlugin_Integration_Confirmation(t *testing.T) {
	t.Parallel()

	p, _ := connectIntegration(t)
	ctx := context.Background()
	accounts := apiFunctions.NewAccounts(p.database, p.Settings, func(string) model.RegistrationDefaults { return model.RegistrationDefaults{} }, func(string) {})
	users := apiFunctions.NewUsers(p.database, p.Settings)

	// register creates an account not confirmed, removed at the end of the test, and returns its ID.
	register := func(code string) string {
		t.Helper()

		name := "it-" + uuid.NewString()
		if err := accounts.RegisterByEmailAddress(ctx, name, "hash", name+"@example.com", "en", "v1", code, "key", "web", "1.2.3.4", authentication.Device{}); err != nil {
			t.Fatalf("RegisterByEmailAddress() = %v", err)
		}
		user, err := accounts.GetUserDetailsByIdentifier(ctx, name)
		if err != nil {
			t.Fatalf("GetUserDetailsByIdentifier() = %v", err)
		}
		t.Cleanup(func() { model.DeleteUserByUserID(context.Background(), user.ID, p.database()) }) //nolint:errcheck // best-effort cleanup

		return user.ID
	}
	load := func(id string) *model.User {
		t.Helper()

		user := &model.User{}
		if err := user.GetByID(ctx, id, p.database()); err != nil {
			t.Fatalf("GetByID() = %v", err)
		}

		return user
	}
	confirmed := func(id string) bool {
		t.Helper()

		ok, err := accounts.IsUserConfirmed(ctx, id)
		if err != nil {
			t.Fatalf("IsUserConfirmed() = %v", err)
		}

		return ok
	}

	t.Run("IsUserConfirmed", func(t *testing.T) {
		id := register("code")
		if confirmed(id) {
			t.Error("an account just registered is confirmed")
		}
		if confirmed(mongobson.NewObjectID().Hex()) || confirmed("nope") {
			t.Error("an unknown account, or an invalid ID, is confirmed")
		}

		if err := accounts.ConfirmUser(ctx, id); err != nil {
			t.Fatal(err)
		}
		if !confirmed(id) {
			t.Error("a confirmed account is not confirmed")
		}
	})

	// The accounts created before "verified" existed have a valid email address and no "verified": they are confirmed.
	t.Run("legacy account", func(t *testing.T) {
		id := register("code")
		if err := users.UpdateInformationsByAdmin(ctx, id, "John", "Doe", "legacy-"+id+"@example.com", true); err != nil {
			t.Fatal(err)
		}

		if user := load(id); user.Verified || !user.PrivateInfos.IsEmailValid {
			t.Fatalf("verified = %v, valid email address = %v, want a legacy account", user.Verified, user.PrivateInfos.IsEmailValid)
		}
		if !confirmed(id) {
			t.Error("a legacy account is not confirmed")
		}
		if user, err := accounts.GetUserDetailsByID(ctx, id); err != nil || !user.Confirmed {
			t.Errorf("GetUserDetailsByID() = %+v, %v, want a confirmed account", user, err)
		}
		if err := accounts.RenewRegistrationCode(ctx, id, "new"); err == nil {
			t.Error("the code of a legacy account was renewed")
		}

		// A change of the email address clears isEmailValid: the confirmation is copied into verified in the same write,
		// so the account is not locked out. The value is a literal, even if it starts with "$".
		if err := accounts.UpdateUserEmailAddress(ctx, id, "$legacy-"+id+"@example.com"); err != nil {
			t.Fatal(err)
		}
		if user := load(id); !user.Verified || user.PrivateInfos.IsEmailValid || user.PrivateInfos.Email != "$legacy-"+id+"@example.com" {
			t.Errorf("verified = %v, valid email address = %v, email = %q, want verified, the address not valid and the new address", user.Verified, user.PrivateInfos.IsEmailValid, user.PrivateInfos.Email)
		}
		if !confirmed(id) {
			t.Error("a legacy account is not confirmed after a change of its email address")
		}

		// The same with the update of the informations by a users manager.
		other := register("code")
		if err := users.UpdateInformationsByAdmin(ctx, other, "John", "Doe", "legacy-"+other+"@example.com", true); err != nil {
			t.Fatal(err)
		}
		if err := users.UpdateInformationsByAdmin(ctx, other, "John", "Doe", "changed-"+other+"@example.com", false); err != nil {
			t.Fatal(err)
		}
		if user := load(other); !user.Verified || !confirmed(other) {
			t.Errorf("verified = %v, confirmed = %v, want a legacy account still confirmed", user.Verified, confirmed(other))
		}
	})

	t.Run("a change of the email address does not confirm an account not confirmed", func(t *testing.T) {
		id := register("code")
		if err := accounts.UpdateUserEmailAddress(ctx, id, "changed-"+id+"@example.com"); err != nil {
			t.Fatal(err)
		}
		if user := load(id); user.Verified || confirmed(id) {
			t.Errorf("verified = %v, confirmed = %v, want an account not confirmed", user.Verified, confirmed(id))
		}
	})

	t.Run("RenewRegistrationCode", func(t *testing.T) {
		id := register("old")
		if err := accounts.ValidateUserRegistration(ctx, id, "wrong"); err == nil {
			t.Fatal("a wrong key was accepted")
		}
		if attempts := load(id).RegistrationInfos.CodeAttempts; attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}

		if err := accounts.RenewRegistrationCode(ctx, id, "new"); err != nil {
			t.Fatal(err)
		}
		if infos := load(id).RegistrationInfos; infos.Code != "new" || infos.CodeAttempts != 0 {
			t.Errorf("registration = %+v, want the new code and no attempt", infos)
		}

		if err := accounts.ValidateUserRegistration(ctx, id, "old"); err == nil {
			t.Error("the old key still works")
		}
		if err := accounts.ValidateUserRegistration(ctx, id, "new"); err != nil || !confirmed(id) {
			t.Errorf("the new key does not confirm the account: %v", err)
		}

		if err := accounts.RenewRegistrationCode(ctx, id, "again"); err == nil {
			t.Error("the code of an account confirmed was renewed")
		}
	})

	t.Run("ConfirmUserByAdmin", func(t *testing.T) {
		id := register("code")

		if err := users.ConfirmUserByAdmin(ctx, id); err != nil {
			t.Fatal(err)
		}
		user := load(id)
		if !user.Verified || user.PrivateInfos.IsEmailValid || user.RegistrationInfos.Code != "" {
			t.Errorf("verified = %v, valid email address = %v, code = %q, want confirmed, the address untouched, the code cleared", user.Verified, user.PrivateInfos.IsEmailValid, user.RegistrationInfos.Code)
		}
		if !confirmed(id) {
			t.Error("the account is not confirmed")
		}
	})

	t.Run("confirmation by a login with Google", func(t *testing.T) {
		id := register("code")

		// The login confirms the account with ConfirmUser, whatever the registration code.
		if err := accounts.ConfirmUser(ctx, id); err != nil {
			t.Fatal(err)
		}
		if user := load(id); !user.Verified || user.RegistrationInfos.Code != "" {
			t.Errorf("verified = %v, code = %q", user.Verified, user.RegistrationInfos.Code)
		}
		if err := accounts.ConfirmUser(ctx, "nope"); err == nil {
			t.Error("an invalid ID was accepted")
		}
	})
}
