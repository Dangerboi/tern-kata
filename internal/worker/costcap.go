package worker

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/data/ompext"
)

// A run's cost cap is `max_cost`, on the job (`options.max_cost`) or on a profile its agents run under; the lowest wins
// and is frozen into the journal. Each attempt gets what is left as omp's --max-cost. A --max-cost in a profile's args
// is no cap of the run: it limits each attempt alone (agentArgs), where a resumed attempt also counts what its session
// already spent. In a run with a cap, an attempt omp stopped is not retried, whichever of the two limits it reached.

const (
	// costCapExit is the status omp exits with when its cost gate stopped the run.
	costCapExit = 3
	// costCapNotice is the source of omp's cost-gate notices.
	costCapNotice = "cost-gate"
	// capEpsilon is what is too little to start an attempt with: it only absorbs the rounding of summed costs.
	capEpsilon = 1e-9
)

// runCap is the cap of a run of job whose agents run under the named profiles, 0 when it has none. why is what keeps the
// run from being prepared: an unusable options.max_cost, or a cap that wake (the agent the job wakes) or a profile cannot
// enforce. A woken agent does not run under the profile's settings, so only the job's own cap concerns it.
func runCap(cfg Config, job cronjob.Job, wake string, profiles []string) (maxCost float64, why string) {
	jobCap, err := job.MaxCost()
	if err != nil {
		return 0, err.Error()
	}
	if wake != "" {
		if jobCap > 0 {
			return 0, "it has a cost cap (max_cost), which a woken agent cannot be held to"
		}
		return 0, ""
	}
	maxCost = jobCap
	for _, name := range profiles {
		p := cfg.Profiles[name]
		// agentArgs compares each attempt's cap with the flag in args, so beside a job's cap that value must be an amount.
		if _, readable := p.argsCap(); !readable && jobCap > 0 {
			return 0, fmt.Sprintf("it has a cost cap (max_cost), and the --max-cost in the args of profile %q is not an amount in dollars above 0", name)
		}
		if c := p.MaxCost; c > 0 && (maxCost == 0 || c < maxCost) {
			maxCost = c
		}
	}
	if maxCost == 0 {
		return 0, ""
	}
	for _, name := range profiles {
		if p := cfg.Profiles[name]; !p.canCap() {
			return 0, fmt.Sprintf("it has a cost cap (max_cost), which profile %q cannot enforce: only a headless omp profile can", name)
		}
	}
	return maxCost, ""
}

// argsCap is the last --max-cost in the profile's args, which is the one omp takes, 0 when they hold none. readable is
// false when that value is not an amount above 0.
func (p Profile) argsCap() (maxCost float64, readable bool) {
	if !p.canCap() {
		return 0, true
	}
	value, found := "", false
	for i, a := range p.Args {
		if v, ok := strings.CutPrefix(a, "--max-cost="); ok {
			value, found = v, true
		} else if a == "--max-cost" {
			value, found = "", true
			if i+1 < len(p.Args) {
				value = p.Args[i+1]
			}
		}
	}
	if !found {
		return 0, true
	}
	c, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || !(c > 0) || math.IsInf(c, 0) {
		return 0, false
	}
	return c, true
}

// canCap is whether a run of the profile takes --max-cost: a headless omp child.
func (p Profile) canCap() bool { return !p.isHC() && ompext.IsOmp(p.command()) }

// promptProfiles are the profiles a run's agents run under: the job's own for a prompt job, each prompt step's for a
// workflow.
func promptProfiles(plan *WorkflowPlan, jobProfile string) []string {
	if plan == nil {
		return []string{jobProfile}
	}
	var names []string
	for _, s := range plan.Steps {
		if s.Kind == cronjob.StepPrompt && !slices.Contains(names, s.ProfileName) {
			names = append(names, s.ProfileName)
		}
	}
	return names
}

// capped is whether the current attempt ended because omp's cost gate stopped it.
func (j *Journal) capped() bool {
	e, r := j.Exit, j.Result
	return e != nil && r != nil && !e.TimedOut && e.Signal == "" && e.Code == costCapExit && r.CostCapNotice != ""
}

// capSpent is whether spent leaves nothing of the run's cap.
func (j *Journal) capSpent(spent *float64) bool {
	return j.MaxCostUSD > 0 && spent != nil && j.MaxCostUSD-*spent <= capEpsilon
}

// spent is what a run in flight has cost before its current attempt.
func (j *Journal) spent() *float64 { return addPtr(j.CarriedCost, sumStepCost(j.Steps)) }

// capSpentText says a run has nothing left of its cap.
func (j *Journal) capSpentText(spent float64) string {
	return fmt.Sprintf("spent %s of its %s cap", usdText(spent), usdText(j.MaxCostUSD))
}

// usdText writes an amount as omp's cost gate does.
func usdText(amount float64) string {
	if amount < 0.01 {
		return fmt.Sprintf("$%.4f", amount)
	}
	return fmt.Sprintf("$%.2f", amount)
}
