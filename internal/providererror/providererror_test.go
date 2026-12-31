package providererror

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		name   string
		status int
		text   string
		want   Class
	}{
		{"rejected key", 401, "401 Incorrect API key provided", "agent_login"},
		{"forbidden", 403, "403 Forbidden", "agent_login"},
		{"unknown model", 404, "404 The model does not exist", "agent_model"},
		{"rate limit", 429, "Retry budget exhausted after 2 retries: 429 Rate limit reached retry-after-ms=2000", "agent_quota"},
		{"wait too long", 429, "Provider requested 3600000ms wait, exceeds retry.maxDelayMs (10000ms). Original error: 429 Rate limit reached", "agent_quota"},
		{"server error", 500, "Retry budget exhausted after 2 retries: 500 Internal server error", None},
		{"the status outweighs the text", 500, "usage limit lookup failed", None},
		{"connection refused", 0, "Couldn't connect to 127.0.0.1:1 (connection refused). Check that the server is running and reachable.", None},
		{"dropped stream", 0, "ECONNRESET: The socket connection was closed unexpectedly", None},
		{"usage limit", 0, "usage_limit_reached: The usage limit has been reached. Try again in 3 hours", "agent_quota"},
		{"quota", 0, "You exceeded your current quota (insufficient_quota)", "agent_quota"},
		{"spent credit", 0, "Your credit balance is too low to access the Anthropic API.", "agent_quota"},
		{"no key", 0, "No API key for anthropic/claude-opus-5-5", "agent_login"},
		{"payment required", 402, "Your credit balance is too low", "agent_quota"},
		{"no key for the provider", 0, "No API key found for anthropic.\n\nUse /login, set an API key environment variable", "agent_login"},
		{"no credential", 0, `No credentials for provider "openai". Run ` + "`omp`" + ` and use /login, or set the provider API key.`, "agent_login"},
		{"expired sign-in", 0, "Mistral sign-in expired; run /login again", "agent_login"},
		{"no model", 0, "No model selected. Use /model to pick one.", Model},
		{"unknown model", 0, "Unknown model: acme/none-1", Model},
		{"model missing", 0, "model \"m-1\" does not exist or you have no access", Model},
		{"nothing reported", 0, "", None},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Classify(c.status, c.text); got != c.want {
				t.Errorf("Classify(%d, %q) = %q, want %q", c.status, c.text, got, c.want)
			}
		})
	}
}
