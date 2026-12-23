package stripe

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/cygy-solutions/ginamite/common/log"

	"github.com/gin-gonic/gin"
	stripeapi "github.com/stripe/stripe-go/v87"
	"github.com/stripe/stripe-go/v87/webhook"
)

// maxWebhookBodySize is the size limit of the body of an event, the one Stripe recommends.
const maxWebhookBodySize = 65536

// updateTimeout is the time given to the Store to save the claim of an event, then the end of its handling.
const updateTimeout = 10 * time.Second

// The types of the events handled.
const (
	// eventPaymentIntentSucceeded is the type of the event sent when a payment intent is paid.
	eventPaymentIntentSucceeded = "payment_intent.succeeded"
	// eventChargeRefunded is the type of the event sent when a charge is refunded, in full or in part.
	eventChargeRefunded = "charge.refunded"
)

// Webhook handles the events Stripe sends, whose signature it checks. When a payment intent succeeds, it claims its
// payment in the Store, calls the SucceededFunc, then completes the payment. When a charge is refunded in full, it
// claims the refund of its payment in the Store, calls the RefundedFunc, if there is one, then marks the payment as
// refunded. It answers:
//   - 200 to the events handled, to the other types of events, to the partial refunds, and to the payments unknown or
//     already handled;
//   - 400 to the events with an invalid signature, which can not be read, or from the other mode (live or test);
//   - 500 if the Store, the SucceededFunc or the RefundedFunc fails, or if the refund of a payment comes before its
//     delivery or while it is already being handled, so that Stripe sends the event again later.
func (s *Service) Webhook(c *gin.Context) {
	payload, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxWebhookBodySize))
	if err != nil {
		log.Error("unable to read the stripe event", "error", err.Error())
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	// The version of the API of the event is the one of the Stripe account, which may differ from the one of the
	// library: only the stable fields of the payment intent and of the charge are read.
	event, err := webhook.ConstructEventWithOptions(payload, c.GetHeader("Stripe-Signature"), s.settings.SecretWebhookKey,
		webhook.ConstructEventOptions{IgnoreAPIVersionMismatch: true})
	if err != nil {
		log.Error("invalid stripe event", "error", err.Error())
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	switch event.Type {
	case eventPaymentIntentSucceeded:
		var intent stripeapi.PaymentIntent
		if err := json.Unmarshal(event.Data.Raw, &intent); err != nil {
			log.Error("unable to read the payment intent of the stripe event", "event", event.ID, "error", err.Error())
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		c.Status(s.handleSucceeded(c, &intent))
	case eventChargeRefunded:
		if s.refunded == nil {
			c.Status(http.StatusOK)
			return
		}
		var charge stripeapi.Charge
		if err := json.Unmarshal(event.Data.Raw, &charge); err != nil {
			log.Error("unable to read the charge of the stripe event", "event", event.ID, "error", err.Error())
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		c.Status(s.handleRefunded(c, &charge))
	default:
		c.Status(http.StatusOK)
	}
}

// updateContext returns the context of the updates saving the claim of an event and the end of its handling: they are
// made even if the request ended in the meantime, because Stripe closed the connection for instance. A claim saved for
// a request which ended would fail otherwise, and nothing would handle its payment.
func updateContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), updateTimeout)
}

// handleSucceeded handles a payment intent paid, and returns the status of the response.
func (s *Service) handleSucceeded(c *gin.Context, intent *stripeapi.PaymentIntent) int {
	if intent.Livemode != s.live {
		log.Error("stripe event of the wrong mode", "paymentIntent", intent.ID, "live", intent.Livemode)
		return http.StatusBadRequest
	}

	ctx := c.Request.Context()

	// The payments created before the plugin have no reference: they are saved with the ID of their payment intent.
	reference := intent.Metadata[MetadataReference]
	if reference == "" {
		reference = intent.ID
	}

	claimCtx, cancelClaim := updateContext(ctx)
	defer cancelClaim()

	claimed, err := s.store.Claim(claimCtx, reference)
	if err != nil {
		log.Error("unable to claim the payment", "reference", reference, "error", err.Error())
		return http.StatusInternalServerError
	}
	if !claimed {
		log.Warn("payment unknown or already handled", "reference", reference, "paymentIntent", intent.ID)
		return http.StatusOK
	}

	var customerID string
	if intent.Customer != nil {
		customerID = intent.Customer.ID
	}

	succeeded := Succeeded{
		Reference:       reference,
		PaymentIntentID: intent.ID,
		UserID:          intent.Metadata[MetadataUserID],
		CustomerID:      customerID,
		Amount:          intent.Amount,
		Currency:        string(intent.Currency),
		LiveMode:        intent.Livemode,
		Metadata:        intent.Metadata,
	}
	err = s.succeeded(c, succeeded)

	updateCtx, cancel := updateContext(ctx)
	defer cancel()

	if err != nil {
		log.Error("unable to deliver the payment", "reference", reference, "error", err.Error())
		if err := s.store.Release(updateCtx, reference); err != nil {
			log.Error("unable to release the payment", "reference", reference, "error", err.Error())
		}
		return http.StatusInternalServerError
	}

	// The payment is delivered: a failure is only logged, Stripe must not send the event again.
	if err := s.store.Complete(updateCtx, reference, intent.ID, customerID); err != nil {
		log.Error("unable to complete the payment", "reference", reference, "error", err.Error())
	}

	return http.StatusOK
}

// handleRefunded handles a charge refunded, and returns the status of the response.
func (s *Service) handleRefunded(c *gin.Context, charge *stripeapi.Charge) int {
	if charge.Livemode != s.live {
		log.Error("stripe event of the wrong mode", "charge", charge.ID, "live", charge.Livemode)
		return http.StatusBadRequest
	}

	// Stripe sends the event for each partial refund too: the charge is refunded once they add up to its amount.
	if !charge.Refunded {
		log.Info("partial refund ignored", "charge", charge.ID, "amount", charge.Amount, "refunded", charge.AmountRefunded)
		return http.StatusOK
	}

	ctx := c.Request.Context()

	var paymentIntentID, customerID string
	if charge.PaymentIntent != nil {
		paymentIntentID = charge.PaymentIntent.ID
	}
	if charge.Customer != nil {
		customerID = charge.Customer.ID
	}

	// Stripe copies the metadata of the payment intent to its charge when it is paid. As for the event saying it is paid,
	// the payments created before the plugin have no reference.
	reference := charge.Metadata[MetadataReference]
	if reference == "" {
		reference = paymentIntentID
	}
	if reference == "" {
		log.Warn("charge refunded without payment", "charge", charge.ID)
		return http.StatusOK
	}

	claimCtx, cancelClaim := updateContext(ctx)
	defer cancelClaim()

	claim, err := s.refunds.ClaimRefund(claimCtx, reference)
	if err != nil {
		log.Error("unable to claim the refund of the payment", "reference", reference, "error", err.Error())
		return http.StatusInternalServerError
	}

	switch claim {
	case RefundClaimed:
	case RefundTooEarly:
		// Stripe does not send the events in order, and may send one twice at once: this one comes back later.
		log.Warn("refund of a payment not yet delivered or already being handled", "reference", reference, "charge", charge.ID)
		return http.StatusInternalServerError
	default:
		log.Warn("refund of a payment unknown or already handled", "reference", reference, "charge", charge.ID)
		return http.StatusOK
	}

	refunded := Refunded{
		Reference:       reference,
		PaymentIntentID: paymentIntentID,
		ChargeID:        charge.ID,
		UserID:          charge.Metadata[MetadataUserID],
		CustomerID:      customerID,
		Amount:          charge.AmountRefunded,
		Currency:        string(charge.Currency),
		LiveMode:        charge.Livemode,
		Metadata:        charge.Metadata,
	}
	err = s.refunded(c, refunded)

	updateCtx, cancel := updateContext(ctx)
	defer cancel()

	if err != nil {
		log.Error("unable to handle the refund of the payment", "reference", reference, "error", err.Error())
		if err := s.refunds.ReleaseRefund(updateCtx, reference); err != nil {
			log.Error("unable to release the refund of the payment", "reference", reference, "error", err.Error())
		}
		return http.StatusInternalServerError
	}

	// Stripe sends the event again after a failure, until the payment is marked as refunded: the function is idempotent.
	if err := s.refunds.CompleteRefund(updateCtx, reference); err != nil {
		log.Error("unable to complete the refund of the payment", "reference", reference, "error", err.Error())
		return http.StatusInternalServerError
	}

	return http.StatusOK
}
