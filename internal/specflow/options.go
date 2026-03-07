package specflow

// Options configures specflow controller behavior.
type Options struct {
	DefaultExecutionMode ExecutionMode
	ApprovalPolicy       string
	AssumptionPolicy     string
	VerificationPolicy   string
	EscalationPolicy     string
	MaxTaskRetries       int
	SwarmWidth           int
}

// DefaultOptions returns compatibility-friendly controller defaults.
func DefaultOptions() Options {
	return Options{
		DefaultExecutionMode: ExecutionModeInteractive,
		ApprovalPolicy:       "manual",
		AssumptionPolicy:     "ask_first",
		VerificationPolicy:   "both",
		EscalationPolicy:     "stop_on_blocked",
		MaxTaskRetries:       3,
		SwarmWidth:           3,
	}
}

func (o *Options) applyDefaults() {
	if o == nil {
		return
	}
	def := DefaultOptions()
	if o.DefaultExecutionMode == "" {
		o.DefaultExecutionMode = def.DefaultExecutionMode
	}
	if o.ApprovalPolicy == "" {
		o.ApprovalPolicy = def.ApprovalPolicy
	}
	if o.AssumptionPolicy == "" {
		o.AssumptionPolicy = def.AssumptionPolicy
	}
	if o.VerificationPolicy == "" {
		o.VerificationPolicy = def.VerificationPolicy
	}
	if o.EscalationPolicy == "" {
		o.EscalationPolicy = def.EscalationPolicy
	}
	if o.MaxTaskRetries <= 0 {
		o.MaxTaskRetries = def.MaxTaskRetries
	}
	if o.SwarmWidth <= 0 {
		o.SwarmWidth = def.SwarmWidth
	}
}
