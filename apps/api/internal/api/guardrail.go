package api

import (
	"os"
	"strconv"

	"aapcp/internal/guardrail"
)

func guardrailEnabled() bool { return os.Getenv("GUARDRAIL_ENABLED") != "0" }

func guardrailBlockMode() bool {
	m := os.Getenv("GUARDRAIL_MODE")
	return m == "" || m == "block"
}

func guardrailCfg() guardrail.Config {
	atoi := func(k string, d int) int {
		if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
			return v
		}
		return d
	}
	return guardrail.Config{
		MinLen:         atoi("GUARDRAIL_MIN_LEN", 3),
		MaxLen:         atoi("GUARDRAIL_MAX_LEN", 20000),
		GibberishRatio: 0.6,
	}
}

// promptJunk reports whether the prompt is obvious junk that should block a launch. In log
// mode it never blocks (returns false) but still lets the caller log. Returns the reason.
func promptJunk(text string) (blocked bool, reason string) {
	if !guardrailEnabled() {
		return false, ""
	}
	res := guardrail.Check(text, guardrailCfg())
	if res.Verdict == guardrail.VerdictJunk {
		return guardrailBlockMode(), res.Reason
	}
	return false, ""
}
