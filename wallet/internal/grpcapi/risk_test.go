package grpcapi

import (
	"fmt"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/risk"
)

func TestRiskInTheAPI(t *testing.T) {
	if got := toProtoRisk(risk.Verdict{}); got != nil {
		t.Errorf("allowed = %v", got)
	}
	for level, want := range map[risk.Level]walletv1.RiskLevel{
		risk.Warn:    walletv1.RiskLevel_RISK_LEVEL_WARN,
		risk.Confirm: walletv1.RiskLevel_RISK_LEVEL_CONFIRM,
		risk.Refuse:  walletv1.RiskLevel_RISK_LEVEL_REFUSE,
	} {
		if got := toProtoRisk(risk.Verdict{Level: level, Reasons: []string{risk.NewKey}}); got.GetLevel() != want || len(got.GetReasons()) != 1 {
			t.Errorf("level %d = %v", level, got)
		}
	}
	for err, reason := range map[error]string{payment.ErrRiskRefused: "RISK_REFUSED", payment.ErrRiskConfirmation: "RISK_CONFIRMATION_REQUIRED"} {
		st := status.Convert(paymentError("pay", fmt.Errorf("%w: x", err)))
		if st.Code() != codes.FailedPrecondition || len(st.Details()) != 1 {
			t.Fatalf("%v = %v", err, st)
		}
		if info := st.Details()[0].(*errdetails.ErrorInfo); info.GetReason() != reason {
			t.Errorf("%v: reason %q", err, info.GetReason())
		}
	}
}
