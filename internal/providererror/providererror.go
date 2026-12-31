// Package providererror sorts the provider failures omp reports into those that need a person or a wait, so the
// worker and a Crunch read them the same way.
package providererror

import "regexp"

// Class is what stands in the way after a failed request to a model's provider. Login and Quota are spelled as the
// worker's hold reasons for the same errors (ADR-0005).
type Class string

const (
	// None is a failure that says nothing about the account or the model: a server error, a dropped connection.
	None  Class = ""
	Login Class = "agent_login"
	Quota Class = "agent_quota"
	Model Class = "agent_model"
)

var (
	// quotaText follows the wordings omp itself takes for a used-up account (packages/ai/src/error/rate-limit.ts).
	quotaText = regexp.MustCompile(`(?i)usage.?limit|usage_not_included|limit_reached|quota.?(?:exceeded|reached|insufficient|has been exhausted)|` +
		`insufficient.?(?:balance|quota)|balance.?exhausted|out of credits|credit balance is too low|out of (?:extra )?usage|` +
		`spend(?:ing)?[- _]?limit|resource.?exhausted|free limit reached|额度不足|额度耗尽`)
	// loginText is what omp says when it has no credential to send the request with.
	loginText = regexp.MustCompile(`(?i)no api[ _-]?key|no credentials? |no auth available|(?:use|run) /login`)
	// modelText is a model that was not named or that the provider does not have.
	modelText = regexp.MustCompile(`(?i)\bno model\b|model[_ -]not[_ -]found|(?:unknown|invalid|no such) model|` +
		`\bmodel\b[^.\n]{0,80}(?:not found|does not exist|is not (?:available|supported))`)
)

// Classify sorts a failed request by the status the provider answered. The text is read only when no status was
// reported: with one, the status is the provider's own verdict.
func Classify(status int, text string) Class {
	switch status {
	case 401, 403:
		return Login
	case 404:
		return Model
	case 402, 429:
		return Quota
	case 0:
		switch {
		case quotaText.MatchString(text):
			return Quota
		case loginText.MatchString(text):
			return Login
		case modelText.MatchString(text):
			return Model
		}
	}
	return None
}
