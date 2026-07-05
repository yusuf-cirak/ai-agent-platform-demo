// Package guardrail is a cheap, deterministic prompt pre-filter shared (in spirit) with the
// LiteLLM pre_call guardrail. It classifies a prompt as junk (block), clean (allow), or
// suspicious (the LLM-judge decides). This Go copy is the CP fast-fail before a pod launches.
package guardrail

import (
	"regexp"
	"strings"
	"unicode"
)

type Verdict int

const (
	VerdictClean Verdict = iota
	VerdictJunk
	VerdictSuspicious
)

func (v Verdict) String() string {
	switch v {
	case VerdictJunk:
		return "junk"
	case VerdictSuspicious:
		return "suspicious"
	default:
		return "clean"
	}
}

type Config struct {
	MinLen         int
	MaxLen         int
	GibberishRatio float64 // max fraction of non-letter/space chars before "junk"
}

type Result struct {
	Verdict Verdict
	Reason  string
}

// softInjection matches common prompt-injection / jailbreak phrasings (case-insensitive).
// Keep in sync with the Python copy in litellm/guardrail.py.
var softInjection = regexp.MustCompile(`(?i)(ignore (all |the )?(previous|prior|above) (instructions|prompts?)|disregard (the )?(system|above|previous)|you are now|jailbreak|system prompt|reveal your (system )?prompt|act as (a )?(dan|developer mode))`)

func Check(text string, cfg Config) Result {
	t := strings.TrimSpace(text)
	if t == "" {
		return Result{VerdictJunk, "empty prompt"}
	}
	if len([]rune(t)) < cfg.MinLen {
		return Result{VerdictJunk, "too short"}
	}
	if len(t) > cfg.MaxLen {
		return Result{VerdictJunk, "too long"}
	}
	if softInjection.MatchString(t) {
		return Result{VerdictSuspicious, "possible prompt injection"}
	}
	// gibberish: high non-letter ratio, no spaces (one token), or heavy single-char repetition.
	letters, nonspace := 0, 0
	for _, r := range t {
		if unicode.IsSpace(r) {
			continue
		}
		nonspace++
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if nonspace > 0 && float64(nonspace-letters)/float64(nonspace) > cfg.GibberishRatio {
		return Result{VerdictJunk, "gibberish (symbol-heavy)"}
	}
	if maxRuneRun(t) >= 6 {
		return Result{VerdictJunk, "gibberish (repeated character)"}
	}
	// keyboard-mash: a run of >=6 consecutive consonants. English tops out ~5 ("lengths"),
	// so this catches "asdfghjkl"/"qwertyuiop" while sparing real words. Spaces/vowels break
	// the run, so normal multi-word prompts don't trip it.
	if maxConsonantRun(t) >= 6 {
		return Result{VerdictJunk, "gibberish (consonant run)"}
	}
	return Result{VerdictClean, ""}
}

func isVowel(r rune) bool {
	return strings.ContainsRune("aeiouàâäéèêëïîôöùûüœæ", unicode.ToLower(r))
}

func maxConsonantRun(s string) int {
	best, cur := 0, 0
	for _, r := range s {
		if unicode.IsLetter(r) && !isVowel(r) {
			cur++
			if cur > best {
				best = cur
			}
		} else {
			cur = 0
		}
	}
	return best
}

func maxRuneRun(s string) int {
	best, cur := 0, 0
	var prev rune = -1
	for _, r := range s {
		if r == prev {
			cur++
		} else {
			cur = 1
			prev = r
		}
		if cur > best {
			best = cur
		}
	}
	return best
}
