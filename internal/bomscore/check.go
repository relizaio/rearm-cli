package bomscore

import (
	"fmt"
	"sort"
)

// Level says whether a check moves a profile's verdict and score.
type Level string

const (
	LevelRequired Level = "REQUIRED"
	LevelInfo     Level = "INFO"
)

// Scope says whether a check reads the document once or every component.
type Scope string

const (
	ScopeDocument  Scope = "DOCUMENT"
	ScopeComponent Scope = "COMPONENT"
)

// Status is derived by evaluate, never set by an evaluator.
type Status string

const (
	StatusPass        Status = "PASS"
	StatusFail        Status = "FAIL"
	StatusNotAssessed Status = "NOT_ASSESSED"
	StatusError       Status = "ERROR"
)

// Verdict is a profile's answer.
type Verdict string

const (
	VerdictReady    Verdict = "READY"
	VerdictNotReady Verdict = "NOT_READY"
	VerdictUnknown  Verdict = "UNKNOWN"
)

// notRepresentableLevel is the level a REQUIRED check takes when the input format has no place
// for its field (SPDX 2.x: signature, generation context, SBOM version, level of support, and the
// end-of-support date before 2.3). Operator point O4: REQUIRED, so every SPDX 2.x file is NOT_READY
// under cisa-2026 and fda-premarket. Set it to LevelInfo to leave those checks out of verdict and score for
// such input; nothing else changes.
const notRepresentableLevel = LevelRequired

// maxFailing caps the failing list of a check in the report; passed and total stay exact.
const maxFailing = 20

// Check is one declared check of a profile.
type Check struct {
	ID     string // "<profile>.<slug>", stable, part of the report contract
	Title  string // the field's name exactly as the source document prints it
	Level  Level
	Scope  Scope
	Ref    string // where in the source document
	Remedy string // one line, fixed per check; may be empty
	// What says in one sentence what the check reads. It is printed in the published rule list
	// (docs/fda-checker-rules.md) and nowhere else: not in the report.
	What string
	Eval func(d *Doc) Outcome
}

// Outcome is what an evaluator returns. DOCUMENT scope: Total is 1.
type Outcome struct {
	Passed, Total    int
	Justified        int      // judged components without the field but with a recognised justification (fda only)
	Failing          []string // display ids of failing components, unsorted, complete
	NotAssessed      bool     // the file cannot decide this; INFO checks only
	NotRepresentable bool     // the input format has no place for the field
	Note             string
	Skipped          int      // components the check did not judge (perSupportableComponent, perJudgedComponent)
	SkippedTypes     []string // their distinct types, sorted; nil when none was skipped
	SelfSkipped      int      // components skipped as the subject's own, reliza:support:selfComponent
}

// CheckResult is one check in the report.
type CheckResult struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	Level            Level    `json:"level"`
	Scope            Scope    `json:"scope"`
	Status           Status   `json:"status"`
	Passed           int      `json:"passed"`
	Total            int      `json:"total"`
	Justified        int      `json:"justified,omitempty"` // reliza:support:justifiedUnknown:* (fda only); omitted when 0
	Failing          []string `json:"failing"`
	FailingTruncated bool     `json:"failingTruncated"`
	Ref              string   `json:"ref"`
	Remedy           string   `json:"remedy"`
	Note             string   `json:"note"`
	// ComponentsSkipped counts the components the check did not judge, SkippedTypes holds their
	// distinct types, sorted; both are omitted when the check skipped none.
	ComponentsSkipped int      `json:"componentsSkipped,omitempty"`
	SkippedTypes      []string `json:"skippedTypes,omitempty"`
	// SelfComponentsSkipped counts the components the check did not judge because ReARM marked them
	// as the subject's own (reliza:support:selfComponent); omitted when none.
	SelfComponentsSkipped int `json:"selfComponentsSkipped,omitempty"`
}

// CheckError is one evaluator that panicked.
type CheckError struct {
	Check   string `json:"check"`
	Message string `json:"message"`
}

// evaluate runs one check. A panic in Eval is recovered: the check is ERROR and the error is
// returned for the report's errors[].
func evaluate(c Check, d *Doc) (res CheckResult, cerr *CheckError) {
	res = CheckResult{
		ID:      c.ID,
		Title:   c.Title,
		Level:   c.Level,
		Scope:   c.Scope,
		Ref:     c.Ref,
		Remedy:  c.Remedy,
		Failing: []string{},
	}
	defer func() {
		if r := recover(); r != nil {
			res.Status = StatusError
			res.Passed, res.Total, res.Justified = 0, 0, 0
			res.Failing = []string{}
			res.FailingTruncated = false
			res.Note = ""
			res.ComponentsSkipped, res.SkippedTypes = 0, nil
			res.SelfComponentsSkipped = 0
			cerr = &CheckError{Check: c.ID, Message: fmt.Sprint(r)}
		}
	}()
	o := c.Eval(d)
	res.Passed, res.Total, res.Justified, res.Note = o.Passed, o.Total, o.Justified, o.Note
	res.ComponentsSkipped, res.SkippedTypes = o.Skipped, o.SkippedTypes
	res.SelfComponentsSkipped = o.SelfSkipped
	if o.NotRepresentable && c.Level == LevelRequired {
		res.Level = notRepresentableLevel
	}
	switch {
	case o.NotAssessed:
		res.Status = StatusNotAssessed
	case o.Total > 0 && o.Passed+o.Justified == o.Total:
		res.Status = StatusPass
	default:
		res.Status = StatusFail
	}
	if c.Scope == ScopeComponent && len(o.Failing) > 0 {
		failing := append([]string(nil), o.Failing...)
		sort.Strings(failing)
		if len(failing) > maxFailing {
			failing = failing[:maxFailing]
			res.FailingTruncated = true
		}
		res.Failing = failing
	}
	return res, nil
}

// verdictOf: NOT_READY when any REQUIRED check fails; else UNKNOWN when any REQUIRED check is in
// ERROR; else READY. INFO checks never change a verdict.
func verdictOf(results []CheckResult) Verdict {
	anyError := false
	for _, r := range results {
		if r.Level != LevelRequired {
			continue
		}
		switch r.Status {
		case StatusFail:
			return VerdictNotReady
		case StatusError:
			anyError = true
		}
	}
	if anyError {
		return VerdictUnknown
	}
	return VerdictReady
}

// Source is the document a profile implements.
type Source struct {
	Title   string `json:"title"`
	Version string `json:"version"`
	Date    string `json:"date"`
	URL     string `json:"url"`
}

// Profile is one ordered list of checks, in the order of its source document. A check belongs to
// exactly one profile; two profiles that check one field declare two checks on one evaluator.
type Profile struct {
	Key    ProfileKey
	Title  string
	Source Source
	// RuleSetVersion names the published rule list of the profile; "" for a profile without one.
	RuleSetVersion string
	Checks         []Check
}

// ProfileKey names a profile; the keys are the values of --profile.
type ProfileKey string

const (
	ProfileCISA2026 ProfileKey = "cisa-2026"
	ProfileNTIA2021 ProfileKey = "ntia-2021"
	ProfileFDA      ProfileKey = "fda-premarket"

	// ProfileFDAOld is the older name of ProfileFDA. It stays accepted, with no end date, and is not
	// listed by ProfileKeys.
	ProfileFDAOld ProfileKey = "fda"
)

// profiles is the registry, in the order the keys are listed to a user.
var profiles = []Profile{profileCISA2026, profileNTIA2021, profileFDA}

// ProfileKeys lists the valid profile keys.
func ProfileKeys() []string {
	keys := make([]string, len(profiles))
	for i, p := range profiles {
		keys[i] = string(p.Key)
	}
	return keys
}

// canonicalKey gives the current name of a profile asked for under an older one.
func canonicalKey(key ProfileKey) ProfileKey {
	if key == ProfileFDAOld {
		return ProfileFDA
	}
	return key
}

// profileByKey finds a profile under its current or an older name. The copy it returns carries the
// name asked for, so a caller that asks for "fda" reads "fda" in the report.
func profileByKey(key ProfileKey) (Profile, bool) {
	for _, p := range profiles {
		if p.Key == canonicalKey(key) {
			p.Key = key
			return p, true
		}
	}
	return Profile{}, false
}

// Remedies shared by several checks.
const (
	remedyEnrich       = "run rearm bomutils enrich, or ask the supplier"
	remedySupport      = "assess support for the component in ReARM and export with support metadata"
	remedyDependencies = "declare the described component's direct dependencies: CycloneDX dependencies[] entry for " +
		"metadata.component's bom-ref (or a compositions entry with aggregate complete), SPDX DEPENDS_ON from the described package"
)
