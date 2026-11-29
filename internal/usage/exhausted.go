package usage

import "context"

// exhaustedPercent is the remaining share of a plan window at or below which
// the plan counts as really out.
const exhaustedPercent = 3.0

// PlanExhausted reports whether the Claude plan is really out, from the
// quota-axi windows. known is false when no quota source is available or it
// failed, in which case callers must not treat the plan as out.
func (s *Service) PlanExhausted(ctx context.Context) (exhausted, known bool) {
	if s == nil {
		return false, false
	}
	_, q := s.sources()
	cq, err := q.Claude(ctx)
	if err != nil || cq == nil || len(cq.Windows) == 0 {
		return false, false
	}
	seen := false
	for _, w := range cq.Windows {
		if w.PercentRemaining == nil {
			continue
		}
		seen = true
		if *w.PercentRemaining <= exhaustedPercent {
			return true, true
		}
	}
	return false, seen
}
