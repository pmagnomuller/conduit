package route

import (
	"context"
	"strings"
	"testing"
)

func TestParseCostPolicy(t *testing.T) {
	for in, want := range map[string]CostPolicy{"": CostQuality, "quality": CostQuality, "balanced": CostBalanced, "budget": CostBudget} {
		if got, ok := ParseCostPolicy(in); !ok || got != want {
			t.Fatalf("ParseCostPolicy(%q)=%q,%v", in, got, ok)
		}
	}
	if _, ok := ParseCostPolicy("cheap"); ok {
		t.Fatal("unknown policy accepted")
	}
}

// Quality is the pre-policy behaviour: no prices in the criteria, the
// capability-first wording, and the policy stamped on the decision.
func TestQualityHidesPrices(t *testing.T) {
	r, stub := newTestRouter(t, &jevStub{choice: "anthropic/claude-opus-5", lease: LeaseOneCall}, nil)
	d, ok := r.Decide(context.Background(), userTurn(t, "x"), testCatalog, CostQuality)
	if !ok || d.CostPolicy != CostQuality {
		t.Fatalf("d=%+v ok=%v", d, ok)
	}
	mq := stub.last.Load().Questions["model"]
	if mq.Instructions != modelInstructions {
		t.Fatalf("quality must keep the capability-first wording: %q", mq.Instructions)
	}
	for k, v := range mq.Criteria {
		if strings.Contains(v, "price") {
			t.Fatalf("quality leaked a price into %s: %q", k, v)
		}
	}
}

// Balanced shows list prices and asks for the cheapest model that does the
// work well; keys are unchanged so the answer still validates.
func TestBalancedShowsPrices(t *testing.T) {
	r, stub := newTestRouter(t, &jevStub{choice: "glm/glm-5.3-flash", lease: LeaseOneCall}, nil)
	d, ok := r.Decide(context.Background(), userTurn(t, "x"), testCatalog, CostBalanced)
	if !ok || d.Model != "glm-5.3-flash" || d.CostPolicy != CostBalanced {
		t.Fatalf("d=%+v ok=%v", d, ok)
	}
	mq := stub.last.Load().Questions["model"]
	if !strings.Contains(mq.Instructions, "cheapest model that will still do this work well") {
		t.Fatalf("instructions=%q", mq.Instructions)
	}
	if strings.Contains(mq.Instructions, "Do not choose a weaker model merely because it is cheaper") {
		t.Fatal("balanced must drop the capability-first cost sentence")
	}
	if got := mq.Criteria["glm/glm-5.3-flash"]; got != "cheap List price: $0.15 in / $0.5 out per million tokens." {
		t.Fatalf("criteria=%q", got)
	}
}

// Budget, with the classifier on, offers one band lower: a heavy call is
// asked within the standard band and recorded as such.
func TestBudgetShiftsTierDown(t *testing.T) {
	r, stub := newTestRouter(t, &jevStub{choice: "anthropic/claude-sonnet-5", lease: LeaseOneCall}, tierOn)
	d, ok := r.Decide(context.Background(), thinkingTurn(t, 16000, "f", "why does this deadlock happen"), testCatalog, CostBudget)
	if !ok || d.Tier != TierStandard || d.CostPolicy != CostBudget {
		t.Fatalf("d=%+v ok=%v", d, ok)
	}
	req := stub.last.Load()
	if len(req.Questions["model"].Criteria) != 1 || req.State.ComplexityTier != TierStandard {
		t.Fatalf("budget must offer the standard band: %+v", req)
	}
	if !strings.Contains(req.Questions["model"].Instructions, "cheapest model that can plausibly complete this step") {
		t.Fatalf("instructions=%q", req.Questions["model"].Instructions)
	}
}

func TestShiftTier(t *testing.T) {
	cases := []struct {
		tier     string
		p        CostPolicy
		thinking int
		want     string
	}{
		{TierHeavy, CostQuality, 0, TierHeavy},
		{TierHeavy, CostBalanced, 0, TierHeavy},
		{TierHeavy, CostBudget, 0, TierStandard},
		{TierStandard, CostBudget, 0, TierLight},
		{TierStandard, CostBudget, 1024, TierStandard}, // deliberation never goes light
		{TierLight, CostBudget, 0, TierLight},
		{"", CostBudget, 0, ""}, // classifier off
	}
	for _, c := range cases {
		if got := shiftTier(c.tier, c.p, c.thinking); got != c.want {
			t.Fatalf("shiftTier(%q,%q,%d)=%q want %q", c.tier, c.p, c.thinking, got, c.want)
		}
	}
}

// A lease granted under one policy is not reused under another: switching
// policy takes effect on the very next call, tool continuations included.
func TestLeaseDroppedOnPolicyChange(t *testing.T) {
	r, stub := newTestRouter(t, &jevStub{choice: "anthropic/claude-opus-5", lease: LeaseUserTurn}, nil)
	if _, ok := r.Decide(context.Background(), userTurn(t, "opening message"), testCatalog, CostQuality); !ok {
		t.Fatal("first decide failed")
	}
	if d, ok := r.Decide(context.Background(), toolStep(t, "Read"), testCatalog, CostQuality); !ok || d.Source != SourceLease {
		t.Fatalf("same policy must reuse the lease: %+v", d)
	}
	d, ok := r.Decide(context.Background(), toolStep(t, "Read"), testCatalog, CostBalanced)
	if !ok || d.Source == SourceLease || d.CostPolicy != CostBalanced {
		t.Fatalf("policy change must re-ask Jev: %+v", d)
	}
	if n := stub.calls.Load(); n != 2 {
		t.Fatalf("jev calls=%d want 2", n)
	}
}

// An unknown policy value (a hand-edited state file, say) degrades to quality.
func TestUnknownPolicyIsQuality(t *testing.T) {
	r, _ := newTestRouter(t, &jevStub{choice: "anthropic/claude-opus-5", lease: LeaseOneCall}, nil)
	d, ok := r.Decide(context.Background(), userTurn(t, "x"), testCatalog, CostPolicy("lavish"))
	if !ok || d.CostPolicy != CostQuality {
		t.Fatalf("d=%+v ok=%v", d, ok)
	}
}
