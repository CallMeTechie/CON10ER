package compose

import "errors"

// CloudObstacles lists what keeps a Compose file out of the CON10ER Cloud as
// far as the text alone tells, without running Compose. Values with variables
// are left out; Validate with GuardCloud has the last word.
func CloudObstacles(composeYAML string) []Issue {
	root, err := guard(Project{Compose: composeYAML, Guard: GuardCloud})
	if err != nil {
		var g *GuardError
		if errors.As(err, &g) {
			return g.Issues
		}
		return []Issue{{Severity: "error", Message: err.Error()}}
	}
	return plainProblems(root)
}
