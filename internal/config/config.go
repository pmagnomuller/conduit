package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	Listen    string          `toml:"listen"`
	Anthropic AnthropicConfig `toml:"anthropic"`
	GLM       GLMConfig       `toml:"glm"`
	DeepSeek  DeepSeekConfig  `toml:"deepseek"`
	Breaker   BreakerConfig   `toml:"breaker"`
	Log       LogConfig       `toml:"log"`
	Paths     PathsConfig     `toml:"paths"`
	Jev       JevConfig       `toml:"jev"`
	Spend     SpendConfig     `toml:"spend"`

	// Resolved at load time.
	ZAIAPIKey      string `toml:"-"`
	DeepSeekAPIKey string `toml:"-"`
	// TypeSafeAPIKey enables Jev routing mode. Optional: when empty the
	// router reports Enabled()==false and the gateway stays in auto/pinned.
	TypeSafeAPIKey string `toml:"-"`
	// AnthropicAPIKey is ANTHROPIC_API_KEY when present. Its presence is what
	// makes Anthropic traffic metered spend rather than plan traffic; conduit
	// itself still forwards the inbound credential unchanged.
	AnthropicAPIKey string `toml:"-"`

	// Local-token routing: inbound requests whose credential matches
	// LocalToken bypass Anthropic and go straight to LocalTokenProvider.
	// Lets token-less clients (e.g. OpenCode) share the gateway while
	// Claude Code OAuth traffic keeps the automatic breaker chain.
	LocalToken         string `toml:"-"`
	LocalTokenProvider string `toml:"-"`
}

type AnthropicConfig struct {
	BaseURL             string `toml:"base_url"`
	MaxTransientRetries int    `toml:"max_transient_retries"`
}

type GLMConfig struct {
	BaseURL      string            `toml:"base_url"`
	APIKeyEnv    string            `toml:"api_key_env"`
	DefaultModel string            `toml:"default_model"`
	ModelMap     map[string]string `toml:"model_map"`
}

// DeepSeekConfig is the terminal failover tier behind GLM. Anthropic-compatible
// endpoint (https://api.deepseek.com/anthropic). The tier is enabled only when
// the resolved API key is non-empty; otherwise it is silently skipped.
type DeepSeekConfig struct {
	BaseURL      string            `toml:"base_url"`
	APIKeyEnv    string            `toml:"api_key_env"`
	DefaultModel string            `toml:"default_model"`
	ModelMap     map[string]string `toml:"model_map"`
	// FailoverModel is the one model every quota failover request is sent to,
	// whatever Claude model was requested. Jev picks and pinned routing use
	// ModelMap/their own model instead.
	FailoverModel string `toml:"failover_model"`
}

type BreakerConfig struct {
	FallbackOpenSeconds  int     `toml:"fallback_open_seconds"`
	ProactiveThreshold   int     `toml:"proactive_threshold"`
	ProactiveUtilization float64 `toml:"proactive_utilization"`
	ProbeOnExpiry        bool    `toml:"probe_on_expiry"`
	// FailoverProvider is the tier the gateway fails over to when the Anthropic
	// breaker opens: "glm" (default) or "deepseek". DeepSeek is inert without
	// DEEPSEEK_API_KEY; the proxy then degrades back to GLM.
	FailoverProvider string `toml:"failover_provider"`
	// TreatHeaderless429AsQuota flips a 429 rate_limit_error without unified
	// rate-limit headers from Transient (retry, no failover) to Quota (open
	// breaker). Opt-in for accounts whose plan-quota 429s never carry
	// anthropic-ratelimit-unified-* headers. "not your usage limit" /
	// "temporarily limiting" messages stay Transient regardless.
	TreatHeaderless429AsQuota bool `toml:"treat_headerless_429_as_quota"`
}

type LogConfig struct {
	Level                 string `toml:"level"`
	CaptureUpstreamErrors bool   `toml:"capture_upstream_errors"`
	CapturePath           string `toml:"capture_path"`
}

type PathsConfig struct {
	StatePath string `toml:"state_path"`
}

// JevConfig drives per-call model routing via Jev (TypeSafe System One).
// Catalog entries are the candidates Jev may choose between; when empty the
// built-in DefaultCatalog is used.
type JevConfig struct {
	BaseURL         string `toml:"base_url"`
	APIKeyEnv       string `toml:"api_key_env"`
	TimeoutMS       int    `toml:"timeout_ms"`
	LeaseTTLSeconds int    `toml:"lease_ttl_seconds"`
	DecisionsPath   string `toml:"decisions_path"` // "" disables the JSONL decision log
	// MaxSwitchContext is the estimated context size (tokens) above which a
	// switch away from the thread's current model needs SwitchConfidence:
	// every switch is a cold prefix rebuild on the new model. 0 → default,
	// negative disables the guard.
	MaxSwitchContext int     `toml:"max_switch_context"`
	SwitchConfidence float64 `toml:"switch_confidence"`
	// MinMargin is the minimum p(top)−p(second) Jev must give before its pick
	// is honoured; below it the thread stays put. 0 → default, negative disables.
	MinMargin float64 `toml:"min_margin"`
	// RestrictSensitive drops RestrictedProviders from the candidates of any
	// call whose recent messages match RestrictedPatterns (secrets, keys,
	// infra credentials), so those turns stay on first-party models.
	RestrictSensitive   bool        `toml:"restrict_sensitive"`
	RestrictedProviders []string    `toml:"restricted_providers"`
	RestrictedPatterns  []string    `toml:"restricted_patterns"` // regexps; nil → DefaultRestrictedPatterns
	Catalog             []Candidate `toml:"catalog"`
	// Classifier enables the local complexity classifier: each call is
	// scored into light/standard/heavy, the candidates are filtered to that
	// tier's band before Jev is asked, and a Jev failure falls to the band's
	// top model instead of plain auto. Defaults to true; an explicit
	// classifier = false in TOML is honoured, because Load unmarshals onto
	// the Default() value and go-toml leaves absent fields untouched.
	Classifier bool `toml:"classifier"`
	// PlanFirst keeps jev mode on Claude models until Claude is really out
	// (breaker OPEN for the requested model): GLM and DeepSeek are never
	// offered while the plan has capacity. Defaults to true.
	PlanFirst bool `toml:"plan_first"`
}

// Switch-cost defaults; see JevConfig.
const (
	DefaultMaxSwitchContext = 60000
	DefaultSwitchConfidence = 0.8
	DefaultMinMargin        = 0.15
)

// DefaultRestrictedPatterns match paths and names of secret material. They
// err toward matching: a false positive only keeps a turn on Anthropic.
func DefaultRestrictedPatterns() []string {
	return []string{
		`(^|[/\\\s"'=]|\\[nt])\.env(\.[\w-]+)?($|[\s"'/\\])`, // \\[nt]: escapes in raw JSON
		`\.ssh/`,
		`\bid_(rsa|ed25519|ecdsa|dsa)\b`,
		`\.(pem|p12|pfx|keystore|jks)\b`,
		`\.tfvars\b|\.tfstate\b`,
		`\bkubeconfig\b|\.kube/config`,
		`\.aws/credentials|\.netrc\b|\.npmrc\b|\.pgpass\b`,
		`\bsecrets?\.(ya?ml|json|toml)\b`,
	}
}

// SpendConfig configures the per-request usage ledger, the spend endpoint and
// tab, and the paid-spend alert.
type SpendConfig struct {
	// UsagePath is the append-only JSONL ledger of per-request usage and cost.
	// Empty disables recording (the spend endpoint then reports an empty
	// ledger and the alert stays silent).
	UsagePath string `toml:"usage_path"`
	// Prices is the spend price table (USD per million tokens), layered over
	// the built-in list prices and the Jev catalog's: an entry here wins for
	// its provider/model, and a rate it leaves at 0 keeps the built-in one.
	Prices []Candidate `toml:"prices"`
	// GLMBilling overrides how GLM/Z.ai traffic is billed: "" (default — a
	// coding plan, so subscription: tokens recorded at USD 0) or "metered" (a
	// pay-as-you-go key, priced from the catalog).
	GLMBilling string `toml:"glm_billing"`
	// Alert (on by default) posts a desktop notification when today's paid
	// spend first goes above $0 and again each time it has grown by
	// AlertStepUSD. alert = false, or CONDUIT_SPEND_NOTIFY=0, silences it.
	Alert        bool    `toml:"alert"`
	AlertStepUSD float64 `toml:"alert_step_usd"`
	// BalanceURL is the DeepSeek credit-balance endpoint. Empty disables the
	// lookup.
	BalanceURL string `toml:"balance_url"`
	// BalanceCacheSeconds bounds how stale the credit balance may be.
	BalanceCacheSeconds int `toml:"balance_cache_seconds"`
	// ClaudeQuota reads the Claude plan windows and extra usage from
	// quota-axi (when it is on PATH) for the spend view. false skips it.
	ClaudeQuota bool `toml:"claude_quota"`
}

// Candidate is one provider/model Jev may pick. It lives here (not in
// internal/route) so route can import config without a cycle; route aliases it.
type Candidate struct {
	Provider string `json:"provider" toml:"provider"` // anthropic|glm|deepseek
	Model    string `json:"model"    toml:"model"`
	Profile  string `json:"profile"  toml:"profile"` // capability prior sent to Jev as criteria text
	// List prices, USD per million tokens, for the decision log's cost
	// estimate, and shown to Jev under the balanced and budget cost policies
	// (never under quality, which is capability-first). 0 →
	// fall back to the default catalog's price for the same key, if any.
	PriceIn         float64 `json:"price_in,omitempty"          toml:"price_in"`
	PriceOut        float64 `json:"price_out,omitempty"         toml:"price_out"`
	PriceCacheRead  float64 `json:"price_cache_read,omitempty"  toml:"price_cache_read"`
	PriceCacheWrite float64 `json:"price_cache_write,omitempty" toml:"price_cache_write"`
	// Tier bands the candidate for the complexity classifier: "light",
	// "standard" or "heavy". A catalog override with a blank tier inherits
	// the default catalog's tier by key, then "standard".
	Tier string `json:"tier,omitempty" toml:"tier"`
}

// Key is the catalog key sent to Jev, e.g. "anthropic/claude-opus-5".
func (c Candidate) Key() string { return c.Provider + "/" + c.Model }

// DefaultCatalog returns the built-in candidate set. Prices are list USD/MTok
// as of 2026-09-24 (Anthropic API; z.ai API; DeepSeek peak-hour rates, which
// are double off-peak). Anthropic traffic on a Claude plan and GLM on the
// Coding Plan are not billed per token: read the estimate as API-equivalent. Profiles are terse
// priors: Jev sees them as criteria text and picks the best model for the work.
// Only ids verified to serve themselves belong here — retired provider ids can
// answer 200 while a weaker model serves the request (see the alias issue).
func DefaultCatalog() []Candidate {
	return []Candidate{
		{Provider: "anthropic", Model: "claude-fable-5-1", Tier: "heavy", PriceIn: 10, PriceOut: 50, PriceCacheRead: 0.25, PriceCacheWrite: 12.5,
			Profile: "Strongest available. Long-horizon agentic work, hard architecture, gnarly debugging, security or concurrency review, anything where a wrong call is costly to undo."},
		{Provider: "anthropic", Model: "claude-opus-5-5", Tier: "heavy", PriceIn: 4, PriceOut: 20, PriceCacheRead: 0.20, PriceCacheWrite: 5,
			Profile: "Frontier reasoning and coding, second only to fable-5-1. Ambiguous broad tasks, multi-file design, subtle correctness. Thinking always on; effort defaults to medium."},
		{Provider: "anthropic", Model: "claude-opus-5", Tier: "heavy", PriceIn: 5, PriceOut: 25, PriceCacheRead: 0.50, PriceCacheWrite: 6.25,
			Profile: "Previous Opus generation. Same class of work as opus-5-5 when that tier is unavailable."},
		{Provider: "anthropic", Model: "claude-sonnet-5", Tier: "standard", PriceIn: 2, PriceOut: 10, PriceCacheRead: 0.20, PriceCacheWrite: 2.5,
			Profile: "Strong general implementation: cross-file refactors, feature work with clear requirements, robust tests."},
		{Provider: "anthropic", Model: "claude-haiku-4-5", Tier: "light", PriceIn: 1, PriceOut: 5, PriceCacheRead: 0.10, PriceCacheWrite: 1.25,
			Profile: "Light, fast work only: a title, a summary, one mechanical edit with a known target, a trivial tool continuation."},
		{Provider: "glm", Model: "glm-5.3", Tier: "standard", PriceIn: 1.40, PriceOut: 4.40, PriceCacheRead: 0.26, PriceCacheWrite: 1.40,
			Profile: "Capable coding model off the Claude plan: bounded implementation with clear requirements and known patterns."},
		{Provider: "glm", Model: "glm-5.3-flash", Tier: "light", PriceIn: 0.15, PriceOut: 0.50, PriceCacheRead: 0.03, PriceCacheWrite: 0.15,
			Profile: "Lighter GLM tier: mechanical follow-through, formatting, simple tool continuations."},
		{Provider: "deepseek", Model: "deepseek-v4-pro", Tier: "standard", PriceIn: 1.32, PriceOut: 3.96, PriceCacheRead: 0.044, PriceCacheWrite: 1.32,
			Profile: "Strongest DeepSeek tier: reasoning-heavy implementation and debugging. Needs DEEPSEEK_API_KEY."},
		{Provider: "deepseek", Model: "deepseek-v4-flash", Tier: "light", PriceIn: 0.30, PriceOut: 1.20, PriceCacheRead: 0.006, PriceCacheWrite: 0.30,
			Profile: "Cheapest tier, bounded mechanical work only. Needs DEEPSEEK_API_KEY. The retired ids deepseek-chat and deepseek-reasoner are aliases to this model, not stronger tiers."},
	}
}

// inheritTiers fills blank tiers of a catalog override from the default
// catalog by key, so an override that only retunes profiles or prices keeps
// the built-in banding; keys the default catalog does not know land in the
// thin-evidence fallback tier, "standard".
func inheritTiers(cands []Candidate) {
	def := map[string]string{}
	for _, c := range DefaultCatalog() {
		def[c.Key()] = c.Tier
	}
	for i, c := range cands {
		if c.Tier != "" {
			continue
		}
		if t := def[c.Key()]; t != "" {
			cands[i].Tier = t
			continue
		}
		cands[i].Tier = "standard"
	}
}

func Default() Config {
	return Config{
		Listen: "127.0.0.1:8787",
		Anthropic: AnthropicConfig{
			BaseURL:             "https://api.anthropic.com",
			MaxTransientRetries: 2,
		},
		GLM: GLMConfig{
			BaseURL:      "https://api.z.ai/api/anthropic",
			APIKeyEnv:    "ZAI_API_KEY",
			DefaultModel: "glm-5.3",
			ModelMap: map[string]string{
				"claude-opus-5-5":           "glm-5.3",
				"claude-opus-5":             "glm-5.3",
				"claude-sonnet-5":           "glm-5.3",
				"claude-haiku-4-5":          "glm-5.3-flash",
				"claude-opus-4-6":           "glm-5.3",
				"claude-sonnet-4-6":         "glm-5.3",
				"claude-haiku-4-5-20251001": "glm-5.3-flash",
			},
		},
		DeepSeek: DeepSeekConfig{
			BaseURL:      "https://api.deepseek.com/anthropic",
			APIKeyEnv:    "DEEPSEEK_API_KEY",
			DefaultModel:  "deepseek-v4-flash",
			FailoverModel: "deepseek-v4-flash",
			ModelMap: map[string]string{
				"claude-fable-5-1": "deepseek-v4-flash",
				"claude-opus-5-5":  "deepseek-v4-flash",
				"claude-opus-5":    "deepseek-v4-flash",
				"claude-sonnet-5":  "deepseek-v4-flash",
				"claude-haiku-4-5": "deepseek-v4-flash",
			},
		},
		Breaker: BreakerConfig{
			FallbackOpenSeconds:  300,
			ProactiveThreshold:   0,
			ProactiveUtilization: 0,
			ProbeOnExpiry:        true,
			FailoverProvider:     "glm",
		},
		Log: LogConfig{
			Level:                 "info",
			CaptureUpstreamErrors: true,
			CapturePath:           "~/.local/state/conduit/upstream-errors.jsonl",
		},
		Spend: SpendConfig{
			UsagePath:           "~/.local/state/conduit/usage.jsonl",
			Alert:               true,
			AlertStepUSD:        0.50,
			BalanceURL:          "https://api.deepseek.com/user/balance",
			BalanceCacheSeconds: 120,
			ClaudeQuota:         true,
		},
		Jev: JevConfig{
			BaseURL:         "https://api.typesafe.ai/v1/systemone",
			APIKeyEnv:       "TYPESAFE_API_KEY",
			TimeoutMS:       4000,
			LeaseTTLSeconds: 600,
			DecisionsPath:   "~/.local/state/conduit/decisions.jsonl",
			// The complexity classifier is on unless the operator opts out;
			// go-toml leaves this true when the TOML file omits the key.
			Classifier: true,
			PlanFirst:  true,
			// GLM (z.ai) and DeepSeek are third-party endpoints whose data
			// handling we do not control; secret-adjacent turns skip them.
			RestrictSensitive:   true,
			RestrictedProviders: []string{"glm", "deepseek"},
			// Catalog left nil so a TOML [[jev.catalog]] replaces rather than
			// appends; Load fills DefaultCatalog when still empty.
		},
	}
}

func DefaultPath() string {
	if p := os.Getenv("CLAUDE_GLM_GATEWAY_CONFIG"); p != "" {
		return ExpandHome(p)
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "conduit", "config.toml")
	}
	return ExpandHome("~/.config/conduit/config.toml")
}

func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		path = DefaultPath()
	}
	path = ExpandHome(path)

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Config file is optional; defaults + env are enough.
		} else {
			return Config{}, fmt.Errorf("read config %s: %w", path, err)
		}
	} else {
		if err := toml.Unmarshal(data, &cfg); err != nil {
			return Config{}, fmt.Errorf("parse config %s: %w", path, err)
		}
	}

	// .env first: applyEnv reads the process environment, so env-file values
	// (CONDUIT_JEV_TIMEOUT_MS and friends) have to be in it by then. Loading
	// earlier is safe for the key resolution below — loadDotEnvFile never
	// overrides a variable that is already exported, so a real env value still
	// wins over the file.
	loadDotEnvFile(filepath.Join(filepath.Dir(path), ".env"))
	applyEnv(&cfg)

	if cfg.GLM.ModelMap == nil {
		cfg.GLM.ModelMap = map[string]string{}
	}
	if cfg.DeepSeek.ModelMap == nil {
		cfg.DeepSeek.ModelMap = map[string]string{}
	}

	keyEnv := cfg.GLM.APIKeyEnv
	if keyEnv == "" {
		keyEnv = "ZAI_API_KEY"
	}
	cfg.ZAIAPIKey = os.Getenv(keyEnv)
	if cfg.ZAIAPIKey == "" {
		return Config{}, fmt.Errorf("%s is unset — put it in %s/.env or export it before starting the gateway", keyEnv, filepath.Dir(path))
	}

	dsKeyEnv := cfg.DeepSeek.APIKeyEnv
	if dsKeyEnv == "" {
		dsKeyEnv = "DEEPSEEK_API_KEY"
	}
	cfg.DeepSeekAPIKey = os.Getenv(dsKeyEnv)

	// Jev key is optional: absence just disables jev mode.
	tsKeyEnv := cfg.Jev.APIKeyEnv
	if tsKeyEnv == "" {
		tsKeyEnv = "TYPESAFE_API_KEY"
	}
	cfg.TypeSafeAPIKey = os.Getenv(tsKeyEnv)
	cfg.AnthropicAPIKey = os.Getenv("ANTHROPIC_API_KEY")
	if len(cfg.Jev.Catalog) == 0 {
		cfg.Jev.Catalog = DefaultCatalog()
	} else {
		inheritTiers(cfg.Jev.Catalog)
	}
	if cfg.Jev.TimeoutMS <= 0 {
		cfg.Jev.TimeoutMS = 4000
	}
	if cfg.Jev.LeaseTTLSeconds <= 0 {
		cfg.Jev.LeaseTTLSeconds = 600
	}
	if cfg.Jev.MaxSwitchContext == 0 {
		cfg.Jev.MaxSwitchContext = DefaultMaxSwitchContext
	}
	if cfg.Jev.SwitchConfidence == 0 {
		cfg.Jev.SwitchConfidence = DefaultSwitchConfidence
	}
	if cfg.Jev.MinMargin == 0 {
		cfg.Jev.MinMargin = DefaultMinMargin
	}
	if cfg.Jev.RestrictedPatterns == nil {
		cfg.Jev.RestrictedPatterns = DefaultRestrictedPatterns()
	}
	for _, p := range cfg.Jev.RestrictedPatterns {
		if _, err := regexp.Compile(p); err != nil {
			return Config{}, fmt.Errorf("jev.restricted_patterns: %q: %w", p, err)
		}
	}
	if cfg.Jev.BaseURL == "" {
		cfg.Jev.BaseURL = "https://api.typesafe.ai/v1/systemone"
	}
	cfg.Jev.DecisionsPath = ExpandHome(cfg.Jev.DecisionsPath)

	cfg.LocalToken = os.Getenv("CONDUIT_LOCAL_TOKEN")
	if cfg.LocalToken == "" {
		cfg.LocalToken = "conduit-local"
	}
	cfg.LocalTokenProvider = os.Getenv("CONDUIT_LOCAL_PROVIDER")
	switch cfg.LocalTokenProvider {
	case "", "glm":
		cfg.LocalTokenProvider = "glm"
	case "deepseek", "anthropic":
	default:
		return Config{}, fmt.Errorf("CONDUIT_LOCAL_PROVIDER must be glm, deepseek, or anthropic (got %q)", cfg.LocalTokenProvider)
	}

	cfg.Spend.UsagePath = ExpandHome(cfg.Spend.UsagePath)
	if cfg.Spend.AlertStepUSD <= 0 {
		cfg.Spend.AlertStepUSD = 0.50
	}
	if cfg.Spend.BalanceCacheSeconds <= 0 {
		cfg.Spend.BalanceCacheSeconds = 120
	}
	if v := os.Getenv("CONDUIT_SPEND_NOTIFY"); v == "0" || strings.EqualFold(v, "false") {
		cfg.Spend.Alert = false
	}
	switch cfg.Spend.GLMBilling {
	case "", "subscription", "metered":
	default:
		return Config{}, fmt.Errorf("spend.glm_billing must be subscription or metered (got %q)", cfg.Spend.GLMBilling)
	}
	// A [spend.prices] entry may override just one rate; the default catalog
	// fills the rest for the models it knows.
	defPrices := map[string]Candidate{}
	for _, c := range DefaultCatalog() {
		defPrices[c.Key()] = c
	}
	for i, c := range cfg.Spend.Prices {
		d := defPrices[c.Key()]
		if c.PriceIn == 0 {
			c.PriceIn = d.PriceIn
		}
		if c.PriceOut == 0 {
			c.PriceOut = d.PriceOut
		}
		if c.PriceCacheRead == 0 {
			c.PriceCacheRead = d.PriceCacheRead
		}
		if c.PriceCacheWrite == 0 {
			c.PriceCacheWrite = d.PriceCacheWrite
		}
		cfg.Spend.Prices[i] = c
	}

	cfg.Log.CapturePath = ExpandHome(cfg.Log.CapturePath)
	cfg.Paths.StatePath = ExpandHome(cfg.Paths.StatePath)
	if cfg.Paths.StatePath == "" {
		cfg.Paths.StatePath = DefaultStatePath()
	}

	if cfg.Anthropic.MaxTransientRetries < 0 {
		cfg.Anthropic.MaxTransientRetries = 0
	}
	if cfg.Breaker.FallbackOpenSeconds <= 0 {
		cfg.Breaker.FallbackOpenSeconds = 300
	}
	switch cfg.Breaker.FailoverProvider {
	case "":
		cfg.Breaker.FailoverProvider = "glm"
	case "glm", "deepseek":
	default:
		return Config{}, fmt.Errorf("breaker.failover_provider must be glm or deepseek (got %q)", cfg.Breaker.FailoverProvider)
	}
	if !strings.HasPrefix(cfg.Listen, "127.0.0.1") && !strings.HasPrefix(cfg.Listen, "localhost") {
		return Config{}, fmt.Errorf("listen must bind to loopback only (got %q)", cfg.Listen)
	}

	return cfg, nil
}

// LoadForTest loads config without requiring ZAI_API_KEY (injects a placeholder).
func LoadForTest(path string) (Config, error) {
	if os.Getenv("ZAI_API_KEY") == "" {
		_ = os.Setenv("ZAI_API_KEY", "test-zai-key-not-real")
	}
	if os.Getenv("DEEPSEEK_API_KEY") == "" {
		_ = os.Setenv("DEEPSEEK_API_KEY", "test-deepseek-key-not-real")
	}
	return Load(path)
}

func DefaultStatePath() string {
	if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" {
		return filepath.Join(xdg, "conduit", "state.json")
	}
	return ExpandHome("~/.local/state/conduit/state.json")
}

func ExpandHome(p string) string {
	if p == "" {
		return p
	}
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return p
		}
		return filepath.Join(home, p[2:])
	}
	return p
}

// loadDotEnvFile sets KEY=VALUE pairs from a local .env without overriding
// variables already present in the process environment.
func loadDotEnvFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if os.Getenv(key) != "" {
			continue
		}
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		_ = os.Setenv(key, val)
	}
}

func applyEnv(cfg *Config) {
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_ANTHROPIC_BASE_URL"); v != "" {
		cfg.Anthropic.BaseURL = v
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_GLM_BASE_URL"); v != "" {
		cfg.GLM.BaseURL = v
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_GLM_DEFAULT_MODEL"); v != "" {
		cfg.GLM.DefaultModel = v
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_FALLBACK_OPEN_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Breaker.FallbackOpenSeconds = n
		}
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_PROACTIVE_THRESHOLD"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Breaker.ProactiveThreshold = n
		}
	}
	if v := os.Getenv("CONDUIT_FAILOVER_MODEL"); v != "" {
		cfg.DeepSeek.FailoverModel = v
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_FAILOVER_PROVIDER"); v != "" {
		cfg.Breaker.FailoverProvider = v
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_TREAT_HEADERLESS_429_AS_QUOTA"); v != "" {
		cfg.Breaker.TreatHeaderless429AsQuota = v == "1" || strings.EqualFold(v, "true")
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_LOG_LEVEL"); v != "" {
		cfg.Log.Level = v
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_CAPTURE_PATH"); v != "" {
		cfg.Log.CapturePath = v
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_STATE_PATH"); v != "" {
		cfg.Paths.StatePath = v
	}
	if v := os.Getenv("CLAUDE_GLM_GATEWAY_MAX_TRANSIENT_RETRIES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Anthropic.MaxTransientRetries = n
		}
	}
	if v := os.Getenv("CONDUIT_JEV_TIMEOUT_MS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Jev.TimeoutMS = n
		}
	}
}

func (c Config) FallbackOpenDuration() time.Duration {
	return time.Duration(c.Breaker.FallbackOpenSeconds) * time.Second
}

// MapModel returns the GLM model ID for an Anthropic model ID.
func (c Config) MapModel(anthropicModel string) (string, bool) {
	return mapModel(c.GLM.DefaultModel, c.GLM.ModelMap, anthropicModel)
}

// FailoverModelDeepSeek is the DeepSeek model used for every quota failover.
func (c Config) FailoverModelDeepSeek() string {
	if c.DeepSeek.FailoverModel != "" {
		return c.DeepSeek.FailoverModel
	}
	if c.DeepSeek.DefaultModel != "" {
		return c.DeepSeek.DefaultModel
	}
	return "deepseek-v4-flash"
}

// MapModelDeepSeek returns the DeepSeek model ID for an Anthropic model ID.
func (c Config) MapModelDeepSeek(anthropicModel string) (string, bool) {
	return mapModel(c.DeepSeek.DefaultModel, c.DeepSeek.ModelMap, anthropicModel)
}

func mapModel(defaultModel string, mm map[string]string, anthropicModel string) (string, bool) {
	if m, ok := mm[anthropicModel]; ok && m != "" {
		return m, true
	}
	// Prefix / fuzzy: if exact miss, try longest prefix match on known keys.
	// Map iteration order is random, so scan all candidates and keep the
	// longest matching key rather than returning the first hit.
	bestKey, bestVal := "", ""
	for k, v := range mm {
		if v == "" || !strings.HasPrefix(anthropicModel, k) {
			continue
		}
		if len(k) > len(bestKey) {
			bestKey, bestVal = k, v
		}
	}
	if bestKey != "" {
		return bestVal, true
	}
	if defaultModel != "" {
		return defaultModel, true
	}
	return "", false
}
