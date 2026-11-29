package usage

import (
	"context"
	"fmt"
	"testing"
)

func quotaSvc(out string, err error) *Service {
	s := &Service{}
	s.quota = &QuotaClient{Enabled: true, Run: func(context.Context) ([]byte, error) { return []byte(out), err }}
	return s
}

func fx(session, week int) string {
	return fmt.Sprintf(`{"providers":[{"provider":"claude","windows":[{"id":"five_hour","kind":"session","percentRemaining":%d},{"id":"seven_day","kind":"weekly","percentRemaining":%d}]}]}`, session, week)
}

func TestPlanExhausted(t *testing.T) {
	ctx := context.Background()
	if ex, known := quotaSvc(fx(74, 72), nil).PlanExhausted(ctx); ex || !known {
		t.Fatalf("healthy: ex=%v known=%v", ex, known)
	}
	if ex, known := quotaSvc(fx(0, 72), nil).PlanExhausted(ctx); !ex || !known {
		t.Fatalf("session out: ex=%v known=%v", ex, known)
	}
	if ex, known := quotaSvc(fx(50, 2), nil).PlanExhausted(ctx); !ex || !known {
		t.Fatalf("week out: ex=%v known=%v", ex, known)
	}
	if _, known := quotaSvc("", ErrUnavailable).PlanExhausted(ctx); known {
		t.Fatal("unavailable source must be unknown")
	}
	var nilSvc *Service
	if ex, known := nilSvc.PlanExhausted(ctx); ex || known {
		t.Fatal("nil service must be unknown")
	}
}
