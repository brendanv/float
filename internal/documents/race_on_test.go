//go:build race

package documents

// raceEnabled scales down the extraction budgets in text_limits_test.go: the
// race detector slows this code down several times over.
const raceEnabled = true
