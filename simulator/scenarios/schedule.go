package scenarios

import (
	"fmt"
	"time"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

func scheduledOnHoliday(r *run) error {
	now, err := r.now()
	if err != nil {
		return err
	}
	// Christmas or New Year's Day, whichever comes first
	day := time.Date(now.Year(), 12, 25, 12, 0, 0, 0, brasilia)
	if !day.After(now.AddDate(0, 0, 1)) {
		day = time.Date(now.Year()+1, 1, 1, 12, 0, 0, 0, brasilia)
	}
	res, err := r.schedules.SchedulePayment(r.ctx, &walletv1.SchedulePaymentRequest{AccountId: anaID, Key: brunoPhone, AmountCents: 100,
		Message: "scheduled for a holiday", Date: day.Format(time.DateOnly), RequestId: uuid()})
	if err != nil {
		return err
	}
	id := res.GetScheduledPayment().GetId()
	r.say("Ana schedules R$ 1.00 to Bruno for %s, a holiday", day.Format(time.DateOnly))

	if err := r.moveTo(day); err != nil {
		return err
	}
	var last walletv1.OccurrenceStatus
	err = r.until("the scheduled payment", func() (bool, error) {
		got, err := r.schedules.GetScheduledPayment(r.ctx, &walletv1.GetScheduledPaymentRequest{ScheduledPaymentId: id})
		if err != nil {
			return false, err
		}
		if o := got.GetScheduledPayment().GetOccurrences(); len(o) > 0 {
			last = o[0].GetStatus()
		}
		return last == walletv1.OccurrenceStatus_OCCURRENCE_STATUS_EXECUTED, fmt.Errorf("occurrence %s", last)
	})
	if err != nil {
		return err
	}
	r.say("the worker pays it on the holiday: Pix works every day")
	return nil
}
