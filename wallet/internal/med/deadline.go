package med

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// DueSoon is how close to its deadline a report asks for attention.
const DueSoon = AnalysisPeriod * 2 / 7

// Deadlines counts the reports awaiting analysis that are close to the deadline, and those past it.
func (s *Service) Deadlines(ctx context.Context) (soon, overdue int64, _ error) {
	reports, err := s.AwaitingAnalysis(ctx)
	if err != nil {
		return 0, 0, err
	}
	now := s.now()
	for _, r := range reports {
		switch left := r.Deadline().Sub(now); {
		case left <= 0:
			overdue++
		case left <= DueSoon:
			soon++
		}
	}
	return soon, overdue, nil
}

// ObserveDeadlines reports those counts as a gauge, read on each collection; the worker calls it once.
func (s *Service) ObserveDeadlines() error {
	_, err := meter.Int64ObservableGauge("wallet.med.reports.due", metric.WithDescription("reports awaiting analysis near or past the deadline"),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			soon, overdue, err := s.Deadlines(ctx)
			if err != nil {
				return err
			}
			o.Observe(soon, metric.WithAttributes(attribute.String("state", "due_soon")))
			o.Observe(overdue, metric.WithAttributes(attribute.String("state", "overdue")))
			return nil
		}))
	return err
}
