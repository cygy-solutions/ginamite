//go:build integration

package mongostore

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/session"
	"github.com/cygy-solutions/ginamite/plugins/stripe"

	"github.com/google/uuid"
)

// newIntegrationStore returns a store on a collection of a real MongoDB server, reachable at $MONGO_HOST:$MONGO_PORT
// (localhost:27017 if unset). Run the tests with "make integration".
func newIntegrationStore(t *testing.T) *Store {
	t.Helper()

	host, port := os.Getenv("MONGO_HOST"), os.Getenv("MONGO_PORT")
	if host == "" {
		host = "localhost"
	}
	if port == "" {
		port = "27017"
	}

	mongoSession := session.NewSession()
	if err := mongoSession.Initialize(net.JoinHostPort(host, port), "ginamite_integration_test", "", "", 10); err != nil {
		t.Fatalf("Initialize() = %v", err)
	}
	t.Cleanup(mongoSession.Close)

	s := New(mongoSession.Database, "stripePayments_"+uuid.NewString())
	t.Cleanup(func() { _ = s.coll().Drop(context.Background()) })
	if err := s.EnsureIndexes(t.Context()); err != nil {
		t.Fatalf("EnsureIndexes() = %v", err)
	}

	return s
}

func TestStore_Integration_Refund(t *testing.T) {
	s := newIntegrationStore(t)
	ctx := t.Context()
	clock := time.Now()
	s.now = func() time.Time { return clock }

	claimRefund := func(step, reference string, want stripe.RefundClaim) {
		t.Helper()
		if claim, err := s.ClaimRefund(ctx, reference); err != nil || claim != want {
			t.Fatalf("%s: ClaimRefund() = %v, %v, want %v", step, claim, err, want)
		}
	}
	claim := func(step, reference string, want bool) {
		t.Helper()
		if claimed, err := s.Claim(ctx, reference); err != nil || claimed != want {
			t.Fatalf("%s: Claim() = %v, %v, want %v", step, claimed, err, want)
		}
	}

	for _, reference := range []string{"ref1", "ref2"} {
		if err := s.Save(ctx, &stripe.Payment{Reference: reference, Status: stripe.StatusTodo, CreatedAt: clock, UpdatedAt: clock}); err != nil {
			t.Fatalf("Save() = %v", err)
		}
	}

	claimRefund("unknown", "other", stripe.RefundUnknown)
	claimRefund("not paid", "ref1", stripe.RefundTooEarly)
	claim("paid", "ref1", true)
	claimRefund("being delivered", "ref1", stripe.RefundTooEarly)
	if err := s.Complete(ctx, "ref1", "pi_1", "cus_1"); err != nil {
		t.Fatalf("Complete() = %v", err)
	}
	claimRefund("delivered", "ref1", stripe.RefundClaimed)
	claimRefund("being refunded", "ref1", stripe.RefundTooEarly)
	claim("being refunded", "ref1", false)
	if err := s.ReleaseRefund(ctx, "ref1"); err != nil {
		t.Fatalf("ReleaseRefund() = %v", err)
	}
	claimRefund("released", "ref1", stripe.RefundClaimed)
	clock = clock.Add(handlingTimeout + time.Second)
	claimRefund("end of the refund not saved", "ref1", stripe.RefundClaimed)
	claimRefund("claimed again", "ref1", stripe.RefundTooEarly)
	if err := s.CompleteRefund(ctx, "ref1"); err != nil {
		t.Fatalf("CompleteRefund() = %v", err)
	}
	clock = clock.Add(handlingTimeout + time.Second)
	claimRefund("refunded", "ref1", stripe.RefundAlreadyHandled)
	claim("refunded", "ref1", false)
	if err := s.ReleaseRefund(ctx, "ref1"); err != nil {
		t.Fatalf("ReleaseRefund() = %v", err)
	}

	if payment, err := s.Get(ctx, "ref1"); err != nil || payment.Status != stripe.StatusRefunded || payment.PaymentIntentID != "pi_1" {
		t.Errorf("Get() = %+v, %v, want the payment refunded", payment, err)
	}

	// The payments completed before Completed was saved, or whose completion failed: only their refund is claimed.
	claim("paid", "ref2", true)
	clock = clock.Add(handlingTimeout + time.Second)
	claim("delivered long ago", "ref2", false)
	claimRefund("delivered long ago", "ref2", stripe.RefundClaimed)
	if err := s.ReleaseRefund(ctx, "ref2"); err != nil {
		t.Fatalf("ReleaseRefund() = %v", err)
	}
	claimRefund("released", "ref2", stripe.RefundClaimed)
}
