package route

import (
	"fmt"
	"strconv"
)

// CostPolicy is the jev-mode sub-mode: how much price weighs against
// capability when Jev picks a model. It never widens the candidate set
// (breaker, plan_first and sensitive-turn filtering still decide that); it
// only changes what Jev is told and, for budget, which complexity band it
// is offered.
type CostPolicy string

const (
	// CostQuality is capability-first: the strongest model that will do the
	// work well, stepping down only for mechanical steps. Price is never
	// shown to Jev. The default, and the behaviour before policies existed.
	CostQuality CostPolicy = "quality"
	// CostBalanced shows Jev each model's list price and asks for the
	// cheapest model that will still do the work well.
	CostBalanced CostPolicy = "balanced"
	// CostBudget asks for the cheapest model that can plausibly do the step
	// and, with the classifier on, offers one complexity band lower.
	CostBudget CostPolicy = "budget"
)

// CostPolicies lists the valid values in display order.
var CostPolicies = []CostPolicy{CostQuality, CostBalanced, CostBudget}

// ParseCostPolicy accepts the wire form; "" means quality so state files
// written before policies existed load unchanged.
func ParseCostPolicy(s string) (CostPolicy, bool) {
	switch CostPolicy(s) {
	case "", CostQuality:
		return CostQuality, true
	case CostBalanced:
		return CostBalanced, true
	case CostBudget:
		return CostBudget, true
	}
	return "", false
}

// showsPrice reports whether Jev sees list prices under this policy.
func (p CostPolicy) showsPrice() bool { return p == CostBalanced || p == CostBudget }

// costInstruction is the sentence that tells Jev how price weighs. Quality
// keeps the original wording verbatim.
func (p CostPolicy) costInstruction(classified bool) string {
	switch p {
	case CostBalanced:
		return "Each criterion ends with that model's list price. Choose the cheapest model that will still do this work well; " +
			"pay for a stronger model only when the step is ambiguous, architectural, risky, or a wrong answer is expensive to undo."
	case CostBudget:
		return "Each criterion ends with that model's list price. Choose the cheapest model that can plausibly complete this step; " +
			"step up only when a cheaper model would very likely fail it."
	}
	if classified {
		return "Do not choose a weaker model merely because it is cheaper: cost never selects within a band."
	}
	return "Do not choose a weaker model merely because it is cheaper."
}

// withPrices returns copies of cands whose profile ends with the list price,
// so Jev can weigh it. Unpriced candidates are left as they are.
func withPrices(cands []Candidate, prices map[string]Candidate) []Candidate {
	out := make([]Candidate, len(cands))
	for i, c := range cands {
		out[i] = c
		p, ok := prices[c.Key()]
		if !ok || p.PriceIn <= 0 {
			continue
		}
		out[i].Profile = fmt.Sprintf("%s List price: $%s in / $%s out per million tokens.",
			c.Profile, usd(p.PriceIn), usd(p.PriceOut))
	}
	return out
}

func usd(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// shiftTier applies the policy to a classified tier. Budget offers one band
// lower (heavy → standard → light); a call that asked for deliberation (a
// thinking budget) is never shifted below standard, matching classify.
func shiftTier(tier string, p CostPolicy, thinking int) string {
	if p != CostBudget {
		return tier
	}
	switch tier {
	case TierHeavy:
		return TierStandard
	case TierStandard:
		if thinking > 0 {
			return TierStandard
		}
		return TierLight
	}
	return tier
}
