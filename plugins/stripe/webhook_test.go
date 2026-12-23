package stripe

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stripe/stripe-go/v87/webhook"
)

// event returns the JSON of an event of the type about the object.
func event(t *testing.T, eventType string, object map[string]any) []byte {
	t.Helper()

	payload, err := json.Marshal(map[string]any{
		"id":          "evt_1",
		"object":      "event",
		"type":        eventType,
		"api_version": "2020-08-27",
		"data":        map[string]any{"object": object},
	})
	if err != nil {
		t.Fatal(err)
	}

	return payload
}

// intent returns a payment intent paid, with the metadata.
func intent(live bool, metadata map[string]string) map[string]any {
	return map[string]any{
		"id":       "pi_1",
		"object":   "payment_intent",
		"amount":   499,
		"currency": "eur",
		"livemode": live,
		"customer": "cus_1",
		"metadata": metadata,
	}
}

// post sends the payload, signed with the secret, to the webhook of the service, and returns the status.
func post(t *testing.T, s *Service, payload []byte, secret string) int {
	t.Helper()

	return postWithContext(context.Background(), t, s, payload, secret)
}

// postWithContext is post with the context of the request.
func postWithContext(ctx context.Context, t *testing.T, s *Service, payload []byte, secret string) int {
	t.Helper()

	signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: payload, Secret: secret})
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/stripe/hook", bytes.NewReader(payload))
	request.Header.Set("Stripe-Signature", signed.Header)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.RecoveryWithWriter(io.Discard)) // as the server of the API does
	router.POST("/stripe/hook", s.Webhook)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	return recorder.Code
}

// webhookService returns a service in test mode whose store holds a payment with the reference "ref1".
func webhookService(store *fakeStore, succeeded SucceededFunc) *Service {
	store.payments["ref1"] = &Payment{Reference: "ref1", Status: StatusTodo}
	if succeeded == nil {
		succeeded = func(*gin.Context, Succeeded) error { return nil }
	}

	return NewService(testSettings(), store, succeeded, false)
}

func TestService_Webhook(t *testing.T) {
	t.Parallel()

	metadata := map[string]string{MetadataReference: "ref1", MetadataUserID: "user1", "packID": "pack1"}

	t.Run("payment delivered once", func(t *testing.T) {
		t.Parallel()

		store := newFakeStore()
		var delivered []Succeeded
		s := webhookService(store, func(_ *gin.Context, p Succeeded) error {
			delivered = append(delivered, p)
			return nil
		})
		payload := event(t, eventPaymentIntentSucceeded, intent(false, metadata))

		if status := post(t, s, payload, "whsec_test"); status != http.StatusOK {
			t.Fatalf("status = %d", status)
		}
		if status := post(t, s, payload, "whsec_test"); status != http.StatusOK {
			t.Fatalf("status of the event sent again = %d", status)
		}

		if len(delivered) != 1 {
			t.Fatalf("delivered %d times, want once", len(delivered))
		}
		p := delivered[0]
		if p.Reference != "ref1" || p.PaymentIntentID != "pi_1" || p.UserID != "user1" || p.CustomerID != "cus_1" ||
			p.Amount != 499 || p.Currency != "eur" || p.LiveMode || p.Metadata["packID"] != "pack1" {
			t.Errorf("succeeded = %+v", p)
		}
		if len(store.complete) != 1 || store.complete[0] != "ref1/pi_1/cus_1" {
			t.Errorf("completed = %v", store.complete)
		}
	})

	t.Run("payment created before the plugin", func(t *testing.T) {
		t.Parallel()

		store := newFakeStore()
		s := webhookService(store, nil)
		store.payments["pi_1"] = &Payment{Reference: "pi_1", Status: StatusTodo}

		if status := post(t, s, event(t, eventPaymentIntentSucceeded, intent(false, nil)), "whsec_test"); status != http.StatusOK {
			t.Fatalf("status = %d", status)
		}
		if store.payments["pi_1"].Status != StatusDone {
			t.Error("the payment saved with the ID of its payment intent must be claimed")
		}
	})

	t.Run("delivery failure", func(t *testing.T) {
		t.Parallel()

		store := newFakeStore()
		s := webhookService(store, func(*gin.Context, Succeeded) error { return errTest })
		store.releaseErr = errTest

		if status := post(t, s, event(t, eventPaymentIntentSucceeded, intent(false, metadata)), "whsec_test"); status != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", status)
		}
		if len(store.released) != 1 || len(store.complete) != 0 {
			t.Errorf("released = %v, completed = %v", store.released, store.complete)
		}
	})

	t.Run("request cancelled during the claim", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		calls := 0
		store := newFakeStore()
		store.claimSaved = cancel
		s := webhookService(store, func(*gin.Context, Succeeded) error { calls++; return nil })

		if status := postWithContext(ctx, t, s, event(t, eventPaymentIntentSucceeded, intent(false, metadata)), "whsec_test"); status != http.StatusOK {
			t.Errorf("status = %d, want 200", status)
		}
		if calls != 1 || len(store.complete) != 1 {
			t.Errorf("calls = %d, completed = %v, want the payment delivered", calls, store.complete)
		}
	})

	t.Run("request cancelled during a delivery which fails", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		calls := 0
		store := newFakeStore()
		s := webhookService(store, func(*gin.Context, Succeeded) error {
			calls++
			if calls == 1 {
				cancel()
				return errTest
			}
			return nil
		})
		payload := event(t, eventPaymentIntentSucceeded, intent(false, metadata))

		if status := postWithContext(ctx, t, s, payload, "whsec_test"); status != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", status)
		}
		if status := post(t, s, payload, "whsec_test"); status != http.StatusOK || calls != 2 || len(store.complete) != 1 {
			t.Errorf("status = %d, calls = %d, completed = %v, want the next event to deliver the payment", status, calls, store.complete)
		}
	})

	t.Run("request cancelled during a delivery", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		store := newFakeStore()
		s := webhookService(store, func(*gin.Context, Succeeded) error { cancel(); return nil })

		if status := postWithContext(ctx, t, s, event(t, eventPaymentIntentSucceeded, intent(false, metadata)), "whsec_test"); status != http.StatusOK {
			t.Errorf("status = %d, want 200", status)
		}
		if store.payments["ref1"].Status != StatusDone || len(store.complete) != 1 {
			t.Errorf("status = %q, completed = %v, want the payment completed", store.payments["ref1"].Status, store.complete)
		}
	})

	t.Run("completion failure", func(t *testing.T) {
		t.Parallel()

		store := newFakeStore()
		store.completeErr = errTest

		if status := post(t, webhookService(store, nil), event(t, eventPaymentIntentSucceeded, intent(false, metadata)), "whsec_test"); status != http.StatusOK {
			t.Errorf("status = %d, want 200: the payment is delivered", status)
		}
	})

	t.Run("claim failure", func(t *testing.T) {
		t.Parallel()

		store := newFakeStore()
		store.claimErr = errTest

		if status := post(t, webhookService(store, nil), event(t, eventPaymentIntentSucceeded, intent(false, metadata)), "whsec_test"); status != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", status)
		}
	})

	t.Run("unknown payment", func(t *testing.T) {
		t.Parallel()

		unknown := map[string]string{MetadataReference: "other"}
		if status := post(t, webhookService(newFakeStore(), nil), event(t, eventPaymentIntentSucceeded, intent(false, unknown)), "whsec_test"); status != http.StatusOK {
			t.Errorf("status = %d, want 200", status)
		}
	})

	t.Run("rejected", func(t *testing.T) {
		t.Parallel()

		tests := map[string]struct {
			payload []byte
			secret  string
		}{
			"invalid signature": {event(t, eventPaymentIntentSucceeded, intent(false, metadata)), "whsec_other"},
			"wrong mode":        {event(t, eventPaymentIntentSucceeded, intent(true, metadata)), "whsec_test"},
			"invalid object":    {event(t, eventPaymentIntentSucceeded, map[string]any{"id": "pi_1", "amount": "many"}), "whsec_test"},
			"too large":         {[]byte(`{"id":"` + strings.Repeat("a", maxWebhookBodySize) + `"}`), "whsec_test"},
		}

		for name, test := range tests {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				store := newFakeStore()
				if status := post(t, webhookService(store, nil), test.payload, test.secret); status != http.StatusBadRequest {
					t.Errorf("status = %d, want 400", status)
				}
				if store.payments["ref1"].Status != StatusTodo {
					t.Error("the payment must not be claimed")
				}
			})
		}
	})

	t.Run("other event", func(t *testing.T) {
		t.Parallel()

		store := newFakeStore()
		if status := post(t, webhookService(store, nil), event(t, "payment_intent.created", intent(false, metadata)), "whsec_test"); status != http.StatusOK {
			t.Errorf("status = %d, want 200", status)
		}
		if store.payments["ref1"].Status != StatusTodo {
			t.Error("the payment must not be claimed")
		}
	})
}

// charge returns a charge refunded of the amount, out of 499, with the metadata Stripe copied from its payment intent.
func charge(live bool, refunded int, metadata map[string]string) map[string]any {
	return map[string]any{
		"id":              "ch_1",
		"object":          "charge",
		"amount":          499,
		"amount_refunded": refunded,
		"refunded":        refunded == 499,
		"currency":        "eur",
		"livemode":        live,
		"customer":        "cus_1",
		"payment_intent":  "pi_1",
		"metadata":        metadata,
	}
}

// refundService returns a service in test mode handling the refunds, whose store holds a payment done with the reference
// "ref1".
func refundService(t *testing.T, refunded RefundedFunc) (*Service, *fakeRefundStore) {
	t.Helper()

	store := &fakeRefundStore{fakeStore: newFakeStore()}
	store.payments["ref1"] = &Payment{Reference: "ref1", Status: StatusDone}

	s := NewService(testSettings(), store, succeed, false)
	if err := s.OnRefunded(refunded); err != nil {
		t.Fatal(err)
	}

	return s, store
}

func TestService_OnRefunded(t *testing.T) {
	t.Parallel()

	s := NewService(testSettings(), newFakeStore(), succeed, false)
	if err := s.OnRefunded(refund); err == nil || s.refunded != nil {
		t.Errorf("OnRefunded() = %v, want an error for a store which is not a RefundStore", err)
	}
}

func TestService_Webhook_Refunded(t *testing.T) {
	t.Parallel()

	metadata := map[string]string{MetadataReference: "ref1", MetadataUserID: "user1", "packID": "pack1"}

	t.Run("refund handled once", func(t *testing.T) {
		t.Parallel()

		var refunds []Refunded
		s, store := refundService(t, func(_ *gin.Context, p Refunded) error {
			refunds = append(refunds, p)
			return nil
		})

		// The event saying the payment is paid may be sent again too: it must not deliver the payment refunded.
		payload := event(t, eventChargeRefunded, charge(false, 499, metadata))
		for _, sent := range [][]byte{payload, payload, event(t, eventPaymentIntentSucceeded, intent(false, metadata))} {
			if status := post(t, s, sent, "whsec_test"); status != http.StatusOK {
				t.Fatalf("status = %d", status)
			}
		}

		want := Refunded{
			Reference: "ref1", PaymentIntentID: "pi_1", ChargeID: "ch_1", UserID: "user1", CustomerID: "cus_1",
			Amount: 499, Currency: "eur", Metadata: metadata,
		}
		if len(refunds) != 1 || !reflect.DeepEqual(refunds[0], want) {
			t.Errorf("refunds = %+v, want once %+v", refunds, want)
		}
		if store.payments["ref1"].Status != StatusRefunded || len(store.complete) != 0 {
			t.Errorf("status = %q, completed = %v", store.payments["ref1"].Status, store.complete)
		}
	})

	t.Run("payment created before the plugin", func(t *testing.T) {
		t.Parallel()

		var refunds []Refunded
		s, store := refundService(t, func(_ *gin.Context, p Refunded) error {
			refunds = append(refunds, p)
			return nil
		})
		store.payments["pi_1"] = &Payment{Reference: "pi_1", Status: StatusDone}

		if status := post(t, s, event(t, eventChargeRefunded, charge(false, 499, nil)), "whsec_test"); status != http.StatusOK {
			t.Fatalf("status = %d", status)
		}
		if len(refunds) != 1 || refunds[0].Reference != "pi_1" || store.payments["pi_1"].Status != StatusRefunded {
			t.Errorf("refunds = %+v, want the payment saved with the ID of its payment intent", refunds)
		}
	})

	t.Run("refund before the payment is delivered", func(t *testing.T) {
		t.Parallel()

		calls := 0
		s, store := refundService(t, func(*gin.Context, Refunded) error { calls++; return nil })
		store.payments["ref1"].Status = StatusTodo
		payload := event(t, eventChargeRefunded, charge(false, 499, metadata))

		if status := post(t, s, payload, "whsec_test"); status != http.StatusInternalServerError || calls != 0 {
			t.Fatalf("status = %d, calls = %d, want 500 and no call", status, calls)
		}
		if status := post(t, s, event(t, eventPaymentIntentSucceeded, intent(false, metadata)), "whsec_test"); status != http.StatusOK {
			t.Fatalf("status of the payment = %d", status)
		}
		if status := post(t, s, payload, "whsec_test"); status != http.StatusOK || calls != 1 {
			t.Errorf("status = %d, calls = %d, want 200 and one call", status, calls)
		}
	})

	t.Run("request cancelled during the claim", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		calls := 0
		s, store := refundService(t, func(*gin.Context, Refunded) error { calls++; return nil })
		store.claimSaved = cancel

		if status := postWithContext(ctx, t, s, event(t, eventChargeRefunded, charge(false, 499, metadata)), "whsec_test"); status != http.StatusOK {
			t.Errorf("status = %d, want 200", status)
		}
		if calls != 1 || store.payments["ref1"].Status != StatusRefunded {
			t.Errorf("calls = %d, status = %q, want the refund handled", calls, store.payments["ref1"].Status)
		}
	})

	t.Run("function failure", func(t *testing.T) {
		t.Parallel()

		// The request is cancelled too: the refund must be released all the same.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		calls := 0
		s, store := refundService(t, func(*gin.Context, Refunded) error {
			calls++
			if calls == 1 {
				cancel()
				return errTest
			}
			return nil
		})
		payload := event(t, eventChargeRefunded, charge(false, 499, metadata))

		if status := postWithContext(ctx, t, s, payload, "whsec_test"); status != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", status)
		}
		if store.payments["ref1"].Status != StatusDone {
			t.Errorf("status = %q, want the refund released", store.payments["ref1"].Status)
		}
		if status := post(t, s, payload, "whsec_test"); status != http.StatusOK || calls != 2 {
			t.Errorf("status = %d, calls = %d, want 200 and a second call", status, calls)
		}
		if store.payments["ref1"].Status != StatusRefunded {
			t.Errorf("status = %q, want the payment refunded", store.payments["ref1"].Status)
		}
	})

	// The end of the first call is not saved: the next events fail until its time is over, then the function is called
	// again.
	unsaved := map[string]struct {
		first             func() error
		release, complete error
	}{
		"release failure":    {func() error { return errTest }, errTest, nil},
		"completion failure": {func() error { return nil }, nil, errTest},
		"function panic":     {func() error { panic("test panic") }, nil, nil},
	}
	for name, test := range unsaved {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			calls := 0
			s, store := refundService(t, func(*gin.Context, Refunded) error {
				calls++
				if calls == 1 {
					return test.first()
				}
				return nil
			})
			store.releaseRefundErr, store.completeRefundErr = test.release, test.complete
			payload := event(t, eventChargeRefunded, charge(false, 499, metadata))

			for _, delivery := range []string{"first", "next"} {
				if status := post(t, s, payload, "whsec_test"); status != http.StatusInternalServerError || calls != 1 {
					t.Fatalf("%s delivery: status = %d, calls = %d, want 500 and one call", delivery, status, calls)
				}
			}
			if store.payments["ref1"].Status != StatusRefunding {
				t.Errorf("status = %q, want refunding", store.payments["ref1"].Status)
			}

			store.releaseRefundErr, store.completeRefundErr, store.timeout = nil, nil, true
			if status := post(t, s, payload, "whsec_test"); status != http.StatusOK || calls != 2 {
				t.Errorf("status = %d, calls = %d, want 200 and a second call", status, calls)
			}
			if store.payments["ref1"].Status != StatusRefunded {
				t.Errorf("status = %q, want refunded", store.payments["ref1"].Status)
			}
		})
	}

	t.Run("event sent again during the first call", func(t *testing.T) {
		t.Parallel()

		payload := event(t, eventChargeRefunded, charge(false, 499, metadata))
		calls, during := 0, 0
		var s *Service
		s, store := refundService(t, func(*gin.Context, Refunded) error {
			calls++
			if calls > 1 {
				return nil
			}
			during = post(t, s, payload, "whsec_test")
			return errTest
		})

		if status := post(t, s, payload, "whsec_test"); status != http.StatusInternalServerError || during != http.StatusInternalServerError || calls != 1 {
			t.Errorf("status = %d, during the call = %d, calls = %d, want 500 twice and one call", status, during, calls)
		}
		if status := post(t, s, payload, "whsec_test"); status != http.StatusOK || calls != 2 || store.payments["ref1"].Status != StatusRefunded {
			t.Errorf("status = %d, calls = %d, payment = %q, want the refund handled", status, calls, store.payments["ref1"].Status)
		}
	})

	t.Run("claim failure", func(t *testing.T) {
		t.Parallel()

		s, store := refundService(t, refund)
		store.claimRefundErr = errTest

		if status := post(t, s, event(t, eventChargeRefunded, charge(false, 499, metadata)), "whsec_test"); status != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", status)
		}
	})

	t.Run("no function", func(t *testing.T) {
		t.Parallel()

		store := &fakeRefundStore{fakeStore: newFakeStore()}
		store.payments["ref1"] = &Payment{Reference: "ref1", Status: StatusDone}
		s := NewService(testSettings(), store, succeed, false)

		if status := post(t, s, event(t, eventChargeRefunded, charge(false, 499, metadata)), "whsec_test"); status != http.StatusOK {
			t.Errorf("status = %d, want 200", status)
		}
		if store.payments["ref1"].Status != StatusDone {
			t.Error("the payment must not change")
		}
	})

	withoutPayment := charge(false, 499, nil)
	withoutPayment["payment_intent"] = nil

	tests := map[string]struct {
		payload []byte
		secret  string
		want    int
	}{
		"partial refund":         {event(t, eventChargeRefunded, charge(false, 100, metadata)), "whsec_test", http.StatusOK},
		"unknown payment":        {event(t, eventChargeRefunded, charge(false, 499, map[string]string{MetadataReference: "other"})), "whsec_test", http.StatusOK},
		"charge without payment": {event(t, eventChargeRefunded, withoutPayment), "whsec_test", http.StatusOK},
		"invalid signature":      {event(t, eventChargeRefunded, charge(false, 499, metadata)), "whsec_other", http.StatusBadRequest},
		"wrong mode":             {event(t, eventChargeRefunded, charge(true, 499, metadata)), "whsec_test", http.StatusBadRequest},
		"invalid object":         {event(t, eventChargeRefunded, map[string]any{"id": "ch_1", "amount": "many"}), "whsec_test", http.StatusBadRequest},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s, store := refundService(t, func(*gin.Context, Refunded) error {
				t.Error("the function must not be called")
				return nil
			})
			if status := post(t, s, test.payload, test.secret); status != test.want {
				t.Errorf("status = %d, want %d", status, test.want)
			}
			if store.payments["ref1"].Status != StatusDone {
				t.Error("the payment must not change")
			}
		})
	}
}
