package query

import "fmt"

const maxSafeInteger = 1<<53 - 1

// -------------------------------------------------------------------------
// TS 适配层: src/query/goal-max-turns.ts  assertValidGoalMaxTurns
// -------------------------------------------------------------------------
// Go 的 int 已是整数，仍须校验 JavaScript 的安全整数上限与 -1 特例。
func assertValidGoalMaxTurns(value int) error {
	if value != -1 && (value <= 0 || int64(value) > maxSafeInteger) {
		return fmt.Errorf("goalMaxTurns must be a positive safe integer or -1, received %d.", value)
	}
	return nil
}
