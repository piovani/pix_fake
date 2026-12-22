package scenarios

import (
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

func nightLimit(r *run) (err error) {
	now, err := r.now()
	if err != nil {
		return err
	}
	before, err := r.accounts.GetLimits(r.ctx, &walletv1.GetLimitsRequest{AccountId: anaID})
	if err != nil {
		return err
	}
	night := before.GetLimits().GetNightCents()
	low := int64(500)
	if _, err := r.accounts.SetLimits(r.ctx, &walletv1.SetLimitsRequest{AccountId: anaID, NightCents: &low}); err != nil {
		return err
	}
	r.say("Ana lowers the night limit to R$ %s: it applies at once", reais(low))
	defer func() {
		_, restore := r.accounts.SetLimits(r.ctx, &walletv1.SetLimitsRequest{AccountId: anaID, NightCents: &night})
		err = errors.Join(err, restore)
	}()

	evening := nextHour(now, 22)
	if err := r.moveTo(evening); err != nil {
		return err
	}
	_, err = r.pay(brunoPhone, low+100)
	if status.Code(err) != codes.FailedPrecondition {
		return fmt.Errorf("at night, R$ %s should be refused: %v", reais(low+100), err)
	}
	r.say("paying R$ %s at night is refused: %s", reais(low+100), status.Convert(err).Message())

	if err := r.moveTo(nextHour(evening, 10)); err != nil {
		return err
	}
	if _, err := r.pay(brunoPhone, low+100); err != nil {
		return fmt.Errorf("by day it should pass: %w", err)
	}
	r.say("the same payment passes by day")

	// the increase back waits, and moving the clock is how it comes
	if _, err := r.accounts.SetLimits(r.ctx, &walletv1.SetLimitsRequest{AccountId: anaID, NightCents: &night}); err != nil {
		return err
	}
	later, err := r.now()
	if err != nil {
		return err
	}
	if err := r.moveTo(later.Add(25 * time.Hour)); err != nil {
		return err
	}
	// the worker applies it on its next round
	if err := r.until("the increase applying", func() (bool, error) {
		after, err := r.accounts.GetLimits(r.ctx, &walletv1.GetLimitsRequest{AccountId: anaID})
		return after.GetLimits().GetNightCents() == night, err
	}); err != nil {
		return err
	}
	r.say("a day later the increase back to R$ %s applies", reais(night))
	return nil
}
