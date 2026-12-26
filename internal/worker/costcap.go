package worker

import (
	"fmt"
	"slices"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/data/ompext"
)

// A run's cost cap is `max_cost`, on the job (`options.max_cost`) or on a profile its agents run under; the lowest wins
// and is frozen into the journal. Each attempt gets what is left as omp's --max-cost.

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
// enforce.
func runCap(cfg Config, job cronjob.Job, wake string, profiles []string) (maxCost float64, why string) {
	maxCost, err := job.MaxCost()
	if err != nil {
		return 0, err.Error()
	}
	for _, name := range profiles {
		if c := cfg.Profiles[name].MaxCost; c > 0 && (maxCost == 0 || c < maxCost) {
			maxCost = c
		}
	}
	switch {
	case maxCost == 0:
		return 0, ""
	case wake != "":
		return 0, "it has a cost cap (max_cost), which a woken agent cannot be held to"
	}
	for _, name := range profiles {
		if p := cfg.Profiles[name]; !p.canCap() {
			return 0, fmt.Sprintf("it has a cost cap (max_cost), which profile %q cannot enforce: only a headless omp profile can", name)
		}
	}
	return maxCost, ""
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
