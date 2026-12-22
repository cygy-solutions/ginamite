package stripe

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/cygy-solutions/ginamite/common/log"

	"github.com/gin-gonic/gin"
	stripeapi "github.com/stripe/stripe-go/v87"
	"github.com/stripe/stripe-go/v87/webhook"
)

// maxWebhookBodySize is the size limit of the body of an event, the one Stripe recommends.
const maxWebhookBodySize = 65536

// The types of the events handled.
const (
	// eventPaymentIntentSucceeded is the type of the event sent when a payment intent is paid.
	eventPaymentIntentSucceeded = "payment_intent.succeeded"
	// eventChargeRefunded is the type of the event sent when a charge is refunded, in full or in part.
	eventChargeRefunded = "charge.refunded"
)

// Webhook handles the events Stripe sends, whose signature it checks. When a payment intent succeeds, it claims its
// payment in the Store, calls the SucceededFunc, then completes the payment. When a charge is refunded in full, it marks
// its payment as refunded in the Store and calls the RefundedFunc, if there is one. It answers:
//   - 200 to the events handled, to the other types of events, to the partial refunds, and to the payments unknown or
//     already handled;
//   - 400 to the events with an invalid signature, which can not be read, or from the other mode (live or test);
//   - 500 if the Store, the SucceededFunc or the RefundedFunc fails, or if a payment is refunded before it is delivered,
//     so that Stripe sends the event again later.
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

	claimed, err := s.store.Claim(ctx, reference)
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
	if err := s.succeeded(c, succeeded); err != nil {
		log.Error("unable to deliver the payment", "reference", reference, "error", err.Error())
		if err := s.store.Release(ctx, reference); err != nil {
			log.Error("unable to release the payment", "reference", reference, "error", err.Error())
		}
		return http.StatusInternalServerError
	}

	// The payment is delivered: a failure is only logged, Stripe must not send the event again.
	if err := s.store.Complete(ctx, reference, intent.ID, customerID); err != nil {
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

	claim, err := s.refunds.ClaimRefund(ctx, reference)
	if err != nil {
		log.Error("unable to claim the refund of the payment", "reference", reference, "error", err.Error())
		return http.StatusInternalServerError
	}

	switch claim {
	case RefundClaimed:
	case RefundTooEarly:
		// Stripe does not send the events in order: this one comes back once the payment is delivered.
		log.Warn("payment refunded before it is delivered", "reference", reference, "charge", charge.ID)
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
	if err := s.refunded(c, refunded); err != nil {
		log.Error("unable to handle the refund of the payment", "reference", reference, "error", err.Error())
		// The payment is released even if the failure comes from the end of the request.
		if err := s.refunds.ReleaseRefund(context.WithoutCancel(ctx), reference); err != nil {
			log.Error("unable to release the refund of the payment", "reference", reference, "error", err.Error())
		}
		return http.StatusInternalServerError
	}

	return http.StatusOK
}
